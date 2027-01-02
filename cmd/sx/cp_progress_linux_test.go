package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/runner"
)

func TestCopyProgressTimeoutAfterCommit(t *testing.T) {
	setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
cat > received
echo committed
`, "#!/bin/sh\nexit 1\n")
	t.Chdir(paths.Home())
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	fillPipe(t, w)
	// Leave one writable pipe slot for the initial progress line.
	if _, err := io.ReadFull(r, make([]byte, os.Getpagesize())); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := strings.Fields("--json -t lab --progress -T 1 ssh web1:target")
	code := cpSub(args, &out, w)
	received, err := os.ReadFile("received")
	if err != nil || !bytes.HasSuffix(received, []byte("commit\n")) {
		t.Fatalf("commit missing: %v", err)
	}
	checkProgressTimeout(t, code, &out)
}

func checkProgressTimeout(t *testing.T, code int, out *bytes.Buffer) {
	t.Helper()
	var report copyReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || len(report.Hosts) != 1 {
		t.Fatalf("report %s: %v", out.String(), err)
	}
	want := copyStatus{Status: "failed", Exit: runner.ExitTimeout, ErrorKind: "timeout"}
	host := report.Hosts[0]
	if code != want.Exit || report.copyStatus != want || host.copyStatus != want || !host.TimedOut || host.Stage != "progress" {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}
