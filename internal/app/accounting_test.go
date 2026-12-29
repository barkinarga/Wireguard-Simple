package app

import (
	"context"
	"testing"
	"time"
)

func controlWrites(t *testing.T, s *Store) (n int64) {
	t.Helper()
	if err := s.db.QueryRow("SELECT total_changes()").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return
}

// growing returns counters which rise on every read, like busy clients.
type growing struct {
	*DemoEngine
	reads uint64
}

func (g *growing) Read(_ context.Context, _ Server, peers []Peer) ([]RuntimePeer, bool, error) {
	g.reads++
	out := []RuntimePeer{}
	for _, p := range peers {
		if p.Enabled {
			out = append(out, RuntimePeer{PublicKey: p.PublicKey, Handshake: time.Now(), Rx: g.reads * 1000, Tx: g.reads * 10})
		}
	}
	return out, true, nil
}

func usageFixture(t *testing.T) (*Store, *Service) {
	t.Helper()
	store, service, _ := fixture(t, "demo")
	cfg := DefaultSettings()
	cfg.HistoryEnabled = true
	cfg.SampleSeconds = 3600
	if err := store.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	service.engine = &growing{DemoEngine: NewDemoEngine()}
	return store, service
}

func TestTrafficTotalsAreNotWrittenOnEveryPoll(t *testing.T) {
	store, service := usageFixture(t)
	ctx := context.Background()
	service.Collect(ctx)
	before := controlWrites(t, store)
	for range 10 {
		service.Collect(ctx)
	}
	if n := controlWrites(t, store) - before; n != 0 {
		t.Fatalf("%d rows rewritten by ten polls within one checkpoint interval", n)
	}
	// The panel still shows current totals.
	if got := service.Snapshot().Peers[0].Usage.Daily; got != 10*1010 {
		t.Fatal("live total", got)
	}
	if err := service.Flush(); err != nil {
		t.Fatal(err)
	}
	peers, _ := store.Peers()
	if peers[0].Usage.Daily != 10*1010 {
		t.Fatal("total lost at shutdown", peers[0].Usage.Daily)
	}
}

func TestPendingTotalsSurviveClientChanges(t *testing.T) {
	store, service := usageFixture(t)
	ctx := context.Background()
	service.Collect(ctx)
	service.Collect(ctx)
	service.Collect(ctx)
	peers, _ := store.Peers()
	off := false
	if err := service.ChangePeer(ctx, peers[1].ID, &off, false); err != nil {
		t.Fatal(err)
	}
	peers, _ = store.Peers()
	if peers[0].Usage.Daily != 2*1010 {
		t.Fatal("a client change must save pending totals, got", peers[0].Usage.Daily)
	}
	if err := service.changeClients(ctx, ClientChange{IDs: []string{peers[0].ID}, Action: "rotate"}); err != nil {
		t.Fatal(err)
	}
	service.Collect(ctx)
	got := service.Snapshot().Peers[0].Usage.Daily
	if got < 2*1010 || got > 2*1010+4*1010 {
		t.Fatal("total after key rotation", got)
	}
}

func TestQuotaStillStopsAccessImmediately(t *testing.T) {
	store, service := usageFixture(t)
	ctx := context.Background()
	server, _ := store.Server()
	peers, _ := store.Peers()
	peers[0].Quota = 1500
	if err := store.SaveControl(server, peers); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		service.Collect(ctx)
	}
	peers, _ = store.Peers()
	if peers[0].Enabled || !peers[0].QuotaPaused {
		t.Fatal("quota not enforced from in-memory totals")
	}
}

func TestClearHistoryDropsPendingTotals(t *testing.T) {
	_, service := usageFixture(t)
	ctx := context.Background()
	service.Collect(ctx)
	service.Collect(ctx)
	if err := service.ClearHistory(); err != nil {
		t.Fatal(err)
	}
	if err := service.Flush(); err != nil {
		t.Fatal(err)
	}
	peers, _ := service.store.Peers()
	if peers[0].Usage.Daily != 0 {
		t.Fatal("cleared totals came back", peers[0].Usage.Daily)
	}
}
