package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "state.json")
	s, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	s.SetWatermark("m1", "1", now)
	s.MarkSeen("m1", "42", now)
	s.SetLastPoll("m1", "home", now)
	if got := s.Claim([]string{"plex://movie/a", "plex://movie/a", "plex://movie/b"}, now); !got[0] || got[1] || !got[2] {
		t.Fatalf("claim %v", got)
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("state file %v %v", info, err)
	}

	s2, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if wm, ok := s2.Watermark("m1", "1"); !ok || !wm.Equal(now) {
		t.Errorf("watermark %v %v", wm, ok)
	}
	if _, ok := s2.Watermark("m1", "2"); ok {
		t.Error("unknown section has a watermark")
	}
	if !s2.Seen("m1", "42") || s2.Seen("m2", "42") {
		t.Error("seen set wrong")
	}
	if got := s2.Claim([]string{"plex://movie/a", "plex://movie/c"}, now); got[0] || !got[1] {
		t.Errorf("claim after reload %v", got)
	}
	if lp := s2.LastPolls()["home"]; !lp.Equal(now) {
		t.Errorf("last poll %v", lp)
	}
}

func TestPrune(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "s.json"), false)
	old := time.Unix(1_000_000_000, 0)
	now := old.Add(Retention + time.Hour)
	s.MarkSeen("m", "old", old)
	s.MarkSeen("m", "new", now)
	s.Claim([]string{"k-old"}, old)
	s.Claim([]string{"k-new"}, now)
	s.Prune(now)
	if s.Seen("m", "old") || !s.Seen("m", "new") {
		t.Error("seen not pruned")
	}
	if got := s.Claim([]string{"k-old", "k-new"}, now); !got[0] || got[1] {
		t.Errorf("announced not pruned: %v", got)
	}
}

func TestReadOnlyNeverWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.json")
	s, _ := Open(path, true)
	s.MarkSeen("m", "1", time.Now())
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("read-only store wrote the file: %v", err)
	}
}

func TestCorruptAndFutureFiles(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte("{not json"), 0o600)
	if _, err := Open(bad, false); err == nil {
		t.Error("corrupt state accepted")
	}
	future := filepath.Join(dir, "future.json")
	_ = os.WriteFile(future, []byte(`{"version": 99}`), 0o600)
	if _, err := Open(future, false); err == nil {
		t.Error("state of a newer version accepted")
	}
}
