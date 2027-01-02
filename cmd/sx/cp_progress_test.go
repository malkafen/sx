package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestCopyProgress(t *testing.T) {
	setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
cat >/dev/null
echo committed
`, `#!/bin/sh
for target do :; done
echo private >&2
printf data > "$target"
`)
	t.Chdir(paths.Home())
	if err := os.WriteFile("src", []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ args, want string }{
		{"--dry-run src web1:f", ""},
		{"src web1:f", "web1: 0 bytes\nweb1: 4 bytes\n"},
		{"web1:f dst", "web1: 0 bytes\nweb1: 4 bytes\n"},
	} {
		var out, diag bytes.Buffer
		code := cpSub(strings.Fields("--json --progress -t lab "+tc.args), &out, &diag)
		if code != 0 || !json.Valid(out.Bytes()) || diag.String() != tc.want {
			t.Fatalf("%s: %d %q %q", tc.args, code, out.String(), diag.String())
		}
	}
}

func TestCopyProgressWriteFailure(t *testing.T) {
	setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
for arg do
    case "$arg" in lab.web*) host=$arg ;; esac
done
if [ -e fail-web2 ] && [ "$host" = lab.web2 ]; then
    cat >/dev/null
    exit 1
fi
dd bs=1 count=4 of="$host" 2>/dev/null
read marker && [ "$marker" = commit ] && echo committed
`, `#!/bin/sh
for target do :; done
printf data > "$target"
`)
	t.Chdir(paths.Home())
	if err := os.WriteFile("src", []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args  string
		files []string
	}{
		{"src web1:f", []string{"lab.web1"}},
		{"web1:f dst", []string{"dst"}},
		{"--hosts web1,web2 src f", []string{"lab.web1", "lab.web2"}},
	} {
		t.Run(tc.args, func(t *testing.T) {
			for _, path := range tc.files {
				if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			report := failedProgressReport(t, tc.args)
			if report.ErrorKind != "progress_failed" || len(report.Hosts) != len(tc.files) {
				t.Fatalf("report: %+v", report)
			}
			for i, path := range tc.files {
				checkProgressReplacement(t, path, report.Hosts[i], report.copyStatus)
			}
		})
	}
	if err := os.WriteFile("fail-web2", nil, 0600); err != nil {
		t.Fatal(err)
	}
	report := failedProgressReport(t, "--hosts web1,web2 src f")
	if report.ErrorKind != "transfer_failed" || len(report.Hosts) != 2 ||
		report.Hosts[0].ErrorKind != "progress_failed" || report.Hosts[1].ErrorKind != "transfer_failed" {
		t.Fatalf("mixed failures: %+v", report)
	}
}

func checkProgressReplacement(t *testing.T, path string, h copyResult, want copyStatus) {
	t.Helper()
	if h.copyStatus != want || h.Stage != "progress" || h.TimedOut {
		t.Errorf("unexpected host: %+v", h)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "data" {
		t.Errorf("%s: %q, %v", path, data, err)
	}
}

func failedProgressReport(t *testing.T, args string) copyReport {
	t.Helper()
	var out bytes.Buffer
	code := cpSub(strings.Fields("--json --progress -t lab "+args), &out, failingOutput{})
	var report copyReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || code != 1 || report.Exit != 1 || report.Status != "failed" {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	return report
}

func TestCopyProgressReaderGone(t *testing.T) {
	setupCopy(t, `#!/bin/sh
until [ -f ready ]; do sleep 0.01; done
[ "$1" = -G ] && exit 0
cat >/dev/null
echo committed
`, "#!/bin/sh\nexit 1\n")
	t.Chdir(paths.Home())
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := r.Read(make([]byte, 128))
		r.Close()
		if err == nil {
			err = os.WriteFile("ready", nil, 0600)
		}
		done <- err
	}()
	var out bytes.Buffer
	args := strings.Fields("--json -t lab --progress -T 3 ssh web1:target")
	code := cpSub(args, &out, w)
	w.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var report copyReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || code != 1 || report.ErrorKind != "progress_failed" {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}
