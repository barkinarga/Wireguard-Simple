package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"net/netip"
	"runtime"
	"slices"
	"sync"
	"time"
)

type Service struct {
	observed                        map[string]observation
	store                           *Store
	engine                          Engine
	mode, version                   string
	started                         time.Time
	changeMu                        sync.Mutex
	mu                              sync.RWMutex
	snapshot                        Snapshot
	previous                        map[string]RuntimePeer
	lastPoll, lastView, lastPersist time.Time
	lastIdle, lastTotal             uint64
	events                          []Event
	points                          []Point
	historyErr                      string
	wake                            chan struct{}
	lastCleanup, lastCheckpoint     time.Time
	pendingUsage                    map[string]Usage
	Log                             io.Writer // receives warnings and sign-ins; nil discards them
}

func NewService(store *Store, engine Engine, mode, version string) (*Service, error) {
	s := &Service{store: store, engine: engine, mode: mode, version: version, started: time.Now().UTC(), previous: map[string]RuntimePeer{}, events: []Event{}, points: []Point{}, wake: make(chan struct{}, 1)}
	var storedMode string
	modeErr := store.readConfig("mode", &storedMode)
	if modeErr != nil && !errors.Is(modeErr, sql.ErrNoRows) {
		return nil, errors.New("Could not read data directory mode")
	}
	if modeErr == nil && storedMode != mode {
		return nil, errors.New("Demo and live modes cannot share a data directory")
	}
	if modeErr != nil {
		if _, err := store.db.Exec(`INSERT OR IGNORE INTO config(key,value) VALUES('mode',?)`, `"`+mode+`"`); err != nil {
			return nil, err
		}
	}
	if mode == "live" {
		if err := store.initializeEndpoint(detectEndpoint); err != nil {
			return nil, err
		}
	}
	if cfg, err := store.Settings(); err == nil && cfg.AuditEnabled {
		s.events, _ = store.Audits(200)
	}
	peers, err := store.Peers()
	if err != nil {
		return nil, err
	}
	if mode == "demo" && len(peers) == 0 {
		server, err := store.Server()
		if err != nil {
			return nil, err
		}
		server.Name = "Istanbul · edge-01"
		server.Endpoint = "vpn.example.com"
		for i, name := range []string{"MacBook Pro", "iPhone 16", "Office PC", "Home server", "Pixel 9", "Guest device"} {
			priv, pub, err := newKeyPair()
			if err != nil {
				return nil, err
			}
			peers = append(peers, Peer{ID: token(12), Name: name, Address: fmt.Sprintf("10.64.0.%d/32", i+2), PublicKey: pub, PrivateKey: priv, Enabled: i != 5, CreatedAt: time.Now().Add(-time.Duration(i+1) * 24 * time.Hour).UTC()})
		}
		if err = store.SaveControl(server, peers); err != nil {
			return nil, err
		}
		for i, detail := range []string{"Demo workspace ready", "Client configurations loaded", "Live monitoring started"} {
			s.events = append(s.events, Event{ID: token(8), Time: time.Now().Add(-time.Duration(3-i) * time.Minute).UTC(), Level: "info", Action: "system", Detail: detail})
		}
	}
	if mode == "demo" {
		for i := 0; i < 70; i++ {
			s.points = append(s.points, Point{Time: time.Now().Add(-time.Duration(70-i) * 3 * time.Second).UTC(), Rx: 165000 + 35000*math.Sin(float64(i)*.32) + 21000*math.Sin(float64(i)*.83), Tx: 54000 + 18000*math.Sin(float64(i)*.22+1), Active: 4})
		}
	}
	s.Event("info", "system.start", "Management panel started")
	s.expire(context.Background())
	s.Collect(context.Background())
	return s, nil
}

func (s *Service) Run(ctx context.Context) {
	for {
		cfg, err := s.store.Settings()
		if err != nil {
			s.monitorError()
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			s.expire(ctx)
			continue
		}
		s.mu.RLock()
		recent := time.Since(s.lastView) < 15*time.Second
		s.mu.RUnlock()
		delay := 30 * time.Second
		if recent {
			delay = 3 * time.Second
		}
		if cfg.HistoryEnabled && time.Duration(cfg.SampleSeconds)*time.Second < delay {
			delay = time.Duration(cfg.SampleSeconds) * time.Second
		}
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-s.wake:
			t.Stop()
			s.expire(ctx)
			s.Collect(ctx)
		case <-t.C:
			s.expire(ctx)
			s.Collect(ctx)
		}
	}
}
func (s *Service) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.lastView) > 15*time.Second {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	s.lastView = time.Now()
	v := s.snapshot
	v.Points = append([]Point{}, s.points...)
	v.Events = append([]Event{}, s.events...)
	return v
}
func (s *Service) Event(level, action, detail string) { s.EventFrom("", level, action, detail) }

// EventFrom also names the client address. Such events and all warnings are
// written to the service log, where tools such as fail2ban can read them.
func (s *Service) EventFrom(source, level, action, detail string) {
	e := Event{ID: token(10), Time: time.Now().UTC(), Level: level, Action: action, Detail: detail, Source: source}
	s.mu.Lock()
	s.events = append(s.events, e)
	s.trimEvents()
	s.mu.Unlock()
	if s.Log != nil && (level != "info" || source != "") {
		if source != "" {
			detail = "source=" + source + " " + detail
		}
		fmt.Fprintln(s.Log, level, action, detail)
	}
	cfg, err := s.store.Settings()
	if err == nil {
		if err = s.store.Record(cfg, "audit", e); err != nil {
			s.setHistoryError(err.Error())
		}
	}
}

// Failed sign-ins come from outside; they may fill only part of the list.
func (s *Service) trimEvents() {
	failure := func(e Event) bool { return e.Action == "auth.failure" }
	failures := 0
	for _, e := range s.events {
		if failure(e) {
			failures++
		}
	}
	if failures > 50 {
		first := slices.IndexFunc(s.events, failure)
		s.events = slices.Delete(s.events, first, first+1)
	}
	if len(s.events) > 200 {
		s.events = s.events[len(s.events)-200:]
	}
}

func (s *Service) setHistoryError(message string) { s.mu.Lock(); s.historyErr = message; s.mu.Unlock() }

// Refresh updates the snapshot after a change, even if the browser has already
// disconnected: a cancelled command must not look like a stopped interface.
func (s *Service) Refresh(ctx context.Context) { s.Collect(context.WithoutCancel(ctx)) }

func (s *Service) Collect(ctx context.Context) {
	// Shared with mutations so snapshots never combine a new database with an
	// old runtime configuration. One collector serves every browser.
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	server, err := s.store.Server()
	if err != nil {
		s.monitorError()
		return
	}
	cfg, err := s.store.Settings()
	if err != nil {
		s.monitorError()
		return
	}
	peers, err := s.loadPeers()
	if err != nil {
		s.monitorError()
		return
	}
	rt, up, readErr := s.engine.Read(ctx, server, peers)
	now := time.Now().UTC()
	byKey := map[string]RuntimePeer{}
	for _, p := range rt {
		byKey[p.PublicKey] = p
	}
	warnings := []string{}
	if readErr == nil && up {
		if e := s.account(ctx, server, peers, byKey, cfg, now); e != nil {
			warnings = append(warnings, e.Error())
		}
	}
	if readErr == nil && up && s.mode == "live" {
		enabled := 0
		mismatch := false
		for _, p := range peers {
			if p.Enabled && !p.expiredAt(now) {
				enabled++
				if _, ok := byKey[p.PublicKey]; !ok {
					mismatch = true
				}
			}
		}
		if enabled != len(rt) || mismatch {
			warnings = append(warnings, "Check running WireGuard clients against the saved client list.")
		}
	}
	if readErr != nil {
		warnings = append(warnings, readErr.Error())
	}
	if s.mode == "live" && server.Endpoint == "" {
		warnings = append(warnings, "Set the server endpoint for client connections.")
	}
	views := []PeerView{}
	point := Point{Time: now}
	dt := now.Sub(s.lastPoll).Seconds()
	for _, p := range peers {
		v := PeerView{Group: p.Group, Quota: p.Quota, QuotaPaused: p.QuotaPaused, Usage: p.Usage, Options: p.ClientConfig, ID: p.ID, Name: p.Name, Address: p.Address, PublicKey: p.PublicKey, Enabled: p.Enabled, CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt, HasConfig: p.PrivateKey != "", Status: "idle"}
		if !p.Enabled {
			v.Status = "disabled"
		}
		if r, ok := byKey[p.PublicKey]; ok {
			v.Endpoint = r.Endpoint
			v.RxBytes = r.Rx
			v.TxBytes = r.Tx
			if !r.Handshake.IsZero() {
				t := r.Handshake
				v.LastHandshake = &t
			}
			if p.Enabled && now.Sub(r.Handshake) < 3*time.Minute && now.Sub(r.Handshake) >= -time.Minute {
				v.Status = "active"
				point.Active++
			}
			if prev, ok := s.previous[p.PublicKey]; ok && dt > 0 && !s.lastPoll.IsZero() {
				v.RxRate = counterRate(prev.Rx, r.Rx, dt)
				v.TxRate = counterRate(prev.Tx, r.Tx, dt)
			}
			point.Rx += v.RxRate
			point.Tx += v.TxRate
		}
		views = append(views, v)
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	total, used := hostMemory()
	free, diskTotal, _ := diskSpace(s.store.dir)
	controlBytes, teleBytes := s.store.StorageBytes()
	idle, ticks := cpuCounters()
	cpu := 0.0
	if ticks > s.lastTotal && s.lastTotal > 0 {
		cpu = 100 * (1 - float64(idle-s.lastIdle)/float64(ticks-s.lastTotal))
		cpu = math.Max(0, math.Min(100, cpu))
	}
	s.lastIdle, s.lastTotal = idle, ticks
	if cfg.HistoryEnabled && (s.lastPersist.IsZero() || now.Sub(s.lastPersist) >= time.Duration(cfg.SampleSeconds)*time.Second) {
		counters := make([]PeerSample, 0, len(views))
		for _, v := range views {
			counters = append(counters, PeerSample{ID: v.ID, Rx: v.RxBytes, Tx: v.TxBytes, Handshake: v.LastHandshake})
		}
		if err = s.store.Record(cfg, "sample", HistorySample{Point: point, Peers: counters}); err != nil {
			s.setHistoryError(err.Error())
		} else {
			s.setHistoryError("")
		}
		s.lastPersist = now
	}
	if err := s.observe(cfg, now, views); err != nil {
		s.setHistoryError("History budget reached or disk write failed")
	}
	if now.Sub(s.lastCleanup) > 10*time.Minute {
		if err = s.store.ReconfigureTelemetry(cfg); err != nil {
			s.setHistoryError("Could not complete history cleanup")
		}
		s.lastCleanup = now
	}
	s.previous = byKey
	s.lastPoll = now
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.historyErr != "" {
		warnings = append(warnings, s.historyErr)
	}
	s.points = append(s.points, point)
	if len(s.points) > 120 {
		s.points = s.points[len(s.points)-120:]
	}
	s.snapshot = Snapshot{Mode: s.mode, Version: s.version, StartedAt: s.started, UpdatedAt: now, Server: publicServer(server), Settings: cfg, Peers: views, InterfaceUp: up, Warnings: warnings, HistoryPaused: s.historyErr != "", Resources: Resources{AppMemory: mem.Sys, Goroutines: runtime.NumGoroutine(), HostMemoryTotal: total, HostMemoryUsed: used, HostCPU: cpu, DiskFree: free, DiskTotal: diskTotal, ControlBytes: controlBytes, TelemetryBytes: teleBytes}}
}
func counterRate(before, after uint64, seconds float64) float64 {
	if after < before || seconds <= 0 {
		return 0
	}
	return float64(after-before) / seconds
}

func (s *Service) applyControl(ctx context.Context, old Server, oldPeers []Peer, next Server, peers []Peer) error {
	if err := s.engine.Apply(ctx, next, peers); err != nil {
		return err
	}
	if err := s.saveControl(next, peers); err != nil {
		if rollbackErr := s.engine.Apply(context.WithoutCancel(ctx), old, oldPeers); rollbackErr != nil {
			return errors.New("Save and rollback failed; check configuration from the Linux console")
		}
		return errors.New("Save failed; previous WireGuard configuration restored")
	}
	return nil
}

func (s *Service) CreatePeer(ctx context.Context, name string, expires *time.Time) (PeerView, error) {
	return s.CreatePeerWithOptions(ctx, name, expires, nil)
}

func (s *Service) CreatePeerWithOptions(ctx context.Context, name string, expires *time.Time, options *CreatePeerOptions) (PeerView, error) {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	if !validName(name) {
		return PeerView{}, errors.New("Client name must contain 1–64 characters")
	}
	if expires != nil && (expires.Before(time.Now()) || expires.After(time.Now().AddDate(5, 0, 0))) {
		return PeerView{}, errors.New("Expiry must be in the future and within 5 years")
	}
	server, err := s.store.Server()
	if err != nil {
		return PeerView{}, err
	}
	peers, err := s.loadPeers()
	if err != nil {
		return PeerView{}, err
	}
	if len(peers) >= 1024 {
		return PeerView{}, errors.New("At most 1024 clients are supported")
	}
	for _, p := range peers {
		if p.Name == name {
			return PeerView{}, errors.New("A client with this name already exists")
		}
	}
	if options == nil {
		options = &CreatePeerOptions{}
	}
	address, err := options.validate(server, peers)
	if err != nil {
		return PeerView{}, err
	}
	priv, pub, err := newKeyPair()
	if err != nil {
		return PeerView{}, err
	}
	if options.PrivateKey != "" {
		priv = options.PrivateKey
		pub, err = publicFromPrivate(priv)
		if err != nil {
			return PeerView{}, err
		}
		if pub == server.PublicKey {
			return PeerView{}, errors.New("Client key must differ from the server and other clients")
		}
		for _, other := range peers {
			if other.PublicKey == pub {
				return PeerView{}, errors.New("Client key must differ from the server and other clients")
			}
		}
	}
	psk := make([]byte, 32)
	if _, err = rand.Read(psk); err != nil {
		return PeerView{}, err
	}
	pskText := base64.StdEncoding.EncodeToString(psk)
	if options.PresharedKey != "" {
		pskText = options.PresharedKey
	}
	p := Peer{ID: token(12), Name: name, Address: address, PrivateKey: priv, PublicKey: pub, PresharedKey: pskText, Enabled: true, CreatedAt: time.Now().UTC(), ExpiresAt: expires}
	config := options.ClientConfigOptions
	p.ClientConfig = &config
	next := append(append([]Peer{}, peers...), p)
	if err = s.applyControl(ctx, server, peers, server, next); err != nil {
		return PeerView{}, err
	}
	return PeerView{ID: p.ID, Name: p.Name, Address: p.Address, PublicKey: p.PublicKey, Enabled: true, HasConfig: true, CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt, Status: "idle"}, nil
}
func allocateIP(server Server, peers []Peer) (string, error) {
	prefix, err := netip.ParsePrefix(server.Address)
	if err != nil {
		return "", err
	}
	used := map[netip.Addr]bool{prefix.Addr(): true}
	routed := []netip.Prefix{}
	for _, p := range peers {
		for _, v := range splitCIDRs(p.Address) {
			if pr, e := netip.ParsePrefix(v); e == nil {
				if pr.IsSingleIP() {
					used[pr.Addr()] = true
				} else if pr.Overlaps(prefix) {
					routed = append(routed, pr)
				}
			}
		}
	}
	for ip := prefix.Masked().Addr().Next(); prefix.Contains(ip) && prefix.Contains(ip.Next()); ip = ip.Next() {
		if !used[ip] && !slices.ContainsFunc(routed, func(pr netip.Prefix) bool { return pr.Contains(ip) }) {
			return ip.String() + "/32", nil
		}
	}
	return "", errors.New("No available client address in the server subnet")
}
func (s *Service) ChangePeer(ctx context.Context, id string, enabled *bool, remove bool) error {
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
	next := []Peer{}
	found := false
	for _, p := range old {
		if p.ID == id {
			found = true
			if remove {
				continue
			}
			if enabled != nil {
				if *enabled && p.expiredAt(time.Now()) {
					return errors.New("An expired client cannot be enabled")
				}
				if *enabled && p.exceeded(time.Now()) {
					return errors.New("Monthly quota reached")
				}
				p.QuotaPaused = false
				p.Enabled = *enabled
			}
		}
		next = append(next, p)
	}
	if !found {
		return errors.New("Client not found")
	}
	return s.applyControl(ctx, server, old, server, next)
}
func (s *Service) UpdateServer(ctx context.Context, input Server) error {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	old, err := s.store.Server()
	if err != nil {
		return err
	}
	input.Interface = old.Interface
	input.PrivateKey = old.PrivateKey
	input.PublicKey = old.PublicKey
	if err = input.Validate(); err != nil {
		return err
	}
	peers, err := s.loadPeers()
	if err != nil {
		return err
	}
	if input.Address != old.Address {
		for _, p := range peers {
			for _, v := range splitCIDRs(p.Address) {
				pr, e := netip.ParsePrefix(v)
				network, _ := netip.ParsePrefix(input.Address)
				if e != nil || !network.Contains(pr.Addr()) {
					return errors.New("Existing client addresses do not fit the new server network")
				}
			}
		}
	}
	// Name, DNS, endpoint and client routes only shape client profiles.
	if serverConfig(old, peers, true) == serverConfig(input, peers, true) {
		return s.saveControl(input, peers)
	}
	if input.Port != old.Port && s.mode == "live" {
		return s.changePort(ctx, old, input, peers)
	}
	return s.applyControl(ctx, old, peers, input, peers)
}
