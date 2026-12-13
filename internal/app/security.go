package app

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // RFC 6238 compatibility
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type policy struct {
	Secret string
	Last   int64
	Idle   int
}

func (s *Store) policy() (v policy, err error) {
	err = s.readConfig("security", &v)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}
func (s *Store) savePolicy(v policy) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	_, e = s.db.Exec("INSERT INTO config(key,value) VALUES('security',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", string(b))
	return e
}

// Offline console recovery uses the same exclusive data lock as the service.
func (s *Store) ResetTwoFactor() error {
	p, e := s.policy()
	if e != nil {
		return e
	}
	p.Secret = ""
	p.Last = 0
	return s.savePolicy(p)
}

func totp(key []byte, step int64) string {
	mac := hmac.New(sha1.New, key)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(step))
	mac.Write(buf[:])
	digest := mac.Sum(nil)
	offset := digest[len(digest)-1] & 15
	n := binary.BigEndian.Uint32(digest[offset:]) & 0x7fffffff
	return fmt.Sprintf("%06d", n%1000000)
}
func (p *policy) accept(code string, now time.Time) bool {
	key, err := base32.StdEncoding.DecodeString(p.Secret)
	if err != nil || len(key) != 20 || len(code) != 6 {
		return false
	}
	step := now.Unix() / 30
	for _, n := range []int64{step, step - 1, step + 1} {
		if n > p.Last && subtle.ConstantTimeCompare([]byte(totp(key, n)), []byte(code)) == 1 {
			p.Last = n
			return true
		}
	}
	return false
}

// passwordSlot serializes enrollment, login and changes to the replay counter.
func (s *HTTPServer) loginCode(code string) bool {
	p, e := s.store.policy()
	if e != nil {
		return false
	}
	return p.Secret == "" || (p.accept(code, time.Now()) && s.store.savePolicy(p) == nil)
}

func (s *HTTPServer) sessions(w http.ResponseWriter, r *http.Request) {
	me, ok := s.auth.get(r)
	if !ok {
		apiError(w, 401, "Sign in is required")
		return
	}
	a := s.auth
	if r.Method == "GET" {
		p, e := s.store.policy()
		if e != nil {
			apiError(w, 500, "Cannot read security settings")
			return
		}
		entries := []map[string]any{}
		a.mu.Lock()
		for _, v := range a.sessions {
			if a.active(v, time.Now()) {
				entries = append(entries, map[string]any{"current": me.CSRF == v.CSRF, "created": v.Expires.Add(-12 * time.Hour), "last": v.Last, "device": v.Device})
			}
		}
		a.mu.Unlock()
		jsonResponse(w, 200, map[string]any{"mfa": p.Secret != "", "idle": p.Idle, "sessions": entries})
		return
	}
	var in struct {
		Action, Password, Code string
		Idle                   int
	}
	if !decode(w, r, &in) {
		return
	}
	switch in.Action {
	case "touch":
		jsonResponse(w, 200, true)
		return
	case "revoke":
		a.mu.Lock()
		for k, v := range a.sessions {
			if v.CSRF != me.CSRF {
				delete(a.sessions, k)
			}
		}
		a.mu.Unlock()
		s.service.Event("info", "auth.revoke", "Other sessions revoked")
		jsonResponse(w, 200, true)
		return
	}
	if s.mode == "demo" {
		apiError(w, 409, "Available in live mode only")
		return
	}
	if !a.allowed(s.authRateKey(r)) {
		apiError(w, 429, "Wait one minute")
		return
	}
	select {
	case a.passwordSlot <- struct{}{}:
		defer func() { <-a.passwordSlot }()
	default:
		apiError(w, 429, "Another verification is in progress")
		return
	}
	_, hash, e := s.store.Admin()
	if e != nil || !verifyPassword(hash, in.Password) {
		apiError(w, 403, "Incorrect current password")
		return
	}
	p, e := s.store.policy()
	if e != nil {
		apiError(w, 500, "Cannot read security settings")
		return
	}
	switch in.Action {
	case "begin":
		if p.Secret != "" {
			apiError(w, 409, "Already enabled")
			return
		}
		key := make([]byte, 20)
		if _, err := rand.Read(key); err != nil {
			apiError(w, 500, "Could not generate key")
			return
		}
		s.pendingSecret = base32.StdEncoding.EncodeToString(key)
		s.pendingSession = me.CSRF
		s.pendingUntil = time.Now().Add(5 * time.Minute)
		jsonResponse(w, 200, map[string]string{"secret": s.pendingSecret})
		return
	case "enable":
		if p.Secret != "" || s.pendingSession != me.CSRF || time.Now().After(s.pendingUntil) {
			apiError(w, 409, "Restart enrollment")
			return
		}
		p.Secret = s.pendingSecret
		if !p.accept(in.Code, time.Now()) {
			apiError(w, 400, "Invalid verification code")
			return
		}
		s.pendingSecret = ""
	case "disable":
		if !p.accept(in.Code, time.Now()) {
			apiError(w, 400, "Invalid verification code")
			return
		}
		p.Secret = ""
		p.Last = 0
	case "idle":
		if in.Idle < 0 || in.Idle > 720 {
			apiError(w, 400, "Use 0 to 720 minutes")
			return
		}
		p.Idle = in.Idle
	default:
		apiError(w, 400, "Unknown operation")
		return
	}
	if e = s.store.savePolicy(p); e != nil {
		apiError(w, 500, "Could not save security settings")
		return
	}
	a.mu.Lock()
	a.idle = time.Duration(p.Idle) * time.Minute
	if in.Action != "idle" {
		for k, v := range a.sessions {
			if v.CSRF != me.CSRF {
				delete(a.sessions, k)
			}
		}
	}
	a.mu.Unlock()
	s.service.Event("warning", "auth.security", "Security settings changed")
	jsonResponse(w, 200, true)
}
func (a *Auth) active(v session, now time.Time) bool {
	return now.Before(v.Expires) && (a.idle == 0 || now.Sub(v.Last) < a.idle)
}

var stableVersion = regexp.MustCompile("^v?([0-9]{1,8})[.]([0-9]{1,8})[.]([0-9]{1,8})(-dev)?$")

func newer(tag, installed string) bool {
	x, y := stableVersion.FindStringSubmatch(tag), stableVersion.FindStringSubmatch(installed)
	if x == nil || y == nil || x[4] != "" {
		return false
	}
	for i := 1; i <= 3; i++ {
		a, _ := strconv.Atoi(x[i])
		b, _ := strconv.Atoi(y[i])
		if a != b {
			return a > b
		}
	}
	return y[4] != ""
}
func (s *HTTPServer) updates(w http.ResponseWriter, r *http.Request) {
	// Opt-in only. Inspect the GitHub redirect without following it.
	const repo = "https://github.com/barkinarga/Wireguard-Simple/releases/"
	req, _ := http.NewRequestWithContext(r.Context(), "GET", repo+"latest", nil)
	client := &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		apiError(w, 502, "GitHub unavailable")
		return
	}
	defer res.Body.Close()
	url := res.Header.Get("Location")
	tag := strings.TrimPrefix(url, repo+"tag/")
	if tag == url || !stableVersion.MatchString(tag) {
		apiError(w, 502, "Unknown release")
		return
	}
	jsonResponse(w, 200, map[string]any{"version": tag, "available": newer(tag, s.service.version)})
}
