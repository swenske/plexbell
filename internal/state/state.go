// Package state persists what plexbell has already seen and announced, in a small JSON file.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const version = 1

// Retention is how long seen items and announced keys are remembered.
const Retention = 30 * 24 * time.Hour

type data struct {
	Version   int                `json:"version"`
	Servers   map[string]*server `json:"servers"`   // by machine identifier
	Announced map[string]int64   `json:"announced"` // dedupe key -> unix time of the announcement
}

type server struct {
	Name     string           `json:"name"`
	LastPoll int64            `json:"last_poll"`
	Sections map[string]int64 `json:"sections"` // library key -> watermark (addedAt, unix)
	Seen     map[string]int64 `json:"seen"`     // rating key -> addedAt (unix)
}

// Store is the state, safe for concurrent use.
type Store struct {
	mu       sync.Mutex
	path     string
	readOnly bool
	dirty    bool
	d        data
}

// Open loads the state file; a missing file is an empty state. A read-only store never writes
// (dry runs).
func Open(path string, readOnly bool) (*Store, error) {
	s := &Store{path: path, readOnly: readOnly, d: data{Version: version}}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(raw, &s.d); err != nil {
			return nil, fmt.Errorf("state %s: %w", path, err)
		}
		if s.d.Version > version {
			return nil, fmt.Errorf("state %s: written by a newer plexbell (version %d)", path, s.d.Version)
		}
	}
	if s.d.Servers == nil {
		s.d.Servers = map[string]*server{}
	}
	if s.d.Announced == nil {
		s.d.Announced = map[string]int64{}
	}
	return s, nil
}

func (s *Store) srv(machineID string) *server {
	sv := s.d.Servers[machineID]
	if sv == nil {
		sv = &server{Sections: map[string]int64{}, Seen: map[string]int64{}}
		s.d.Servers[machineID] = sv
	}
	if sv.Sections == nil {
		sv.Sections = map[string]int64{}
	}
	if sv.Seen == nil {
		sv.Seen = map[string]int64{}
	}
	return sv
}

// Watermark returns the addedAt from which a library is listed, and whether one is known.
func (s *Store) Watermark(machineID, section string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.srv(machineID).Sections[section]
	return time.Unix(v, 0), ok
}

// SetWatermark records the watermark of a library.
func (s *Store) SetWatermark(machineID, section string, t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sv := s.srv(machineID)
	if old, ok := sv.Sections[section]; !ok || old != t.Unix() {
		sv.Sections[section] = t.Unix()
		s.dirty = true
	}
}

// Seen reports whether an item of a server has already been handled.
func (s *Store) Seen(machineID, ratingKey string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.srv(machineID).Seen[ratingKey]
	return ok
}

// MarkSeen records an item as handled (announced or deliberately skipped).
func (s *Store) MarkSeen(machineID, ratingKey string, addedAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.srv(machineID).Seen[ratingKey] = addedAt.Unix()
	s.dirty = true
}

// Claim atomically reserves dedupe keys: true for each key not announced yet (now recorded),
// false for keys another announcement already used.
func (s *Store) Claim(keys []string, now time.Time) []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]bool, len(keys))
	for i, k := range keys {
		if _, done := s.d.Announced[k]; done {
			continue
		}
		s.d.Announced[k] = now.Unix()
		out[i] = true
		s.dirty = true
	}
	return out
}

// SetLastPoll records a successful poll of a server (read by the health check).
func (s *Store) SetLastPoll(machineID, name string, t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sv := s.srv(machineID)
	sv.Name = name
	sv.LastPoll = t.Unix()
	s.dirty = true
}

// LastPolls returns the last successful poll per server name.
func (s *Store) LastPolls() map[string]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]time.Time{}
	for _, sv := range s.d.Servers {
		if sv.Name != "" {
			out[sv.Name] = time.Unix(sv.LastPoll, 0)
		}
	}
	return out
}

// Prune forgets seen items and announced keys older than the retention.
func (s *Store) Prune(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	limit := now.Add(-Retention).Unix()
	for k, t := range s.d.Announced {
		if t < limit {
			delete(s.d.Announced, k)
			s.dirty = true
		}
	}
	for _, sv := range s.d.Servers {
		for k, t := range sv.Seen {
			if t < limit {
				delete(sv.Seen, k)
				s.dirty = true
			}
		}
	}
}

// Save writes the state atomically when it changed.
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readOnly || !s.dirty {
		return nil
	}
	raw, err := json.MarshalIndent(s.d, "", " ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*.json")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return err
	}
	s.dirty = false
	return nil
}
