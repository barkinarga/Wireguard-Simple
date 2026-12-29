package app

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

const maxPoints, maxEvents = 120, 200

// SnapshotUpdate holds everything, or with Delta only what changed after the
// client's cursor. Order lists all clients when one was added, removed or moved.
type SnapshotUpdate struct {
	Snapshot
	Cursor string   `json:"cursor"`
	Delta  bool     `json:"delta,omitempty"`
	Order  []string `json:"order,omitempty"`
}

// revisions number every collection and every event since the panel started.
type revisions struct {
	poll, order, event uint64
	peers              map[string]uint64
}

// Snapshot returns the complete state for an open panel.
func (s *Service) Snapshot() Snapshot { return s.SnapshotSince("").Snapshot }

func (s *Service) SnapshotSince(cursor string) SnapshotUpdate {
	s.mu.Lock()
	defer s.mu.Unlock()
	// An open panel keeps polling fast; wake the collector for the first one.
	if time.Since(s.lastView) > 15*time.Second {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	s.lastView = time.Now()
	v := SnapshotUpdate{Snapshot: s.snapshot, Cursor: fmt.Sprintf("%d-%d-%d", s.started.UnixNano(), s.revision.poll, s.revision.event)}
	poll, event, ok := s.parseCursor(cursor)
	if !ok {
		v.Points = append([]Point{}, s.points...)
		v.Events = append([]Event{}, s.events...)
		return v
	}
	v.Delta = true
	v.Peers = []PeerView{}
	for _, p := range s.snapshot.Peers {
		if s.revision.peers[p.ID] > poll {
			v.Peers = append(v.Peers, p)
		}
	}
	if s.revision.order > poll {
		v.Order = make([]string, 0, len(s.snapshot.Peers))
		for _, p := range s.snapshot.Peers {
			v.Order = append(v.Order, p.ID)
		}
	}
	// Every collection adds exactly one point.
	fresh := min(s.revision.poll-poll, uint64(len(s.points)))
	v.Points = append([]Point{}, s.points[uint64(len(s.points))-fresh:]...)
	v.Events = []Event{}
	for _, e := range s.events {
		if e.number > event {
			v.Events = append(v.Events, e)
		}
	}
	return v
}

// parseCursor rejects cursors of another run, so a restart sends everything.
func (s *Service) parseCursor(cursor string) (poll, event uint64, ok bool) {
	parts := strings.Split(cursor, "-")
	if len(parts) != 3 || parts[0] != fmt.Sprint(s.started.UnixNano()) {
		return 0, 0, false
	}
	poll, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil || poll > s.revision.poll {
		return 0, 0, false
	}
	event, err = strconv.ParseUint(parts[2], 10, 64)
	return poll, event, err == nil && event <= s.revision.event
}

// setPeers stores a collection and marks changed clients. The caller must hold mu.
func (s *Service) setPeers(views []PeerView) {
	s.revision.poll++
	previous := make(map[string]PeerView, len(s.snapshot.Peers))
	for _, p := range s.snapshot.Peers {
		previous[p.ID] = p
	}
	marks := make(map[string]uint64, len(views))
	for _, p := range views {
		marks[p.ID] = s.revision.poll
		if old, ok := previous[p.ID]; ok && reflect.DeepEqual(old, p) {
			marks[p.ID] = s.revision.peers[p.ID]
		}
	}
	if !slices.EqualFunc(s.snapshot.Peers, views, func(a, b PeerView) bool { return a.ID == b.ID }) {
		s.revision.order = s.revision.poll
	}
	s.revision.peers = marks
	s.snapshot.Peers = views
}
