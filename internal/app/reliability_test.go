package app

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type measuredEngine struct {
	*DemoEngine
	current []RuntimePeer
	applies int
	fail    bool
}

func (m *measuredEngine) Read(ctx context.Context, s Server, p []Peer) ([]RuntimePeer, bool, error) {
	return m.current, true, nil
}
func (m *measuredEngine) Apply(ctx context.Context, s Server, p []Peer) error {
	m.applies++
	if m.fail {
		return context.Canceled
	}
	return nil
}
func TestImportPreviewAndReconcile(t *testing.T) {
	st, svc, _ := fixture(t, "demo")
	s, _ := st.Server()
	p, _ := st.Peers()
	until := time.Now().Add(24 * time.Hour).UTC()
	p[0].ExpiresAt = &until
	p[0].Keepalive = 25
	p[0].Group = "Family"
	s.DNS = "192.0.2.1"
	if e := st.SaveControl(s, p); e != nil {
		t.Fatal(e)
	}
	m := &measuredEngine{}
	svc.engine = m
	svc.mode = "live"
	for _, q := range p {
		if q.Enabled {
			m.current = append(m.current, RuntimePeer{PublicKey: q.PublicKey, Address: q.Address, Keepalive: q.Keepalive, PresharedKey: q.PresharedKey})
		}
	}
	ctx := context.Background()
	if svc.Import(ctx, serverConfig(s, p[:1], true)) == nil {
		t.Fatal("accepted stale import")
	}
	raw := serverConfig(s, p, true)
	report, e := svc.importPlan(ctx, raw, true)
	if e != nil || report.Matched != 5 || report.Retained != 1 {
		t.Fatal(e, report)
	}
	if e = svc.Import(ctx, raw); e != nil {
		t.Fatal(e)
	}
	saved, e := st.Server()
	if e != nil || saved.DNS != s.DNS {
		t.Fatal("import replaced saved DNS")
	}
	after, _ := st.Peers()
	if len(after) != 6 || after[0].PrivateKey != p[0].PrivateKey || after[0].Keepalive != 25 || after[0].Group != "Family" || !after[0].ExpiresAt.Equal(until) || after[5].Enabled || m.applies != 0 {
		t.Fatal("lost local state")
	}
	m.current[0].Address = "10.64.0.250/32"
	if svc.Import(ctx, raw) == nil {
		t.Fatal("wrong address")
	}
}
func TestMonitorRecoversAndBatchesExpiry(t *testing.T) {
	st, svc, h := fixture(t, "demo")
	ctx, cancel := context.WithCancel(context.Background())
	m := &measuredEngine{}
	svc.engine = m
	s, _ := st.Server()
	p, _ := st.Peers()
	past := time.Now().Add(-time.Minute)
	for i := range p {
		p[i].ExpiresAt = &past
	}
	if e := st.SaveControl(s, p); e != nil {
		t.Fatal(e)
	}
	if _, e := st.db.Exec("UPDATE config SET value='bad' WHERE key='settings'"); e != nil {
		t.Fatal(e)
	}
	svc.mu.Lock()
	svc.snapshot.UpdatedAt = past.Add(-time.Minute)
	svc.mu.Unlock()
	if w := request(h.Handler(), "GET", "/healthz", nil, nil, ""); w.Code != 503 {
		t.Fatal("stale health", w.Code)
	}
	done := make(chan struct{})
	go func() { defer close(done); svc.Run(ctx) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(6 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("no monitoring warning")
		}
		if strings.Contains(strings.Join(svc.Snapshot().Warnings, " "), "Retrying") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if e := st.SaveSettings(DefaultSettings()); e != nil {
		t.Fatal(e)
	}
	for svc.Snapshot().UpdatedAt.Before(past) {
		if time.Now().After(deadline) {
			t.Fatal("monitor did not resume")
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	<-done
	if m.applies != 1 {
		t.Fatal("expected one apply", m.applies)
	}
	for _, p := range svc.Snapshot().Peers {
		if p.Enabled {
			t.Fatal("still enabled")
		}
	}
}
func TestRetentionFailurePreservesRecords(t *testing.T) {
	st, _, h := fixture(t, "demo")
	cfg := DefaultSettings()
	db, e := st.openTelemetry(cfg)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO records(time,kind,value) VALUES(?,'sample','{}')", time.Now().Add(-48*time.Hour).Unix()); e != nil {
		t.Fatal(e)
	}
	if _, e = st.db.Exec("PRAGMA query_only=ON"); e != nil {
		t.Fatal(e)
	}
	cookie, csrf := demoLogin(t, h.Handler())
	cfg.RetentionDays = 1
	w := request(h.Handler(), "PUT", "/api/settings", cfg, cookie, csrf)
	var n int
	if e = db.QueryRow("SELECT count(*) FROM records").Scan(&n); e != nil || n != 1 || w.Code != 500 {
		t.Fatal("destructive failure", n, e, w.Code)
	}
}
func TestQuotaBoundariesAndBatch(t *testing.T) {
	st, svc, _ := fixture(t, "demo")
	ctx := context.Background()
	s, _ := st.Server()
	p, _ := st.Peers()
	now := time.Date(2026, 1, 31, 22, 0, 0, 0, time.UTC)
	m := &measuredEngine{}
	svc.engine = m
	p[0].Quota = 100
	r := map[string]RuntimePeer{p[0].PublicKey: {Rx: 1000, Tx: 400}}
	if e := svc.account(ctx, s, p, r, DefaultSettings(), now); e != nil {
		t.Fatal(e)
	}
	r[p[0].PublicKey] = RuntimePeer{Rx: 1090, Tx: 410}
	if e := svc.account(ctx, s, p, r, DefaultSettings(), now); e != nil || p[0].Enabled || !p[0].QuotaPaused || p[0].Usage.Daily != 100 {
		t.Fatal("limit", e)
	}
	if e := svc.account(ctx, s, p, nil, DefaultSettings(), now.Add(24*time.Hour)); e != nil || !p[0].Enabled || p[0].Usage.Monthly != 0 {
		t.Fatal("renewal", e)
	}
	ids := []string{p[0].ID, p[1].ID}
	if e := svc.changeClients(ctx, ClientChange{Action: "pause", IDs: ids}); e != nil {
		t.Fatal(e)
	}
	if e := svc.changeClients(ctx, ClientChange{Action: "delete", IDs: []string{ids[0], "missing"}}); e == nil {
		t.Fatal("non-atomic")
	}
	if e := svc.changeClients(ctx, ClientChange{Action: "rotate", IDs: ids[:1]}); e != nil {
		t.Fatal(e)
	}
	later, _ := st.Peers()
	if len(later) != len(p) || later[1].Enabled || later[0].Enabled || p[0].PublicKey == later[0].PublicKey {
		t.Fatal("batch mutation")
	}
}
func TestSecurityLifecycle(t *testing.T) {
	if _, e := hashPassword("şşşşşş"); e == nil {
		t.Fatal("bytes used for password length")
	}
	if totp([]byte("12345678901234567890"), 1) != "287082" {
		t.Fatal("RFC 6238")
	}
	st, _, s := fixture(t, "live")
	h := s.Handler()
	pass := "example-demo-password"
	hash, _ := hashPassword(pass)
	if e := st.CreateAdmin("admin", hash); e != nil {
		t.Fatal(e)
	}
	a := httptest.NewRecorder()
	me := s.auth.create(a, "admin")
	cookie := a.Result().Cookies()[0]
	b := httptest.NewRecorder()
	s.auth.create(b, "admin")
	op := func(name, code string) *httptest.ResponseRecorder {
		return request(h, "POST", "/api/security", map[string]any{"action": name, "password": pass, "code": code, "idle": 10}, cookie, me.CSRF)
	}
	w := op("begin", "")
	var body map[string]string
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil {
		t.Fatal(w.Code)
	}
	key, e := base32.StdEncoding.DecodeString(body["secret"])
	if e != nil {
		t.Fatal(e)
	}
	code := totp(key, time.Now().Unix()/30)
	if w = op("enable", code); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w = request(h, "GET", "/api/security", nil, b.Result().Cookies()[0], ""); w.Code != 401 {
		t.Fatal("other session alive")
	}
	if s.loginCode(code) || s.loginCode("") {
		t.Fatal("replay")
	}
	if w = op("idle", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if s.auth.active(me, time.Now().Add(time.Hour)) {
		t.Fatal("idle session")
	}
	if e = st.ResetTwoFactor(); e != nil || !s.loginCode("") {
		t.Fatal(e)
	}
	if !newer("v0.5.0", "0.4.16") || newer("v0.4.10", "0.4.16") {
		t.Fatal("release order")
	}
}
func TestArchiveIntegrityAndFreshMigration(t *testing.T) {
	st, _, _ := fixture(t, "demo")
	s, _ := st.Server()
	peers, _ := st.Peers()
	pass := "test-only-secret!"
	raw, e := (vpnArchive{s, peers}).encode(pass)
	if e != nil || strings.Contains(raw, s.PrivateKey) {
		t.Fatal(e)
	}
	if _, e = readArchive(raw, "incorrect"); e == nil {
		t.Fatal("wrong password")
	}
	if _, e = readArchive(raw[:len(raw)-8]+"AAAAAAAA", pass); e == nil {
		t.Fatal("altered archive")
	}
	fresh, e := OpenStore(t.TempDir(), "wg0")
	if e != nil {
		t.Fatal(e)
	}
	defer fresh.Close()
	if e = fresh.RestoreFresh(raw, pass, "wg0"); e != nil {
		t.Fatal(e)
	}
	copy, e := fresh.Peers()
	if e != nil || len(copy) != len(peers) || copy[0].PrivateKey != peers[0].PrivateKey {
		t.Fatal("migration")
	}
	if fresh.RestoreFresh(raw, pass, "wg0") == nil {
		t.Fatal("overwritten")
	}
}

func TestAccessGuardAndAuthenticatedRestore(t *testing.T) {
	st, svc, s := fixture(t, "live")
	h := s.Handler()
	pass := "example-only-passphrase"
	hash, _ := hashPassword(pass)
	if err := st.CreateAdmin("owner", hash); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	me := s.auth.create(rec, "owner")
	cookie := rec.Result().Cookies()[0]
	r := httptest.NewRequest("PUT", "http://127.0.0.1:8787/api/panel-access", strings.NewReader(`{"mode":"local"}`))
	r.RemoteAddr = "192.0.2.4:9900"
	r.AddCookie(cookie)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-CSRF-Token", me.CSRF)
	result := httptest.NewRecorder()
	h.ServeHTTP(result, r)
	policy, e := readPanelAccess(st.dir)
	if result.Code != 200 || !strings.Contains(result.Body.String(), "temporary") || e != nil || policy.Mode != "public" || s.panelAllowed(r) {
		t.Fatal("policy persisted or did not apply")
	}
	if w := request(h, "PUT", "/api/panel-access", PanelAccess{Mode: "public"}, cookie, me.CSRF); w.Code != 200 || !s.panelAllowed(r) {
		t.Fatal("permitted session failed to recover access")
	}
	if w := request(h, "POST", "/api/backup", map[string]string{}, nil, ""); w.Code != 401 {
		t.Fatal("backup requires login")
	}
	body := map[string]any{"password": pass, "passphrase": "this is an archive password"}
	p, err := svc.CreatePeer(context.Background(), "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	b := request(h, "POST", "/api/backup", body, cookie, me.CSRF)
	var resultData map[string]string
	if b.Code != 200 || json.Unmarshal(b.Body.Bytes(), &resultData) != nil || !strings.HasPrefix(resultData["archive"], archiveHeader) {
		t.Fatal("bad export", b.Code)
	}
	op := ClientChange{IDs: []string{p.ID}, Action: "edit", Name: "changed", Group: "test", Quota: 1 << 30, Options: &ClientConfigOptions{Endpoint: "example.com"}}
	if w := request(h, "POST", "/api/clients", op, cookie, me.CSRF); w.Code != 200 {
		t.Fatal(w.Code)
	}
	body["archive"] = resultData["archive"]
	w := request(h, "POST", "/api/restore", body, cookie, me.CSRF)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "count") {
		t.Fatal("preview failed", w.Code)
	}
	current, _ := st.Peers()
	if current[0].Name != "changed" {
		t.Fatal("preview wrote state")
	}
	body["confirm"] = true
	if w = request(h, "POST", "/api/restore", body, cookie, me.CSRF); w.Code != 200 {
		t.Fatal("restore failed", w.Code)
	}
	current, _ = st.Peers()
	if current[0].Name != "test" || current[0].PublicKey != p.PublicKey {
		t.Fatal("restore did not preserve keys")
	}
}
func TestClientWritesDoNotRewriteNeighbors(t *testing.T) {
	st, svc, _ := fixture(t, "demo")
	peers, _ := st.Peers()
	_, err := st.db.Exec("CREATE TEMP TRIGGER guard BEFORE UPDATE ON peers WHEN OLD.id!='" + peers[0].ID + "' BEGIN SELECT RAISE(ABORT,'unrelated write'); END")
	if err != nil {
		t.Fatal(err)
	}
	m := &measuredEngine{fail: true}
	svc.engine = m
	until := time.Now().AddDate(0, 1, 0)
	c := ClientChange{IDs: []string{peers[0].ID}, Action: "edit", Name: "new", ExpiresAt: &until}
	if e := svc.changeClients(context.Background(), c); e != nil || m.applies != 0 {
		t.Fatal("metadata change touched network", e)
	}
	if e := svc.changeClients(context.Background(), ClientChange{IDs: c.IDs, Action: "pause"}); e == nil {
		t.Fatal("ignored apply failure")
	}
	after, _ := st.Peers()
	if !after[0].Enabled || after[0].Name != "new" || !after[0].ExpiresAt.Equal(until) {
		t.Fatal("unexpected state")
	}
}
