package app

import (
	"bytes"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testPassword = "example-demo-password"

func adminFixture(t *testing.T) (*Store, *Service, *HTTPServer, *http.Cookie, string) {
	t.Helper()
	store, service, server := fixture(t, "live")
	hash, err := hashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.CreateAdmin("admin", hash); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	user := server.auth.create(w, "admin")
	return store, service, server, w.Result().Cookies()[0], user.CSRF
}
func from(h http.Handler, remote, method, path, body string, header map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8787"+path, strings.NewReader(body))
	r.RemoteAddr = remote
	r.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestFailedLoginsNameTheSource(t *testing.T) {
	_, service, server, _, _ := adminFixture(t)
	var log bytes.Buffer
	service.Log = &log
	from(server.Handler(), "198.51.100.7:4000", "POST", "/api/login", `{"username":"admin","password":"wrong"}`, nil)
	events := service.Snapshot().Events
	last := events[len(events)-1]
	if last.Action != "auth.failure" || last.Source != "198.51.100.7" {
		t.Fatalf("source missing: %+v", last)
	}
	if got := log.String(); got != "warning auth.failure source=198.51.100.7 Failed panel login attempt\n" {
		t.Fatalf("journal line: %q", got)
	}
}

func TestFailedLoginsCannotHideOtherEvents(t *testing.T) {
	_, service, _ := fixture(t, "live")
	service.Event("warning", "peer.delete", "Client deleted: laptop")
	for range 300 {
		service.Event("warning", "auth.failure", "Failed panel login attempt")
	}
	events := service.Snapshot().Events
	kept := false
	for _, e := range events {
		kept = kept || e.Action == "peer.delete"
	}
	if !kept || len(events) > 60 {
		t.Fatalf("event kept: %v, %d events", kept, len(events))
	}
}

func TestClientEventsNameTheClients(t *testing.T) {
	_, service, server := fixture(t, "demo")
	h := server.Handler()
	cookie, csrf := demoLogin(t, h)
	peers := service.Snapshot().Peers
	expect := func(want string) {
		t.Helper()
		events := service.Snapshot().Events
		if got := events[len(events)-1].Detail; got != want {
			t.Fatalf("want %q, got %q", want, got)
		}
	}
	request(h, "PATCH", "/api/peers/"+peers[0].ID, map[string]bool{"enabled": false}, cookie, csrf)
	expect("Client access paused: MacBook Pro")
	request(h, "PATCH", "/api/peers/"+peers[0].ID, map[string]bool{"enabled": true}, cookie, csrf)
	expect("Client enabled: MacBook Pro")
	request(h, "POST", "/api/clients", ClientChange{Action: "pause", IDs: []string{peers[0].ID, peers[1].ID}}, cookie, csrf)
	expect("Client access paused: MacBook Pro, iPhone 16")
	request(h, "POST", "/api/clients", ClientChange{Action: "rotate", IDs: []string{peers[1].ID}}, cookie, csrf)
	expect("Client keys rotated: iPhone 16")
	request(h, "DELETE", "/api/peers/"+peers[2].ID, nil, cookie, csrf)
	expect("Client deleted: Office PC")
}

func TestResetAdminAllowsANewSetup(t *testing.T) {
	store, service, _, _, _ := adminFixture(t)
	if err := store.savePolicy(policy{Secret: "x", Recovery: []string{"y"}, Idle: 30}); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(store.dir, "setup-token")
	if err := os.WriteFile(stale, []byte("old-token\n"), 0600); err != nil {
		t.Fatal(err)
	}
	peers, _ := store.Peers()
	if err := store.ResetAdmin(); err != nil {
		t.Fatal(err)
	}
	if p, _ := store.policy(); store.HasAdmin() || p.Secret != "" || len(p.Recovery) != 0 || p.Idle != 30 {
		t.Fatal("administrator or two-factor settings kept", p)
	}
	if after, _ := store.Peers(); len(after) != len(peers) {
		t.Fatal("clients changed")
	}
	next, err := NewHTTP(service, os.DirFS("."), "", false, netip.Addr{})
	if err != nil || next.setupToken == "" || next.setupToken == "old-token" {
		t.Fatal("no fresh setup token", err)
	}
	if store.ResetAdmin() == nil {
		t.Fatal("reset without an administrator should say so")
	}
}

func TestTwoFactorEnrollmentAndRecoveryCodes(t *testing.T) {
	store, _, server, cookie, csrf := adminFixture(t)
	h := server.Handler()
	server.service.version = "test"
	op := func(body map[string]any) *httptest.ResponseRecorder {
		// The verification limit has its own tests.
		server.auth.reset("verify|127.0.0.1")
		return request(h, "POST", "/api/security", body, cookie, csrf)
	}
	w := op(map[string]any{"action": "begin", "password": testPassword})
	var begin struct{ Secret, URI, QR string }
	if err := json.Unmarshal(w.Body.Bytes(), &begin); err != nil || w.Code != 200 {
		t.Fatal(w.Code, err)
	}
	uri, err := url.Parse(begin.URI)
	if err != nil || uri.Scheme != "otpauth" || uri.Host != "totp" || uri.Query().Get("secret") != begin.Secret || uri.Query().Get("issuer") != "WireGuard Simple" || uri.Path != "/WireGuard Simple:admin" {
		t.Fatal("authenticator link", begin.URI, err)
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(begin.QR, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	key, _ := base32.StdEncoding.DecodeString(begin.Secret)
	if w = op(map[string]any{"action": "enable", "code": "000000x"}); w.Code != 400 {
		t.Fatal("wrong code", w.Code)
	}
	w = op(map[string]any{"action": "enable", "code": totp(key, time.Now().Unix()/30)})
	var enabled struct{ Recovery []string }
	if err := json.Unmarshal(w.Body.Bytes(), &enabled); err != nil || w.Code != 200 || len(enabled.Recovery) != 8 {
		t.Fatal(w.Code, w.Body.String())
	}
	stored, _ := store.policy()
	for _, code := range enabled.Recovery {
		if strings.Contains(strings.Join(stored.Recovery, " "), code) {
			t.Fatal("recovery codes stored in plain text")
		}
	}
	login := func(code string) int {
		server.auth.reset("login|127.0.0.1")
		return request(h, "POST", "/api/login", map[string]string{"username": "admin", "password": testPassword, "code": code}, nil, "").Code
	}
	if login("") != 401 || login("aaaaa-aaaaa") != 401 {
		t.Fatal("login without a second factor")
	}
	first := enabled.Recovery[0]
	if login(strings.ToUpper(strings.ReplaceAll(first, "-", " "))) != 200 {
		t.Fatal("recovery code rejected")
	}
	if login(first) != 401 {
		t.Fatal("recovery code reused")
	}
	w = request(h, "GET", "/api/security", nil, cookie, "")
	var info struct{ Recovery int }
	if json.Unmarshal(w.Body.Bytes(), &info) != nil || info.Recovery != 7 {
		t.Fatal("remaining codes", w.Body.String())
	}
	if w = op(map[string]any{"action": "disable", "password": testPassword, "code": enabled.Recovery[1]}); w.Code != 200 {
		t.Fatal("disable with recovery code", w.Code)
	}
	if p, _ := store.policy(); p.Secret != "" || len(p.Recovery) != 0 {
		t.Fatal("codes survive", p)
	}
}

func TestPanelPolicyUsesTheClientBehindATrustedProxy(t *testing.T) {
	_, _, server := fixture(t, "live")
	server.trustedProxy = netip.MustParseAddr("127.0.0.1")
	server.access.config = PanelAccess{Mode: "public", Allowlist: []string{"198.51.100.8"}}
	h := server.Handler()
	code := func(remote, realIP string) int {
		header := map[string]string{}
		if realIP != "" {
			header["X-Real-IP"] = realIP
		}
		return from(h, remote, "GET", "/api/session", "", header).Code
	}
	for _, tc := range []struct {
		remote, realIP string
		want           int
	}{
		{"127.0.0.1:9000", "198.51.100.8", 200},
		{"127.0.0.1:9000", "::ffff:198.51.100.8", 200},
		{"127.0.0.1:9000", "203.0.113.5", 403},
		{"127.0.0.1:9000", "not-an-address", 403},
		{"127.0.0.1:9000", "", 200},
		// Only the configured proxy may name another client.
		{"203.0.113.5:9000", "198.51.100.8", 403},
		{"198.51.100.8:9000", "203.0.113.5", 200},
	} {
		if got := code(tc.remote, tc.realIP); got != tc.want {
			t.Errorf("%+v: got %d", tc, got)
		}
	}
}

func TestPanelPolicyChangeDoesNotLockOutProxiedAdministrator(t *testing.T) {
	store, _, server, cookie, csrf := adminFixture(t)
	server.trustedProxy = netip.MustParseAddr("127.0.0.1")
	r, w := newRequest("PUT", "/api/panel-access", `{"mode":"public","allowlist":["198.51.100.8"]}`, cookie, csrf)
	r.Header.Set("X-Real-IP", "203.0.113.5")
	server.Handler().ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "temporary") {
		t.Fatal(w.Code, w.Body.String())
	}
	if p, _ := readPanelAccess(store.dir); len(p.Allowlist) != 0 {
		t.Fatal("policy that excludes the caller was saved")
	}
}

func TestSuccessfulLoginsAreNotRateLimited(t *testing.T) {
	_, _, server, _, _ := adminFixture(t)
	h := server.Handler()
	login := func(password string) int {
		return request(h, "POST", "/api/login", map[string]string{"username": "admin", "password": password}, nil, "").Code
	}
	for i := range 7 {
		if code := login(testPassword); code != 200 {
			t.Fatalf("login %d: %d", i+1, code)
		}
	}
	for range 5 {
		login("wrong")
	}
	if code := login(testPassword); code != 429 {
		t.Fatal("limit after failures", code)
	}
}

func TestLoginAndPasswordChecksHaveSeparateLimits(t *testing.T) {
	_, _, server, cookie, csrf := adminFixture(t)
	h := server.Handler()
	for range 6 {
		request(h, "POST", "/api/login", map[string]string{"username": "admin", "password": "wrong"}, nil, "")
	}
	idle := map[string]any{"action": "idle", "password": testPassword, "idle": 10}
	if w := request(h, "POST", "/api/security", idle, cookie, csrf); w.Code != 200 {
		t.Fatal("failed logins blocked the signed-in administrator", w.Code)
	}
	idle["password"] = "wrong"
	for range 5 {
		request(h, "POST", "/api/security", idle, cookie, csrf)
	}
	if w := request(h, "POST", "/api/security", idle, cookie, csrf); w.Code != 429 {
		t.Fatal("password checks are not limited", w.Code)
	}
}

func TestLinksFromOtherSitesOpenThePanel(t *testing.T) {
	_, _, server := fixture(t, "live")
	h := server.Handler()
	link := map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document", "Accept": "text/html"}
	if w := from(h, "127.0.0.1:1", "GET", "/", "", link); w.Code == 403 {
		t.Fatal("link blocked")
	}
	for _, tc := range []struct{ method, path, mode, dest string }{
		{"GET", "/api/session", "navigate", "document"}, {"POST", "/", "navigate", "document"}, {"GET", "/", "navigate", "iframe"}, {"GET", "/app.js", "no-cors", "script"},
	} {
		link["Sec-Fetch-Mode"], link["Sec-Fetch-Dest"] = tc.mode, tc.dest
		if w := from(h, "127.0.0.1:1", tc.method, tc.path, "", link); w.Code != 403 {
			t.Errorf("%+v: %d", tc, w.Code)
		}
	}
}

func TestBlockedBrowsersGetAReadablePage(t *testing.T) {
	_, _, server := fixture(t, "live")
	server.access.config = PanelAccess{Mode: "local"}
	h := server.Handler()
	w := from(h, "198.51.100.9:1", "GET", "/", "", map[string]string{"Accept": "text/html,*/*"})
	if w.Code != 403 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), "--reset-panel-access") {
		t.Fatal(w.Code, w.Header(), w.Body.String())
	}
	if w = from(h, "198.51.100.9:1", "GET", "/api/session", "", map[string]string{"Accept": "application/json"}); w.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatal("API error format changed")
	}
}

func TestServerLogDropsHandshakeNoise(t *testing.T) {
	var out bytes.Buffer
	log := newServerLog(&out)
	log.Print("http: TLS handshake error from 198.51.100.7:1: EOF")
	log.Print("http: panic serving 127.0.0.1:1: boom")
	if out.String() != "http: panic serving 127.0.0.1:1: boom\n" {
		t.Fatalf("%q", out.String())
	}
}
