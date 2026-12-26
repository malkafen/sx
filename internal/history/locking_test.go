package history

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

func TestHistoryWritersShareLock(t *testing.T) {
	for _, op := range []string{"rename", "forget", "append"} {
		t.Run(op, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			if err := Append("lab", Record{Host: "web"}); err != nil {
				t.Fatal(err)
			}
			dir, err := os.Open(paths.TenantState("lab"))
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				switch op {
				case "rename":
					done <- Rename("lab", "web", "server")
				case "forget":
					done <- Forget("lab", "web")
				case "append":
					done <- Append("lab", Record{Host: "db"})
				}
			}()
			select {
			case err := <-done:
				t.Fatalf("writer did not wait: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			if err := fsutil.AppendJSONL(paths.HistoryFile("lab"), Record{Host: "beta", Time: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if err := unix.Flock(int(dir.Fd()), unix.LOCK_UN); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			last := Last(Read("lab"))
			if _, ok := last["beta"]; !ok {
				t.Fatal("lost concurrent entry")
			}
			_, web := last["web"]
			_, server := last["server"]
			_, db := last["db"]
			if web != (op == "append") || server != (op == "rename") || db != (op == "append") {
				t.Fatalf("history: %v", last)
			}
		})
	}
}
