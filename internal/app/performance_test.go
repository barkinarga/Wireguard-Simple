package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// scriptedEngine reports whatever the test sets.
type scriptedEngine struct{ peers []RuntimePeer }

func (e *scriptedEngine) Read(context.Context, Server, []Peer) ([]RuntimePeer, bool, error) {
	return slices.Clone(e.peers), true, nil
}
func (e *scriptedEngine) Apply(context.Context, Server, []Peer) error { return nil }

func TestStaticFilesAreCompressedAndRevalidated(t *testing.T) {
	_, service, _ := fixture(t, "demo")
	script := strings.Repeat("console.log('wireguard');\n", 400)
	server, err := NewHTTP(service, fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}, "app.js": {Data: []byte(script)}}, "", false, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	h := server.Handler()
	w := from(h, "127.0.0.1:1", "GET", "/app.js", "", map[string]string{"Accept-Encoding": "gzip, br"})
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || w.Body.Len() > len(script)/4 || !strings.Contains(w.Header().Get("Content-Type"), "javascript") {
		t.Fatal("not compressed", w.Code, w.Header(), w.Body.Len())
	}
	if w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatal("not cacheable", w.Header())
	}
	reader, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(reader); string(got) != script {
		t.Fatal("content changed")
	}
	if again := from(h, "127.0.0.1:1", "GET", "/app.js", "", map[string]string{"If-None-Match": w.Header().Get("ETag")}); again.Code != 304 || again.Body.Len() != 0 {
		t.Fatal("not revalidated", again.Code)
	}
	if plain := from(h, "127.0.0.1:1", "GET", "/app.js", "", nil); plain.Header().Get("Content-Encoding") != "" || plain.Body.String() != script {
		t.Fatal("plain clients need plain content")
	}
	if page := from(h, "127.0.0.1:1", "GET", "/", "", nil); page.Code != 200 || page.Body.String() != "<!doctype html>" || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Fatal("index", page.Code, page.Header())
	}
	if missing := from(h, "127.0.0.1:1", "GET", "/embed.go", "", nil); missing.Code != 404 {
		t.Fatal("unknown file", missing.Code)
	}
}

func snapshotSince(t *testing.T, server *HTTPServer, cookie, cursor string) (v SnapshotUpdate, size int) {
	t.Helper()
	w := from(server.Handler(), "127.0.0.1:1", "GET", "/api/snapshot?since="+cursor, "", map[string]string{"Cookie": cookie})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	size = w.Body.Len()
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v, size
}

func TestSnapshotSendsOnlyChanges(t *testing.T) {
	store, service, server := fixture(t, "demo")
	engine := &scriptedEngine{}
	service.engine = engine
	peers, _ := store.Peers()
	for _, p := range peers {
		engine.peers = append(engine.peers, RuntimePeer{PublicKey: p.PublicKey, Rx: 100, Tx: 100})
	}
	ctx := context.Background()
	service.Collect(ctx)
	service.Collect(ctx)
	c, _ := demoLogin(t, server.Handler())
	cookie := c.Name + "=" + c.Value

	full, fullSize := snapshotSince(t, server, cookie, "")
	if full.Delta || full.Cursor == "" || len(full.Peers) != len(peers) || len(full.Points) < 2 {
		t.Fatalf("full snapshot: delta %v, %d peers, %d points", full.Delta, len(full.Peers), len(full.Points))
	}
	if next, _ := snapshotSince(t, server, cookie, full.Cursor); !next.Delta || len(next.Peers)+len(next.Points)+len(next.Events)+len(next.Order) != 0 || next.Cursor != full.Cursor {
		t.Fatalf("nothing changed, got %+v", next)
	}

	engine.peers[1].Rx = 5000
	service.Collect(ctx)
	service.Event("info", "test", "one")
	next, size := snapshotSince(t, server, cookie, full.Cursor)
	if len(next.Peers) != 1 || next.Peers[0].ID != peers[1].ID || next.Peers[0].RxBytes != 5000 || len(next.Points) != 1 || len(next.Events) != 1 || next.Events[0].Detail != "one" || next.Order != nil {
		t.Fatalf("one changed client, got %+v", next)
	}
	if size > fullSize/2 {
		t.Fatalf("update of %d bytes for a snapshot of %d", size, fullSize)
	}

	if err := service.ChangePeer(ctx, peers[0].ID, nil, true); err != nil {
		t.Fatal(err)
	}
	service.Collect(ctx)
	removed, _ := snapshotSince(t, server, cookie, next.Cursor)
	if len(removed.Order) != len(peers)-1 || slices.Contains(removed.Order, peers[0].ID) {
		t.Fatalf("removed client missing from order: %v", removed.Order)
	}
	for _, stale := range []string{"1-2-3", "x", "9999999999999999999999-1-1", strings.Replace(full.Cursor, "-", "-9", 1)} {
		if v, _ := snapshotSince(t, server, cookie, stale); v.Delta || len(v.Peers) != len(peers)-1 {
			t.Fatalf("cursor %q must return everything", stale)
		}
	}
}

func TestLongEventBurstsAreNotSentTwice(t *testing.T) {
	_, service, _ := fixture(t, "demo")
	cursor := service.SnapshotSince("").Cursor
	for range 500 {
		service.Event("info", "test", "burst")
	}
	update := service.SnapshotSince(cursor)
	if len(update.Events) != 200 {
		t.Fatal(len(update.Events))
	}
	if again := service.SnapshotSince(update.Cursor); len(again.Events) != 0 {
		t.Fatal(len(again.Events))
	}
}

func TestLargeAPIResponsesAreCompressed(t *testing.T) {
	_, _, server := fixture(t, "demo")
	h := server.Handler()
	c, _ := demoLogin(t, h)
	header := map[string]string{"Cookie": c.Name + "=" + c.Value, "Accept-Encoding": "gzip"}
	w := from(h, "127.0.0.1:1", "GET", "/api/snapshot", "", header)
	if w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Header())
	}
	reader, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	var v Snapshot
	if err = json.NewDecoder(reader).Decode(&v); err != nil || len(v.Peers) != 6 {
		t.Fatal(err, len(v.Peers))
	}
	// Responses that hold secrets stay uncompressed.
	if w = from(h, "127.0.0.1:1", "GET", "/api/session", "", header); w.Header().Get("Content-Encoding") != "" {
		t.Fatal("session compressed")
	}
}

func TestHistoryStoresTotalsOnlyAndReadsOldSamples(t *testing.T) {
	store, service, _ := fixture(t, "demo")
	cfg := DefaultSettings()
	cfg.HistoryEnabled = true
	if err := store.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	service.Collect(context.Background())
	var raw string
	if err := store.telemetry.QueryRow(`SELECT value FROM records WHERE kind='sample'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "peers") || len(raw) > 200 {
		t.Fatal("client counters stored", raw)
	}
	old := `{"point":{"time":"2026-01-02T03:04:05Z","rx":40,"tx":20,"active":2},"peers":[{"id":"a","rx":1,"tx":2}]}`
	now := time.Now().Unix()
	for i, at := range []int64{now - 7200, now - 7199, now - 40*3600} {
		value := old
		if i == 1 {
			value = strings.Replace(old, `"rx":40`, `"rx":60`, 1)
		}
		if _, err := store.telemetry.Exec(`INSERT INTO records(time,kind,value) VALUES(?,'sample',?)`, at, value); err != nil {
			t.Fatal(err)
		}
	}
	points, err := store.History(24 * time.Hour)
	if err != nil || len(points) != 2 || points[0].Rx != 50 || points[0].Tx != 20 || points[0].Active != 2 {
		t.Fatalf("averaged day: %+v %v", points, err)
	}
	if age := time.Since(points[0].Time); age < 119*time.Minute || age > 121*time.Minute {
		t.Fatal("sample time", age)
	}
	if points, _ = store.History(time.Hour); len(points) != 1 {
		t.Fatal("last hour", len(points))
	}
	if points, _ = store.History(72 * time.Hour); len(points) != 3 {
		t.Fatal("three days", len(points))
	}
}

func TestHistoryRangeParameter(t *testing.T) {
	store, _, server := fixture(t, "demo")
	cfg := DefaultSettings()
	cfg.HistoryEnabled = true
	if err := store.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	h := server.Handler()
	c, _ := demoLogin(t, h)
	for query, want := range map[string]int{"": 200, "?hours=1": 200, "?hours=720": 200, "?hours=0": 400, "?hours=721": 400, "?hours=x": 400} {
		if w := request(h, "GET", "/api/history"+query, nil, c, ""); w.Code != want {
			t.Errorf("%q: %d", query, w.Code)
		}
	}
}

func TestMetricsScrapesDoNotKeepFastPolling(t *testing.T) {
	store, service, server := fixture(t, "demo")
	cfg := DefaultSettings()
	cfg.MetricsEnabled = true
	if err := store.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	h := server.Handler()
	c, _ := demoLogin(t, h)
	service.lastView = time.Time{}
	if w := request(h, "GET", "/metrics", nil, c, ""); w.Code != 200 || !service.lastView.IsZero() {
		t.Fatal("scrape counted as an open panel", w.Code)
	}
}

func TestMetricsFormat(t *testing.T) {
	peers := []PeerView{
		{ID: "a", Name: `Ofis "PC" \ Şube`, Group: "Ev", Address: "10.64.0.2/32", RxBytes: 5, TxBytes: 6, Status: "active", LastHandshake: &time.Time{}},
		{ID: "b", Name: "Phone", RxBytes: 7, TxBytes: 8},
	}
	handshake := time.Unix(1700000000, 0)
	peers[0].LastHandshake = &handshake
	var out bytes.Buffer
	writeMetrics(&out, Snapshot{Peers: peers, InterfaceUp: true, Resources: Resources{AppMemory: 9}})
	want := `# TYPE wgs_interface_up gauge
wgs_interface_up 1
# TYPE wgs_peers gauge
wgs_peers 2
# TYPE wgs_memory_bytes gauge
wgs_memory_bytes 9
# TYPE wgs_peer_info gauge
wgs_peer_info{id="a",name="Ofis \"PC\" \\ Şube",group="Ev",address="10.64.0.2/32"} 1
wgs_peer_info{id="b",name="Phone",group="",address=""} 1
# TYPE wgs_peer_active gauge
wgs_peer_active{id="a"} 1
wgs_peer_active{id="b"} 0
# TYPE wgs_peer_receive_bytes counter
wgs_peer_receive_bytes{id="a"} 5
wgs_peer_receive_bytes{id="b"} 7
# TYPE wgs_peer_transmit_bytes counter
wgs_peer_transmit_bytes{id="a"} 6
wgs_peer_transmit_bytes{id="b"} 8
# TYPE wgs_peer_last_handshake_seconds gauge
wgs_peer_last_handshake_seconds{id="a"} 1700000000
`
	if out.String() != want {
		t.Fatal(out.String())
	}
}

func TestSnapshotResponseTimeStaysLowWithManyClients(t *testing.T) {
	_, service, server := fixture(t, "demo")
	views := make([]PeerView, 1024)
	for i := range views {
		views[i] = PeerView{ID: token(12), Name: "Client", PublicKey: token(32)}
	}
	service.mu.Lock()
	service.setPeers(views)
	service.mu.Unlock()
	cursor := service.SnapshotSince("").Cursor
	service.mu.Lock()
	service.setPeers(slices.Clone(views))
	service.mu.Unlock()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "http://127.0.0.1:8787/api/snapshot?since="+cursor, nil)
	server.snapshot(w, r)
	if w.Body.Len() > 4096 {
		t.Fatal("unchanged clients sent again", w.Body.Len())
	}
}

// Rates need two readings, so a restart must not show up as a drop to zero.
func TestFirstReadingIsNotASample(t *testing.T) {
	store, _, _ := fixture(t, "live")
	settings, err := store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	settings.HistoryEnabled = true
	if err = store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	service, err := NewService(store, &scriptedEngine{}, "live", "test")
	if err != nil {
		t.Fatal(err)
	}
	for want := range 2 {
		stored, err := store.History(time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if live := len(service.Snapshot().Points); live != want || len(stored) != want {
			t.Fatal("samples after reading", want+1, live, len(stored))
		}
		service.Collect(context.Background())
	}
}
