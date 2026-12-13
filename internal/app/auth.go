package app

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

type session struct {
	Last       time.Time
	Device     string
	User, CSRF string
	Expires    time.Time
}
type attempt struct {
	Start time.Time
	Count int
}
type Auth struct {
	idle         time.Duration
	mu           sync.Mutex
	sessions     map[[32]byte]session
	attempts     map[string]attempt
	passwordSlot chan struct{}
	Secure       bool
}

func NewAuth(secure bool) *Auth {
	return &Auth{sessions: map[[32]byte]session{}, attempts: map[string]attempt{}, passwordSlot: make(chan struct{}, 1), Secure: secure}
}
func (a *Auth) allowed(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for k, v := range a.attempts {
		if now.Sub(v.Start) > time.Minute {
			delete(a.attempts, k)
		}
	}
	v, found := a.attempts[ip]
	if !found {
		if len(a.attempts) >= 1024 {
			return false
		}
		v = attempt{Start: now}
	}
	v.Count++
	a.attempts[ip] = v
	return v.Count <= 5
}
func (a *Auth) create(w http.ResponseWriter, user string, agent ...string) session {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for k, v := range a.sessions {
		if v.Expires.Before(now) {
			delete(a.sessions, k)
		}
	}
	if len(a.sessions) >= 128 {
		for k := range a.sessions {
			delete(a.sessions, k)
			break
		}
	}
	raw := token(32)
	device := ""
	if len(agent) > 0 {
		device = agent[0]
		if len(device) > 128 {
			device = device[:128]
		}
	}
	s := session{Last: now, Device: device, User: user, CSRF: token(24), Expires: now.Add(12 * time.Hour)}
	a.sessions[sha256.Sum256([]byte(raw))] = s
	http.SetCookie(w, &http.Cookie{Name: "wgs_session", Value: raw, Path: "/", HttpOnly: true, Secure: a.Secure, SameSite: http.SameSiteStrictMode, MaxAge: 12 * 3600})
	return s
}
func (a *Auth) get(r *http.Request) (session, bool) {
	c, e := r.Cookie("wgs_session")
	if e != nil {
		return session{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	key := sha256.Sum256([]byte(c.Value))
	s, ok := a.sessions[key]
	if ok && a.active(s, time.Now()) {
		if r.Method == "POST" && r.URL.Path == "/api/security" && r.Header.Get("X-CSRF-Token") == s.CSRF {
			s.Last = time.Now()
			a.sessions[key] = s
		}
		return s, true
	}
	delete(a.sessions, key)
	return session{}, false
}
func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	if c, e := r.Cookie("wgs_session"); e == nil {
		a.mu.Lock()
		delete(a.sessions, sha256.Sum256([]byte(c.Value)))
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: "wgs_session", Value: "", Path: "/", HttpOnly: true, Secure: a.Secure, SameSite: http.SameSiteStrictMode, MaxAge: -1})
}
func (s *HTTPServer) authRateKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	peer = peer.Unmap()
	source := peer
	if s.trustedProxy.IsValid() && peer == s.trustedProxy {
		// The configured proxy must overwrite the header with one address.
		values := r.Header.Values("X-Real-IP")
		if len(values) == 1 {
			if client, err := netip.ParseAddr(strings.TrimSpace(values[0])); err == nil && client.Zone() == "" {
				source = client.Unmap()
			}
		}
	}
	if source.Is6() {
		// One IPv6 subnet can supply enough addresses to exhaust the table.
		return netip.PrefixFrom(source, 64).Masked().String()
	}
	return source.String()
}
func hashPassword(password string) (string, error) {
	if utf8.RuneCountInString(password) < 12 || utf8.RuneCountInString(password) > 256 {
		return "", errors.New("Password must contain 12–256 characters")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, 3, 32*1024, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=32768,t=3,p=1$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}
func verifyPassword(encoded, password string) bool {
	if len(password) > 1024 {
		return false
	}
	p := strings.Split(encoded, "$")
	if len(p) != 6 || p[1] != "argon2id" || p[2] != "v=19" || p[3] != "m=32768,t=3,p=1" {
		return false
	}
	salt, e := base64.RawStdEncoding.DecodeString(p[4])
	if e != nil || len(salt) != 16 {
		return false
	}
	expected, e := base64.RawStdEncoding.DecodeString(p[5])
	if e != nil || len(expected) != 32 {
		return false
	}
	key := argon2.IDKey([]byte(password), salt, 3, 32*1024, 1, 32)
	return subtle.ConstantTimeCompare(key, expected) == 1
}
func (s *HTTPServer) authMutation(w http.ResponseWriter, r *http.Request) (session, bool) {
	user, ok := s.auth.get(r)
	if !ok {
		apiError(w, 401, "Sign in is required")
		return session{}, false
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(user.CSRF)) != 1 {
			apiError(w, 403, "Request could not be verified; reload the page")
			return session{}, false
		}
	}
	return user, true
}
func parsePositiveInt(v string, fallback int) int {
	n, e := strconv.Atoi(v)
	if e != nil || n < 1 {
		return fallback
	}
	return n
}
