package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"time"
)

// A row covers one observed active interval on one source IP, within one UTC day.
// No endpoint port, keys, destinations or packet contents are persisted.
type connection struct {
	Peer  string    `json:"peer"`
	Name  string    `json:"name"`
	IP    string    `json:"ip"`
	Start time.Time `json:"start"`
	Last  time.Time `json:"last"`
	Rx    uint64    `json:"rx"`
	Tx    uint64    `json:"tx"`
}

type observation struct {
	connection
	row    int64
	saved  time.Time
	rx, tx uint64
}

func sourceIP(endpoint string) string {
	if ap, err := netip.ParseAddrPort(endpoint); err == nil {
		return ap.Addr().Unmap().WithZone("").String()
	}
	return ""
}

// Called under changeMu. Flush transitions immediately and checkpoint long
// intervals once a minute, irrespective of the browser's refresh rate.
func (s *Service) observe(cfg Settings, now time.Time, views []PeerView) error {
	if !cfg.StandardEnabled {
		s.observed = nil
		return nil
	}
	next := make(map[string]observation)
	pending := []observation{}
	for _, v := range views {
		if v.Status != "active" {
			continue
		}
		ip := sourceIP(v.Endpoint)
		old, ok := s.observed[v.ID]
		same := ok && old.IP == ip && !now.Before(old.Last) &&
			now.Sub(old.Last) <= time.Minute && old.Start.YearDay() == now.YearDay() &&
			old.Start.Year() == now.Year() && old.rx <= v.RxBytes && old.tx <= v.TxBytes
		if same {
			old.Rx += v.RxBytes - old.rx
			old.Tx += v.TxBytes - old.tx
		} else {
			old = observation{connection: connection{Peer: v.ID, Name: v.Name, IP: ip, Start: now}}
		}
		old.Last = now
		old.rx, old.tx = v.RxBytes, v.TxBytes
		next[v.ID] = old
	}
	for id, old := range s.observed {
		if n, ok := next[id]; (!ok || n.row != old.row) && old.Last.After(old.saved) {
			pending = append(pending, old)
		}
	}
	for _, n := range next {
		if n.row == 0 || now.Sub(n.saved) >= time.Minute {
			pending = append(pending, n)
		}
	}
	if len(pending) > 0 {
		if err := s.store.writeConnections(cfg, pending); err != nil {
			s.observed = nil
			return err
		}
		for _, p := range pending {
			if n, ok := next[p.Peer]; ok && n.Last.Equal(p.Last) && n.IP == p.IP {
				p.saved = p.Last
				next[p.Peer] = p
			}
		}
	}
	s.observed = next
	return nil
}

// flushConnections saves intervals observed since their last checkpoint.
func (s *Service) flushConnections() error {
	pending := []observation{}
	for _, o := range s.observed {
		if o.Last.After(o.saved) {
			pending = append(pending, o)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	cfg, err := s.store.Settings()
	if err != nil {
		return err
	}
	if err = s.store.writeConnections(cfg, pending); err != nil {
		return err
	}
	for _, o := range pending {
		o.saved = o.Last
		s.observed[o.Peer] = o
	}
	return nil
}

func (s *Store) writeConnections(cfg Settings, pending []observation) error {
	s.teleMu.Lock()
	defer s.teleMu.Unlock()
	db, err := s.prepareRecording(cfg)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i := range pending {
		p := &pending[i]
		b, err := json.Marshal(p.connection)
		if err != nil {
			return err
		}
		kind := "connection:" + p.Peer
		if p.row != 0 {
			result, err := tx.Exec("UPDATE records SET value=? WHERE id=? AND kind=? AND time=?", string(b), p.row, kind, p.Start.Unix())
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if count != 0 {
				continue
			}
			// A pruned interval must never be resurrected.
			p.Start = p.Last
			p.Rx, p.Tx = 0, 0
			b, err = json.Marshal(p.connection)
			if err != nil {
				return err
			}
		}
		result, err := tx.Exec("INSERT INTO records(time,kind,value) VALUES(?,?,?)", p.Start.Unix(), kind, string(b))
		if err != nil {
			return err
		}
		if p.row, err = result.LastInsertId(); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *HTTPServer) connections(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.Settings()
	if err != nil {
		apiError(w, 500, "Could not read settings")
		return
	}
	if !cfg.StandardEnabled {
		apiError(w, 409, "Persistent traffic history is off")
		return
	}
	q := r.URL.Query()
	since := time.Now().UTC().AddDate(0, 0, -cfg.RetentionDays)
	until := time.Now().UTC().Add(time.Minute)
	if day := q.Get("day"); day != "" {
		d, err := time.Parse("2006-01-02", day)
		if err != nil {
			apiError(w, 400, "Invalid date")
			return
		}
		if d.After(since) {
			since = d
		}
		until = d.AddDate(0, 0, 1)
	}
	rows, err := s.store.connections(r.Context(), cfg, q.Get("peer"), since, until)
	if err != nil {
		apiError(w, 500, "Could not read history")
		return
	}
	jsonResponse(w, 200, rows)
}

func (s *Store) connections(ctx context.Context, cfg Settings, peer string, since, until time.Time) ([]connection, error) {
	s.teleMu.Lock()
	defer s.teleMu.Unlock()
	out := []connection{}
	if _, err := os.Stat(filepath.Join(s.dir, "telemetry.db")); errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	db, err := s.openTelemetry(cfg)
	if err != nil {
		return nil, err
	}
	query := "SELECT value FROM records WHERE time>=? AND time<? AND kind GLOB 'connection:*'"
	args := []any{since.Unix(), until.Unix()}
	if peer != "" {
		query += " AND kind=?"
		args = append(args, "connection:"+peer)
	}
	rows, err := db.QueryContext(ctx, query+" ORDER BY time DESC,id DESC LIMIT 200", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		var c connection
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
