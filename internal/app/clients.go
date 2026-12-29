package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// Rolling totals are optional. Keep only counters for the current UTC periods.
// Persist the last kernel counters so restarting just the panel does not count them twice.
type Usage struct {
	Day     string `json:"day"`
	Week    string `json:"week"`
	Month   string `json:"month"`
	Daily   uint64 `json:"daily"`
	Weekly  uint64 `json:"weekly"`
	Monthly uint64 `json:"monthly"`
	Rx      uint64 `json:"rx"`
	Tx      uint64 `json:"tx"`
	Seen    bool   `json:"seen"`
}

func (u *Usage) add(now time.Time, r RuntimePeer, online bool) {
	now = now.UTC()
	y, w := now.ISOWeek()
	if d := now.Format("2006-01-02"); u.Day != d {
		u.Day = d
		u.Daily = 0
	}
	if week := fmt.Sprintf("%04d-%02d", y, w); u.Week != week {
		u.Week = week
		u.Weekly = 0
	}
	if month := now.Format("2006-01"); u.Month != month {
		u.Month = month
		u.Monthly = 0
	}
	if !online {
		u.Rx = 0
		u.Tx = 0
		return
	}
	if u.Seen {
		delta := func(a, b uint64) uint64 {
			if b < a {
				return b
			}
			return b - a
		}
		n := delta(u.Rx, r.Rx) + delta(u.Tx, r.Tx)
		u.Daily += n
		u.Weekly += n
		u.Monthly += n
	}
	u.Seen = true
	u.Rx = r.Rx
	u.Tx = r.Tx
}
func validGroupAndQuota(group string, quota uint64) bool {
	return (group == "" || validName(group)) && quota <= 1<<50
}

func (p Peer) exceeded(now time.Time) bool {
	return p.Quota > 0 && p.Usage.Month == now.UTC().Format("2006-01") && p.Usage.Monthly >= p.Quota
}
func (s *Service) account(ctx context.Context, server Server, peers []Peer, runtime map[string]RuntimePeer, cfg Settings, now time.Time) error {
	next := slices.Clone(peers)
	changed, apply := false, false
	for i := range next {
		p := &next[i]
		if !cfg.HistoryEnabled && p.Quota == 0 && !p.QuotaPaused {
			if p.Usage != (Usage{}) {
				p.Usage = Usage{}
				changed = true
			}
			continue
		}
		r, ok := runtime[p.PublicKey]
		p.Usage.add(now, r, ok)
		if p.Enabled && p.exceeded(now) {
			p.Enabled = false
			p.QuotaPaused = true
			apply = true
		} else if p.QuotaPaused && !p.exceeded(now) {
			p.QuotaPaused = false
			p.Enabled = !p.expiredAt(now)
			apply = true
		}
		changed = changed || *p != peers[i]
	}
	if !changed {
		return nil
	}
	var err error
	if apply {
		err = s.applyControl(ctx, server, peers, server, next)
	} else {
		s.pendingUsage = make(map[string]Usage, len(next))
		for _, p := range next {
			s.pendingUsage[p.ID] = p.Usage
		}
		if time.Since(s.lastCheckpoint) >= usageCheckpoint {
			err = s.saveControl(server, next)
		}
	}
	if err != nil {
		return errors.New("Traffic accounting failed. Check quota enforcement.")
	}
	if apply {
		s.Event("info", "peer.quota", "Monthly traffic limit status changed")
	}
	copy(peers, next)
	return nil
}
func (s *Service) monitorError() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.Warnings = []string{"Monitoring unavailable. Retrying database access."}
}
func (s *Service) expire(ctx context.Context) {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	old, err := s.loadPeers()
	if err != nil {
		s.monitorError()
		return
	}
	next := slices.Clone(old)
	var names []string
	now := time.Now()
	for i, p := range old {
		if p.Enabled && p.expiredAt(now) {
			next[i].Enabled = false
			names = append(names, p.Name)
		}
	}
	if len(names) == 0 {
		return
	}
	server, err := s.store.Server()
	if err != nil || s.applyControl(ctx, server, old, server, next) != nil {
		s.Event("error", "peer.expire", "Could not disable expired client")
		return
	}
	for _, name := range names {
		s.Event("info", "peer.expire", "Client expired: "+name)
	}
}

type ClientChange struct {
	IDs       []string             `json:"ids"`
	Action    string               `json:"action"`
	Name      string               `json:"name"`
	Group     string               `json:"group"`
	ExpiresAt *time.Time           `json:"expiresAt"`
	Quota     uint64               `json:"quota"`
	Options   *ClientConfigOptions `json:"options"`
}

func (s *Service) changeClients(ctx context.Context, c ClientChange) error {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	server, err := s.store.Server()
	if err != nil {
		return err
	}
	old, err := s.loadPeers()
	if err != nil {
		return err
	}
	ids := map[string]bool{}
	for _, id := range c.IDs {
		ids[id] = true
	}
	if len(ids) == 0 || len(ids) != len(c.IDs) || ((c.Action == "edit" || c.Action == "rotate") && len(ids) != 1) {
		return errors.New("Select valid clients")
	}
	now := time.Now()
	next := make([]Peer, 0, len(old))
	for _, p := range old {
		if ids[p.ID] {
			delete(ids, p.ID)
			switch c.Action {
			case "delete":
				continue
			case "pause":
				p.Enabled = false
				p.QuotaPaused = false
			case "resume":
				if p.expiredAt(now) || p.exceeded(now) {
					return errors.New("Renew expired clients or increase their quota first")
				}
				p.Enabled = true
				p.QuotaPaused = false
			case "rotate":
				if !strings.HasSuffix(p.Address, "/32") || strings.Contains(p.Address, ",") {
					return errors.New("Rotate routed clients during maintenance")
				}
				p.PrivateKey, p.PublicKey, err = newKeyPair()
				if err != nil {
					return err
				}
				psk := make([]byte, 32)
				if _, err = rand.Read(psk); err != nil {
					return err
				}
				p.PresharedKey = base64.StdEncoding.EncodeToString(psk)
				p.Usage.Tx = 0
				p.Usage.Rx = 0
			case "edit":
				c.Name = strings.TrimSpace(c.Name)
				c.Group = strings.TrimSpace(c.Group)
				if !validName(c.Name) || !validGroupAndQuota(c.Group, c.Quota) {
					return errors.New("Invalid client name, group or quota")
				}
				for _, q := range old {
					if q.ID != p.ID && q.Name == c.Name {
						return errors.New("A client with this name already exists")
					}
				}
				// Date inputs drop seconds. An untouched date must not block other edits.
				if sameMinute(c.ExpiresAt, p.ExpiresAt) {
					c.ExpiresAt = p.ExpiresAt
				} else if c.ExpiresAt != nil && (!c.ExpiresAt.After(now) || c.ExpiresAt.After(now.AddDate(5, 0, 0))) {
					return errors.New("Expiry must be in the future and within 5 years")
				}
				if c.Options != nil {
					opt := CreatePeerOptions{ClientConfigOptions: *c.Options}
					if _, err = opt.validate(server, nil); err != nil {
						return err
					}
					p.ClientConfig = c.Options
				}
				p.Name = c.Name
				p.Group = c.Group
				p.ExpiresAt = c.ExpiresAt
				p.Quota = c.Quota
				if p.QuotaPaused && !p.exceeded(now) {
					p.Enabled = !p.expiredAt(now)
					p.QuotaPaused = false
				}
				if p.Enabled && p.exceeded(now) {
					p.Enabled = false
					p.QuotaPaused = true
				}
			default:
				return errors.New("Unknown operation")
			}
		}
		next = append(next, p)
	}
	if len(ids) > 0 {
		return errors.New("Client not found")
	}
	if c.Action == "edit" && serverConfig(server, old, true) == serverConfig(server, next, true) {
		return s.saveControl(server, next)
	}
	return s.applyControl(ctx, server, old, server, next)
}
func (s *HTTPServer) clients(w http.ResponseWriter, r *http.Request) {
	var c ClientChange
	if !decode(w, r, &c) {
		return
	}
	names := s.clientNames(c.IDs...)
	if err := s.service.changeClients(r.Context(), c); err != nil {
		apiError(w, 400, err.Error())
		return
	}
	level, detail := "info", "Client updated: "
	switch c.Action {
	case "pause":
		detail = "Client access paused: "
	case "resume":
		detail = "Client enabled: "
	case "delete":
		level, detail = "warning", "Client deleted: "
	case "rotate":
		level, detail = "warning", "Client keys rotated: "
	}
	s.service.Event(level, "peer."+c.Action, detail+names)
	s.service.Refresh(r.Context())
	jsonResponse(w, 200, true)
}

// clientNames describes the clients of an event; long lists are shortened.
func (s *HTTPServer) clientNames(ids ...string) string {
	peers, err := s.store.Peers()
	if err != nil {
		return "—"
	}
	names := []string{}
	for _, p := range peers {
		if slices.Contains(ids, p.ID) {
			names = append(names, p.Name)
		}
	}
	if more := len(names) - 5; more > 0 {
		return fmt.Sprintf("%s +%d", strings.Join(names[:5], ", "), more)
	}
	return strings.Join(names, ", ")
}

func sameMinute(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Truncate(time.Minute).Equal(b.Truncate(time.Minute))
}

func networks(v string) string {
	a := strings.Split(v, ",")
	for i, k := range a {
		prefix, e := netip.ParsePrefix(strings.TrimSpace(k))
		if e != nil {
			return "invalid"
		}
		a[i] = prefix.Masked().String()
	}
	slices.Sort(a)
	return strings.Join(a, ",")
}
func (s *Service) Import(ctx context.Context, raw string) error {
	_, err := s.importPlan(ctx, raw, false)
	return err
}

type importSummary struct{ Added, Matched, Retained int }

func (s *Service) importPlan(ctx context.Context, raw string, preview bool) (out importSummary, err error) {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	old, err := s.store.Server()
	if err != nil {
		return out, err
	}
	existing, err := s.loadPeers()
	if err != nil {
		return out, err
	}
	server, peers, err := parseImport(raw, old.Interface)
	if err != nil {
		return out, err
	}
	server.Name = old.Name
	server.Endpoint = old.Endpoint
	server.AllowedIPs = old.AllowedIPs
	if server.DNS == "" {
		server.DNS = old.DNS
	}
	mismatch := errors.New("Import does not match the running interface or saved access policy. No changes made.")
	if s.mode == "live" {
		rt, up, e := s.engine.Read(ctx, server, peers)
		if e != nil || !up || len(rt) != len(peers) {
			return out, mismatch
		}
		actual := map[string]RuntimePeer{}
		for _, p := range rt {
			actual[p.PublicKey] = p
		}
		for _, p := range peers {
			r, ok := actual[p.PublicKey]
			if !ok || networks(r.Address) != networks(p.Address) || r.Keepalive != p.Keepalive || r.PresharedKey != p.PresharedKey {
				return out, mismatch
			}
		}
		if _, live := s.engine.(*LiveEngine); live {
			b, e := command(ctx, "ip", []string{"-json", "address", "show", "dev", server.Interface}, "")
			if e != nil || !interfaceMatches(b, server) {
				return out, mismatch
			}
			b, e = command(ctx, "wg", []string{"show", server.Interface, "listen-port"}, "")
			if e != nil || strings.TrimSpace(string(b)) != fmt.Sprint(server.Port) {
				return out, mismatch
			}
		}
	}
	saved := map[string]Peer{}
	for _, p := range existing {
		saved[p.PublicKey] = p
	}
	for i, p := range peers {
		if prev, ok := saved[p.PublicKey]; ok {
			if !prev.Enabled || prev.expiredAt(time.Now()) || prev.exceeded(time.Now()) || networks(prev.Address) != networks(p.Address) {
				return out, mismatch
			}
			prev.PresharedKey = p.PresharedKey
			prev.Keepalive = p.Keepalive
			peers[i] = prev
			out.Matched++
			delete(saved, p.PublicKey)
		} else {
			out.Added++
		}
	}
	for _, p := range existing {
		if _, ok := saved[p.PublicKey]; ok {
			if p.Enabled {
				return out, mismatch
			}
			peers = append(peers, p)
			out.Retained++
		}
	}
	names := map[string]bool{}
	for _, p := range existing {
		names[p.Name] = true
	}
	for i, n := 0, 1; i < len(peers); i++ {
		if slices.ContainsFunc(existing, func(p Peer) bool { return p.ID == peers[i].ID }) {
			continue
		}
		for ; names[fmt.Sprintf("Imported %d", n)]; n++ {
		}
		peers[i].Name = fmt.Sprintf("Imported %d", n)
		names[peers[i].Name] = true
	}
	if _, _, e := parseImport(serverConfig(server, peers, true), server.Interface); e != nil {
		return out, e
	}
	if len(peers) > 1024 {
		return out, errors.New("Client limit is 1024")
	}
	if !preview {
		err = s.saveControl(server, peers)
	}
	return out, err
}
