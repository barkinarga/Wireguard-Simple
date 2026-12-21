package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestConnectionIntervals(t *testing.T) {
	st, svc, _ := fixture(t, "demo")
	cfg := DefaultSettings()
	now := time.Now().UTC().Truncate(24 * time.Hour).Add(10 * time.Hour)
	p := PeerView{ID: "a", Name: "Laptop", Endpoint: "192.0.2.5:1", Status: "active", RxBytes: 100, TxBytes: 40}
	observe := func(sec int) {
		t.Helper()
		if err := svc.observe(cfg, now.Add(time.Duration(sec)*time.Second), []PeerView{p}); err != nil {
			t.Fatal(err)
		}
	}
	cfg.HistoryEnabled = true
	observe(0)
	if svc.observed != nil {
		t.Fatal("history alone recorded source addresses")
	}
	cfg.StandardEnabled = true
	observe(1)
	p.Endpoint = "192.0.2.5:2"
	p.RxBytes += 11
	p.TxBytes += 7
	observe(20)
	p.Endpoint = "[2001:db8::1]:3"
	observe(30)
	p.RxBytes += 9
	observe(45)
	p.Status = "idle"
	observe(60)
	p.Status = "active"
	observe(80)
	p.RxBytes = 0
	observe(90)
	observe(200)
	p.RxBytes += 42
	observe(260)
	rows, err := st.connections(t.Context(), cfg, "a", now, now.Add(time.Hour))
	if err != nil || len(rows) != 5 {
		t.Fatal(rows, err)
	}
	if rows[0].Rx != 42 || rows[0].Last.Sub(rows[0].Start) != time.Minute {
		t.Fatal(rows[0])
	}
	if rows[4].IP != "192.0.2.5" || rows[4].Rx != 11 || rows[4].Tx != 7 || rows[4].Last.Sub(rows[4].Start) != 19*time.Second || rows[3].IP != "2001:db8::1" || rows[3].Rx != 9 {
		t.Fatal(rows)
	}
	if other, err := st.connections(t.Context(), cfg, "b", now, now.Add(time.Hour)); err != nil || len(other) != 0 {
		t.Fatal(other, err)
	}
	cfg.StandardEnabled = false
	observe(201)
	if svc.observed != nil {
		t.Fatal("recording did not stop")
	}
}

func TestConnectionAPI(t *testing.T) {
	store, svc, s := fixture(t, "demo")
	h := s.Handler()
	cookie, csrf := demoLogin(t, h)
	path := "/api/connections"
	if w := request(h, "GET", path, nil, nil, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	get := func(path string, code int) string {
		t.Helper()
		w := request(h, "GET", path, nil, cookie, csrf)
		if w.Code != code {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	get(path, 409)
	cfg := DefaultSettings()
	cfg.StandardEnabled = true
	if w := request(h, "PUT", "/api/settings", cfg, cookie, csrf); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	cfg, err := store.Settings()
	if err != nil || !cfg.AuditEnabled || !cfg.HistoryEnabled {
		t.Fatal(cfg, err)
	}
	get(path+"?day=invalid", 400)
	if strings.TrimSpace(get(path+"?day=2000-01-01", 200)) != "[]" {
		t.Fatal("date filter")
	}
	var rows []connection
	raw := get(path, 200)
	if err := json.Unmarshal([]byte(raw), &rows); err != nil || len(rows) != 4 || strings.Contains(raw, "Key") || strings.Contains(raw, ":42000") {
		t.Fatal(raw)
	}
	if w := request(h, "DELETE", "/api/history", nil, cookie, csrf); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	for _, p := range svc.observed {
		if !p.Start.After(rows[0].Start) {
			t.Fatal("old interval survived cleanup")
		}
	}
}
