package app

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestServeWaitsForRunningRequests(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := probe.Addr().String()
	probe.Close()
	started, finished := make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		time.Sleep(300 * time.Millisecond)
		close(finished)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, handler, address, "", "") }()
	go func() {
		for range 50 {
			if res, err := http.Get("http://" + address); err == nil {
				res.Body.Close()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	<-started
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
	default:
		t.Fatal("server stopped while a change was still being applied")
	}
}

func TestClosedBrowserDoesNotMarkTheInterfaceDown(t *testing.T) {
	_, service, server := fixture(t, "demo")
	service.engine = contextEngine{}
	h := server.Handler()
	cookie, csrf := demoLogin(t, h)
	service.Collect(context.Background())
	id := service.Snapshot().Peers[0].ID
	ctx, cancel := context.WithCancel(context.Background())
	service.engine = contextEngine{cancel: cancel}
	r, w := newRequest("PATCH", "/api/peers/"+id, `{"enabled":false}`, cookie, csrf)
	h.ServeHTTP(w, r.WithContext(ctx))
	if v := service.Snapshot(); !v.InterfaceUp {
		t.Fatal("a cancelled request reported the VPN interface as stopped")
	}
}

// contextEngine fails like an external command when its caller has gone away.
type contextEngine struct{ cancel context.CancelFunc }

func (contextEngine) Read(ctx context.Context, _ Server, _ []Peer) ([]RuntimePeer, bool, error) {
	return nil, ctx.Err() == nil, ctx.Err()
}
func (e contextEngine) Apply(context.Context, Server, []Peer) error {
	if e.cancel != nil {
		e.cancel()
	}
	return nil
}
