package app

import (
	"errors"
	"time"
)

// Traffic totals change on every poll. Keep them in memory between checkpoints:
// the kernel counters saved with them let a restart continue without counting
// traffic twice, so an unclean stop loses nothing within the current day.
const usageCheckpoint = time.Minute

// loadPeers returns the saved clients with their current totals.
// The caller must hold changeMu.
func (s *Service) loadPeers() ([]Peer, error) {
	peers, err := s.store.Peers()
	if err != nil {
		return nil, err
	}
	for i := range peers {
		if usage, ok := s.pendingUsage[peers[i].ID]; ok {
			peers[i].Usage = usage
		}
	}
	return peers, nil
}

// saveControl writes clients obtained from loadPeers, including their totals.
// The caller must hold changeMu.
func (s *Service) saveControl(server Server, peers []Peer) error {
	if err := s.store.SaveControl(server, peers); err != nil {
		return err
	}
	s.pendingUsage = nil
	s.lastCheckpoint = time.Now()
	return nil
}

// Flush saves pending totals and connection intervals before the panel stops.
func (s *Service) Flush() error {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	return errors.Join(s.flushUsage(), s.flushConnections())
}

func (s *Service) flushUsage() error {
	if len(s.pendingUsage) == 0 {
		return nil
	}
	server, err := s.store.Server()
	if err != nil {
		return err
	}
	peers, err := s.loadPeers()
	if err != nil {
		return err
	}
	return s.saveControl(server, peers)
}

// ClearHistory removes records and totals, but keeps monthly quota accounting.
func (s *Service) ClearHistory() error {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	if err := s.store.ClearTelemetry(); err != nil {
		return err
	}
	s.observed = nil
	server, err := s.store.Server()
	if err != nil {
		return err
	}
	peers, err := s.loadPeers()
	if err != nil {
		return err
	}
	for i := range peers {
		if peers[i].Quota == 0 {
			peers[i].Usage = Usage{}
		} else {
			peers[i].Usage.Daily = 0
			peers[i].Usage.Weekly = 0
		}
	}
	if err = s.saveControl(server, peers); err != nil {
		return err
	}
	s.setHistoryError("")
	return nil
}
