package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const archiveHeader = "WGS1:"

type vpnArchive struct {
	Server Server
	Peers  []Peer
}

var badArchive = errors.New("Invalid VPN archive or passphrase")
var safeID = regexp.MustCompile("^[A-Za-z0-9_-]{1,80}$")

func backupCipher(secret string, salt []byte) (cipher.AEAD, error) {
	key := argon2.IDKey([]byte(secret), salt, 3, 32768, 1, 32)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func (a vpnArchive) encode(secret string) (string, error) {
	if utf8.RuneCountInString(secret) < 12 || len(secret) > 1024 {
		return "", errors.New("Use a backup passphrase of at least 12 characters")
	}
	data, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	g, err := backupCipher(secret, salt)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, g.NonceSize())
	rand.Read(nonce)
	blob := g.Seal(append(salt, nonce...), nonce, data, []byte(archiveHeader))
	return archiveHeader + base64.StdEncoding.EncodeToString(blob), nil
}
func readArchive(raw, secret string) (vpnArchive, error) {
	var a vpnArchive
	if !strings.HasPrefix(raw, archiveHeader) || len(raw) > 23<<20 || len(secret) > 1024 {
		return a, badArchive
	}
	buf, err := base64.StdEncoding.DecodeString(raw[len(archiveHeader):])
	if err != nil || len(buf) < 44 {
		return a, badArchive
	}
	g, err := backupCipher(secret, buf[:16])
	if err != nil {
		return a, badArchive
	}
	data, err := g.Open(nil, buf[16:28], buf[28:], []byte(archiveHeader))
	if err != nil || json.Unmarshal(data, &a) != nil || a.Server.Validate() != nil || len(a.Peers) > 1024 {
		return a, badArchive
	}
	keys := map[string]bool{a.Server.PublicKey: true}
	ids := map[string]bool{}
	for i, p := range a.Peers {
		if !safeID.MatchString(p.ID) || ids[p.ID] || !validName(p.Name) || p.Group != "" && !validName(p.Group) || !validKey(p.PublicKey) || keys[p.PublicKey] || p.PresharedKey != "" && !validKey(p.PresharedKey) || p.Keepalive < 0 || p.Keepalive > 65535 || validateCIDRs(p.Address) != nil || strings.ContainsAny(p.Address+p.PublicKey+p.PresharedKey+p.PrivateKey, "\r\n") {
			return a, badArchive
		}
		if p.PrivateKey != "" {
			pub, e := publicFromPrivate(p.PrivateKey)
			if e != nil || pub != p.PublicKey {
				return a, badArchive
			}
		}
		if p.ClientConfig != nil {
			opts := CreatePeerOptions{ClientConfigOptions: *p.ClientConfig}
			if _, e := opts.validate(a.Server, nil); e != nil {
				return a, badArchive
			}
		}
		keys[p.PublicKey] = true
		ids[p.ID] = true
		if p.expiredAt(time.Now()) {
			a.Peers[i].Enabled = false
		}
		if p.exceeded(time.Now()) && p.Enabled {
			a.Peers[i].Enabled = false
			a.Peers[i].QuotaPaused = true
		}
	}
	if _, _, e := parseImport(serverConfig(a.Server, a.Peers, true), a.Server.Interface); e != nil {
		return a, badArchive
	}
	return a, nil
}

// Offline migrations must run before first network preparation on an empty host.
func (s *Store) RestoreFresh(raw, secret, iface string) error {
	a, e := readArchive(strings.TrimSpace(raw), secret)
	if e != nil {
		return e
	}
	var n int
	if e = s.db.QueryRow("SELECT (SELECT COUNT(*) FROM peers)+(SELECT COUNT(*) FROM admin)+(SELECT COUNT(*) FROM config WHERE key IN ('mode','migrated'))").Scan(&n); e != nil || n != 0 || a.Server.Interface != iface {
		return errors.New("Migration requires a fresh data directory and matching interface")
	}
	return s.saveControl(a.Server, a.Peers, true)
}
func (s *HTTPServer) backup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Passphrase, Archive, Password string
		Confirm                       bool
	}
	if !s.auth.allowed(s.authRateKey(r)) {
		apiError(w, 429, "Wait one minute")
		return
	}
	select {
	case s.auth.passwordSlot <- struct{}{}:
		defer func() { <-s.auth.passwordSlot }()
	default:
		apiError(w, 429, "Another verification is in progress")
		return
	}
	if !decode(w, r, &in) {
		return
	}
	if s.mode != "demo" {
		_, hash, e := s.store.Admin()
		if e != nil || !verifyPassword(hash, in.Password) {
			apiError(w, 403, "Incorrect current password")
			return
		}
	}
	svc := s.service
	var a vpnArchive
	var e error
	restore := r.URL.Path == "/api/restore"
	if restore {
		a, e = readArchive(in.Archive, in.Passphrase)
		if e != nil {
			apiError(w, 400, e.Error())
			return
		}
	}
	svc.changeMu.Lock()
	server, e := s.store.Server()
	peers, pe := s.store.Peers()
	if e != nil || pe != nil {
		svc.changeMu.Unlock()
		apiError(w, 500, "Cannot read VPN state")
		return
	}
	if !restore {
		svc.changeMu.Unlock()
		raw, e := (vpnArchive{server, peers}).encode(in.Passphrase)
		if e != nil {
			apiError(w, 400, e.Error())
			return
		}
		svc.Event("info", "backup.export", "Encrypted VPN backup created")
		jsonResponse(w, 200, map[string]string{"archive": raw})
		return
	}
	if server.Interface != a.Server.Interface || server.PublicKey != a.Server.PublicKey || server.Port != a.Server.Port || server.Address != a.Server.Address || server.MTU != a.Server.MTU {
		svc.changeMu.Unlock()
		apiError(w, 409, "Different server or network. Use offline migration.")
		return
	}
	if !in.Confirm {
		svc.changeMu.Unlock()
		jsonResponse(w, 200, map[string]int{"count": len(a.Peers)})
		return
	}
	e = svc.applyControl(r.Context(), server, peers, a.Server, a.Peers)
	svc.changeMu.Unlock()
	if e != nil {
		apiError(w, 409, e.Error())
		return
	}
	svc.Event("warning", "backup.restore", "VPN backup restored")
	svc.Collect(r.Context())
	jsonResponse(w, 200, true)
}
