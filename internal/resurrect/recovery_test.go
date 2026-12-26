package resurrect

import (
	"testing"
	"time"
)

func TestPruneAfterFutureCorruption(t *testing.T) {
	s, c := newStore(t)
	checkSave(t, s, sample(), true)
	writeFile(t, snapshotPath(s, c.t.Add(24*time.Hour)), []byte("broken"))
	snap, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(time.Hour)
	s.MaxBytes = 1
	checkSave(t, s, snap, true)
	if _, err := (&Store{Dir: s.Dir, KeyFile: s.KeyFile}).Load(); err != nil {
		t.Fatal(err)
	}
}

func TestAgePruningAfterFutureCorruption(t *testing.T) {
	s, c := newStore(t)
	checkSave(t, s, sample(), true)
	writeFile(t, snapshotPath(s, c.t.Add(24*time.Hour)), []byte("broken"))
	c.t = c.t.Add(time.Hour)
	s.MaxAge = time.Minute
	checkSave(t, s, sample(), false)
	if _, err := (&Store{Dir: s.Dir, KeyFile: s.KeyFile}).Load(); err != nil {
		t.Fatal(err)
	}
}
