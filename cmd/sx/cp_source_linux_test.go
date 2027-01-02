package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestCopyNonemptyZeroSizeSource(t *testing.T) {
	setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
cat > received
echo committed
`, "#!/bin/sh\nexit 1\n")
	t.Chdir(paths.Home())
	for _, mode := range []string{"--verify", "--atomic"} {
		var out, diag bytes.Buffer
		args := strings.Fields("-t lab --json " + mode + " /proc/version web1:dst")
		code := cpSub(args, &out, &diag)
		data, err := os.ReadFile("received")
		if err != nil || len(data) != 0 || code == 0 || !strings.Contains(out.String(), "transfer_failed") {
			t.Fatalf("exit %d, received %d bytes (%v), report %s", code, len(data), err, out.String())
		}
	}
}
