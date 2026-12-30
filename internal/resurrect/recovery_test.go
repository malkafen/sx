package resurrect

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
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

func TestSaveAfterMarshalFailure(t *testing.T) {
	s, c := newStore(t)
	checkSave(t, s, sample(), true)
	path := snapshotPath(s, c.t)
	before := readFile(t, path)

	c.t = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	changed := sample()
	changed.Active = 1
	var marshalErr *json.MarshalerError
	if wrote, err := s.Save(changed); wrote || !errors.As(err, &marshalErr) {
		t.Fatalf("Save: %v, %v, want false and a JSON marshal error", wrote, err)
	}

	unchanged := sample()
	checkSave(t, s, unchanged, false)
	if unchanged.Version != Version || unchanged.Saved != c.t {
		t.Fatalf("version %d, saved %v", unchanged.Version, unchanged.Saved)
	}
	checkDir(t, s.Dir, filepath.Base(path))
	if !bytes.Equal(readFile(t, path), before) {
		t.Fatal("previous snapshot was rewritten")
	}
}

func TestPruneImmediatelyAfterFallback(t *testing.T) {
	s, c := newStore(t)
	checkSave(t, s, sample(), true)
	c.t = c.t.Add(time.Minute)
	latest := sample()
	latest.Active = 1
	checkSave(t, s, latest, true)
	for _, delay := range []time.Duration{time.Minute, 2 * time.Minute} {
		writeFile(t, snapshotPath(s, c.t.Add(delay)), []byte("broken"))
	}

	fresh := &Store{Dir: s.Dir, KeyFile: s.KeyFile, MaxBytes: 1}
	got, err := fresh.Load()
	if err != nil || !reflect.DeepEqual(got, latest) {
		t.Fatalf("fallback: %+v, %v", got, err)
	}
	if len(snaps(t, fresh)) != 4 {
		t.Fatal("Load removed snapshots")
	}
	if err := fresh.Prune(); err != nil {
		t.Fatal(err)
	}
	checkDir(t, s.Dir, filepath.Base(snapshotPath(s, latest.Saved)))
	got, err = s.Load()
	if err != nil || !reflect.DeepEqual(got, latest) {
		t.Fatalf("after pruning: %+v, %v", got, err)
	}
}
