package app

import (
	"bufio"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
)

func (s *HTTPServer) metrics(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.Settings()
	if err != nil || !cfg.MetricsEnabled {
		http.NotFound(w, r)
		return
	}
	_, ok := s.auth.get(r)
	if !ok {
		raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		digest := sha256.Sum256([]byte(raw))
		expected := s.store.MetricsHash()
		if len(raw) < 32 || len(raw) > 128 || expected == "" || subtle.ConstantTimeCompare([]byte(expected), []byte(hex.EncodeToString(digest[:]))) != 1 {
			apiError(w, 401, "Metrics access token required")
			return
		}
	}
	// A scrape reads the latest collection; it does not count as an open panel.
	s.service.mu.RLock()
	v := s.service.snapshot
	s.service.mu.RUnlock()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	writeMetrics(w, v)
}

func (s *HTTPServer) metricsToken(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.Settings()
	if err != nil || !cfg.MetricsEnabled {
		apiError(w, 409, "Enable and save metrics first")
		return
	}
	raw := token(32)
	hash := sha256.Sum256([]byte(raw))
	if err = s.store.SetMetricsHash(hex.EncodeToString(hash[:])); err != nil {
		apiError(w, 500, "Could not save access token")
		return
	}
	s.service.Event("info", "metrics.token", "Read-only metrics token rotated")
	jsonResponse(w, 201, map[string]string{"token": raw})
}

var labelValue = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// writeMetrics keeps every metric family together, as the text format requires.
func writeMetrics(out io.Writer, v Snapshot) {
	w := bufio.NewWriter(out)
	defer w.Flush()
	flag := func(on bool) int {
		if on {
			return 1
		}
		return 0
	}
	single := func(name string, value any) { fmt.Fprintf(w, "# TYPE %s gauge\n%s %v\n", name, name, value) }
	single("wgs_interface_up", flag(v.InterfaceUp))
	single("wgs_peers", len(v.Peers))
	single("wgs_memory_bytes", v.Resources.AppMemory)
	fmt.Fprintln(w, "# TYPE wgs_peer_info gauge")
	for _, p := range v.Peers {
		fmt.Fprintf(w, "wgs_peer_info{id=\"%s\",name=\"%s\",group=\"%s\",address=\"%s\"} 1\n", p.ID, labelValue.Replace(p.Name), labelValue.Replace(p.Group), labelValue.Replace(p.Address))
	}
	each := func(name, kind string, value func(PeerView) (any, bool)) {
		fmt.Fprintf(w, "# TYPE %s %s\n", name, kind)
		for _, p := range v.Peers {
			if n, ok := value(p); ok {
				fmt.Fprintf(w, "%s{id=\"%s\"} %v\n", name, p.ID, n)
			}
		}
	}
	each("wgs_peer_active", "gauge", func(p PeerView) (any, bool) { return flag(p.Status == "active"), true })
	each("wgs_peer_receive_bytes", "counter", func(p PeerView) (any, bool) { return p.RxBytes, true })
	each("wgs_peer_transmit_bytes", "counter", func(p PeerView) (any, bool) { return p.TxBytes, true })
	each("wgs_peer_last_handshake_seconds", "gauge", func(p PeerView) (any, bool) {
		if p.LastHandshake == nil {
			return nil, false
		}
		return p.LastHandshake.Unix(), true
	})
}
