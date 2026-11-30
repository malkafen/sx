package runner

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSplitSSHArgs(t *testing.T) {
	cases := []struct {
		in, opts, cmd []string
	}{
		{nil, nil, []string{}},
		{[]string{"-L", "8080:localhost:80", "-v"}, []string{"-L", "8080:localhost:80", "-v"}, []string{}},
		{[]string{"-p2222", "uptime"}, []string{"-p2222"}, []string{"uptime"}},
		{[]string{"-tt", "--", "-x"}, []string{"-tt"}, []string{"-x"}},
		{[]string{"ls", "-la"}, nil, []string{"ls", "-la"}},
		{[]string{"-vL", "1:h:2", "df"}, []string{"-vL", "1:h:2"}, []string{"df"}},
	}
	for _, c := range cases {
		o, cm := SplitSSHArgs(c.in)
		if !reflect.DeepEqual(o, c.opts) || len(cm) != len(c.cmd) || (len(cm) > 0 && !reflect.DeepEqual(cm, c.cmd)) {
			t.Errorf("%v -> %v %v", c.in, o, cm)
		}
	}
}

func TestCanWatchAuth(t *testing.T) {
	for _, c := range []struct {
		opts []string
		want bool
	}{
		{nil, true},
		{[]string{"-i", "k", "-t"}, true},
		{[]string{"-v"}, false},
		{[]string{"-tv"}, false},
		{[]string{"-E", "f"}, false},
		{[]string{"-o", "LogLevel=DEBUG"}, false},
		{[]string{"-oLogLevel=ERROR"}, false},
		{[]string{"-o", "ServerAliveInterval=5"}, true},
		{[]string{"-i", "vqE"}, true},
	} {
		if got := CanWatchAuth(c.opts); got != c.want {
			t.Errorf("%v: %v", c.opts, got)
		}
	}
}

func TestWatchLog(t *testing.T) {
	p := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	auths := 0
	w := WatchLog(p, &out, func(string) { auths++ })
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("Warning: Permanently added 'h' (ED25519) to the list of known hosts.\n")
	f.WriteString("Authenticated to h ([10.0.0.1]:22) using \"publickey\".\n")
	f.WriteString("Authenticated to h ([10.0.0.1]:22) using \"publickey\".\n")
	f.WriteString("Transferred: sent 1, received 2 bytes, in 0.1 seconds\nBytes per second: sent 1, received 2\n")
	f.WriteString("Connection to h closed by remote host.")
	f.Close()
	w.Stop()
	if auths != 1 {
		t.Fatalf("onAuth called %d times", auths)
	}
	s := out.String()
	if !strings.Contains(s, "Permanently added") || !strings.Contains(s, "closed by remote host") ||
		strings.Contains(s, "Authenticated") || strings.Contains(s, "Transferred") || strings.Contains(s, "Bytes per") {
		t.Fatalf("forwarded:\n%s", s)
	}
}
