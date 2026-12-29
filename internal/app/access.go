package app

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// PanelAccess controls HTTP admission, independently of VPN client access.
type PanelAccess struct {
	Mode      string   `json:"mode"`
	Allowlist []string `json:"allowlist"`
}

func (p PanelAccess) Validate() error {
	if p.Mode != "public" && p.Mode != "local" && p.Mode != "lan" {
		return errors.New("Panel access must be public, local, or lan")
	}
	if len(p.Allowlist) > 64 {
		return errors.New("At most 64 IP addresses or CIDRs are allowed")
	}
	for _, entry := range p.Allowlist {
		if _, err := netip.ParseAddr(entry); err == nil {
			continue
		}
		if _, err := netip.ParsePrefix(entry); err != nil {
			return errors.New("Allowlist entries must be IP addresses or CIDRs")
		}
	}
	return nil
}

func (p PanelAccess) allows(raw string) bool {
	host, _, err := net.SplitHostPort(raw)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && p.allowsIP(ip.Unmap())
}
func (p PanelAccess) allowsIP(ip netip.Addr) bool {
	if ip.IsLoopback() {
		return true
	}
	if p.Mode == "local" || (p.Mode == "lan" && !ip.IsPrivate()) {
		return false
	}
	if len(p.Allowlist) == 0 {
		return true
	}
	for _, entry := range p.Allowlist {
		if addr, err := netip.ParseAddr(entry); err == nil && addr.Unmap() == ip {
			return true
		}
		if prefix, err := netip.ParsePrefix(entry); err == nil && prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func readPanelAccess(dir string) (PanelAccess, error) {
	p := PanelAccess{Mode: "public", Allowlist: []string{}}
	data, err := os.ReadFile(filepath.Join(dir, "panel-access.json"))
	if os.IsNotExist(err) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if len(data) > 16384 {
		return p, errors.New("Panel access file is too large")
	}
	p = PanelAccess{}
	if err = json.Unmarshal(data, &p); err != nil {
		return p, err
	}
	return p, p.Validate()
}

// ResetPanelAccess is used while the service is stopped and its data lock is held.
func ResetPanelAccess(dir, mode string) error {
	p := PanelAccess{Mode: mode, Allowlist: []string{}}
	if err := p.Validate(); err != nil {
		return err
	}
	return writePanelAccess(dir, p)
}
func writePanelAccess(dir string, p PanelAccess) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return atomicFile(filepath.Join(dir, "panel-access.json"), append(data, '\n'), 0600)
}

type panelPolicy struct {
	sync.RWMutex
	config     PanelAccess
	fallback   *PanelAccess
	generation uint64
}

func (s *HTTPServer) panelAllowed(r *http.Request) bool {
	if s.mode == "demo" {
		return true
	}
	s.access.RLock()
	defer s.access.RUnlock()
	// Only the trusted proxy can name another client; other headers are ignored.
	ip, valid := s.clientIP(r)
	return valid && s.access.config.allowsIP(ip)
}
func (s *HTTPServer) panelAccess(w http.ResponseWriter, r *http.Request) {
	s.access.RLock()
	defer s.access.RUnlock()
	jsonResponse(w, 200, s.access.config)
}
func (s *HTTPServer) updatePanelAccess(w http.ResponseWriter, r *http.Request) {
	var p PanelAccess
	if !decode(w, r, &p) {
		return
	}
	for i := range p.Allowlist {
		p.Allowlist[i] = strings.TrimSpace(p.Allowlist[i])
	}
	if err := p.Validate(); err != nil {
		apiError(w, 400, err.Error())
		return
	}
	s.access.Lock()
	defer s.access.Unlock()
	s.access.generation++
	gen := s.access.generation
	ip, valid := s.clientIP(r)
	if s.mode != "demo" && !(valid && p.allowsIP(ip)) {
		// Never persist a policy which excludes the caller. A second allowed session can commit it.
		if s.access.fallback == nil {
			previous := s.access.config
			s.access.fallback = &previous
		}
		s.access.config = p
		time.AfterFunc(time.Minute, func() {
			s.access.Lock()
			defer s.access.Unlock()
			if gen == s.access.generation && s.access.fallback != nil {
				s.access.config = *s.access.fallback
				s.access.fallback = nil
			}
		})
		jsonResponse(w, 200, map[string]any{"temporary": true})
		return
	}
	if err := writePanelAccess(s.store.dir, p); err != nil {
		if s.access.fallback != nil {
			s.access.config = *s.access.fallback
			s.access.fallback = nil
		}
		apiError(w, 500, "Could not save panel access")
		return
	}
	s.access.config = p
	s.access.fallback = nil
	s.service.EventFrom(s.source(r), "warning", "auth.access", "Panel access policy changed")
	jsonResponse(w, 200, map[string]bool{"ok": true})
}
