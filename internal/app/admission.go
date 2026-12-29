package app

import (
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// clientIP names the client behind the trusted proxy, or the socket peer for
// every other connection. A proxy header that does not hold exactly one address
// is not valid.
func (s *HTTPServer) clientIP(r *http.Request) (client netip.Addr, valid bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	peer = peer.Unmap()
	if !s.trustedProxy.IsValid() || peer != s.trustedProxy {
		return peer, true
	}
	// The configured proxy must overwrite the header with one address.
	values := r.Header.Values("X-Real-IP")
	if len(values) == 0 {
		return peer, true
	}
	if len(values) == 1 {
		if ip, err := netip.ParseAddr(strings.TrimSpace(values[0])); err == nil && ip.Zone() == "" {
			return ip.Unmap(), true
		}
	}
	return peer, false
}
func (s *HTTPServer) source(r *http.Request) string {
	if ip, _ := s.clientIP(r); ip.IsValid() {
		return ip.String()
	}
	return r.RemoteAddr
}

func (s *HTTPServer) allowedRequest(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" && !openedFromLink(r) {
		return false
	}
	if s.origin != "" {
		u, err := url.Parse(s.origin)
		if err != nil || !strings.EqualFold(r.Host, u.Host) {
			return false
		}
		return r.Header.Get("Origin") == "" || r.Header.Get("Origin") == s.origin
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || (s.mode == "demo" && !ip.IsLoopback())) {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		return origin == scheme+"://"+r.Host
	}
	return true
}

// A bookmark or link on another site may open the page itself, which holds no
// data. Everything the page loads afterwards is a same-origin request.
func openedFromLink(r *http.Request) bool {
	return r.Method == "GET" && r.URL.Path == "/" && r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document"
}

const blockedPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Access blocked</title></head>
<body><h1>Access blocked</h1>
<p>Open the panel with the address shown at the end of its installation.</p>
<p>If your IP address is no longer allowed, reset panel access on the server over SSH:</p>
<pre>sudo systemctl stop wgsimple
sudo /usr/local/bin/wgsimple --mode live --data-dir /var/lib/wgsimple --reset-panel-access public
sudo systemctl start wgsimple</pre>
</body></html>
`

func blocked(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		apiError(w, 403, "Use the allowed panel address")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(403)
	_, _ = io.WriteString(w, blockedPage)
}

// Scanners and browsers that have not accepted a self-signed certificate cause
// a steady stream of handshake errors; they would bury real problems.
type serverLog struct{ out io.Writer }

func (l serverLog) Write(b []byte) (int, error) {
	if strings.Contains(string(b), "TLS handshake error") {
		return len(b), nil
	}
	return l.out.Write(b)
}
func newServerLog(out io.Writer) *log.Logger { return log.New(serverLog{out}, "", 0) }
