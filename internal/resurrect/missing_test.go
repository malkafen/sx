package resurrect

import (
	"os"
	"testing"
	"time"
)

func TestReplaceMissingSnapshot(t *testing.T) {
	for _, what := range []string{"key", "snapshot", "corrupt"} {
		t.Run(what, func(t *testing.T) {
			s, c := newStore(t)
			checkSave(t, s, sample(), true)
			path := snapshotPath(s, c.t)
			if what == "key" {
				path = s.KeyFile
			}
			if what == "corrupt" {
				writeFile(t, path, []byte("broken"))
			} else if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			c.t = c.t.Add(time.Second)
			checkSave(t, s, sample(), true)
			if _, err := (&Store{Dir: s.Dir, KeyFile: s.KeyFile}).Load(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
