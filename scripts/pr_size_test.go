package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPRSize(t *testing.T) {
	script, err := filepath.Abs("check-pr-size.sh")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", "--", path)
	}
	check := func(base, want string, pass bool) {
		t.Helper()
		out, err := exec.Command(script, base).CombinedOutput()
		if (err == nil) != pass || !strings.Contains(string(out), want) {
			t.Fatalf("base %q: %v: %s", base, err, out)
		}
	}

	git("init", "-q", "-b", "topic")
	git("config", "user.name", "user")
	git("config", "user.email", "user@example.com")
	write("code.go", strings.Repeat("old\n", 150))
	write("before", "unchanged\n")
	git("commit", "-qm", "Base")
	git("branch", "base")
	check("base", "0/300 lines (+0 -0), 0/8 files", true)
	check("unknown-base", "", false)

	git("mv", "before", "after")
	write("code.go", strings.Repeat("new\n", 148))
	write("code_test.go", "test\n")
	write("README.md", "docs\n")
	git("commit", "-qm", "Replace code")
	for _, name := range []string{"one", "two", "three", "with\tand\n"} {
		write(name, "\x00binary")
	}
	check("base", "300/300 lines (+150 -150), 8/8 files", true)
	write("README.md", "docs\nmore\n")
	check("base", "301/300 lines (+151 -150), 8/8 files", false)
	write("README.md", "docs\n")
	write("nine", "")
	check("base", "300/300 lines (+150 -150), 9/8 files", false)
}
