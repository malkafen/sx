package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/paths"
)

func TestCopyFullReportPipe(t *testing.T) {
	for _, flags := range []string{"", "--json", "--dry-run"} {
		t.Run("group"+flags, func(t *testing.T) {
			setupCopy(t, "#!/bin/sh\nexit 0\n", `#!/bin/sh
for dst do :; done
echo "$dst" >> transferred
`)
			t.Chdir(paths.Home())
			args := strings.Fields("-t lab -T 200ms -g web -P 1 " + flags + " ssh dst")
			checkBlockedReport(t, args)
			checkReportTransfers(t, flags)
		})
	}
}

func checkReportTransfers(t *testing.T, flags string) {
	t.Helper()
	data, err := os.ReadFile("transferred")
	if flags == "--dry-run" && os.IsNotExist(err) {
		return
	}
	if flags == "--dry-run" || err != nil || !bytes.Equal(data, []byte("lab.web1:dst\nlab.web2:dst\n")) {
		t.Fatalf("transfers: %q %v", data, err)
	}
}

func checkBlockedReport(t *testing.T, args []string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	fillPipe(t, w)
	unblock := time.AfterFunc(6*time.Second, func() { r.Close() })
	code := cpSub(args, w, io.Discard)
	if !unblock.Stop() {
		t.Fatal("copy stalled on a full report pipe")
	}
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
}
