package resurrect

import (
	"testing"
	"time"
)

func TestSaveAfterClockRollback(t *testing.T) {
	s, c := newStore(t)
	checkSave(t, s, sample(), true)
	c.t = c.t.Add(-24 * time.Hour)
	next := sample()
	next.Active = 1
	checkSave(t, s, next, true)
	got, err := (&Store{Dir: s.Dir, KeyFile: s.KeyFile}).Load()
	if err != nil || got.Active != 1 || !got.Saved.Equal(c.t) {
		t.Fatalf("latest layout: %+v, %v", got, err)
	}
}

func TestClockRollbackAfterFallback(t *testing.T) {
	s, c := newStore(t)
	checkSave(t, s, sample(), true)
	writeFile(t, snapshotPath(s, c.t.Add(time.Minute)), []byte("damaged"))
	c.t = c.t.Add(-24 * time.Hour)
	fresh := &Store{Dir: s.Dir, KeyFile: s.KeyFile, Now: c.now, MaxBytes: 1}
	next, err := fresh.Load()
	if err != nil {
		t.Fatal(err)
	}
	next.Active = 1
	checkSave(t, fresh, next, true)
	got, err := s.Load()
	if err != nil || got.Active != 1 {
		t.Fatalf("latest layout after fallback: %+v, %v", got, err)
	}
}

func TestClockRollbackRetention(t *testing.T) {
	s, c := newStore(t)
	c.t = time.Now().UTC().Add(365 * 24 * time.Hour)
	checkSave(t, s, sample(), true)
	c.t = time.Now().UTC()
	next := sample()
	next.Active = 1
	checkSave(t, s, next, true)
	c.t = c.t.Add(48 * time.Hour)
	s.MaxAge = 24 * time.Hour
	checkSave(t, s, sample(), true)
	if files := snaps(t, s); len(files) != 1 {
		t.Fatalf("old snapshots survived rollback: %v", files)
	}
}
