package sshconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/paths"
)

const includePrefix = `# Added by sx: hosts from all sx tenants. Must stay above Host/Match blocks.
Include ~/.config/sx/ssh_config

`

func TestIncludePathWithSpaces(t *testing.T) {
	testHome(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(paths.Home(), "my config"))
	if _, err := AddInclude(); err != nil {
		t.Fatal(err)
	}
	if got := IncludeLine(); got != `Include "~/my config/sx/ssh_config"` || !HasInclude() {
		t.Errorf("unrecognized Include %q", got)
	}
	if err := RemoveInclude(); err != nil {
		t.Fatal(err)
	}
	checkFile(t, paths.UserSSHConfig(), "")
}

func TestIncludeNewConfig(t *testing.T) {
	for _, name := range []string{"no-directory", "no-file"} {
		t.Run(name, func(t *testing.T) {
			testHome(t)
			path := paths.UserSSHConfig()
			dir := filepath.Dir(path)
			if name == "no-file" {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if HasInclude() {
				t.Error("found Include without config")
			}
			want := "open " + path + ": no such file or directory"
			if err := RemoveInclude(); !os.IsNotExist(err) || err.Error() != want {
				t.Errorf("RemoveInclude = %v, want %q", err, want)
			}
			backup, err := AddInclude()
			if err != nil || backup != "" {
				t.Fatalf("AddInclude = %q, %v, want no backup", backup, err)
			}
			checkMode(t, dir, os.ModeDir|0o700)
			checkFile(t, path, includePrefix)
			if !HasInclude() {
				t.Error("missing Include")
			}
			if err := RemoveInclude(); err != nil {
				t.Fatal(err)
			}
			checkFile(t, path, "")
			if HasInclude() {
				t.Error("Include still present")
			}
		})
	}
}

func TestIncludeBackupCollision(t *testing.T) {
	testHome(t)
	path := paths.UserSSHConfig()
	writeFile(t, path, "# current\n")
	now := time.Now()
	var earlier []string
	for i := 0; i < 5; i++ {
		stamp := now.Add(time.Duration(i) * time.Second).Format("20060102-150405")
		for _, suffix := range []string{"", "-1"} {
			name := path + ".sx-backup-" + stamp + suffix
			earlier = append(earlier, name)
			writeFile(t, name, "# earlier\n")
		}
	}
	backup, err := AddInclude()
	if err != nil {
		t.Fatal(err)
	}
	checkFile(t, backup, "# current\n")
	for _, name := range earlier {
		checkFile(t, name, "# earlier\n")
	}
}

func TestIncludeBackup(t *testing.T) {
	const original = "# local\r\nHost web\r\n  User deploy"
	for _, tc := range []struct {
		name string
		mode os.FileMode
		link bool
	}{
		{"private", 0o600, false},
		{"shared", 0o644, false},
		{"symlink", 0o644, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testHome(t)
			path := paths.UserSSHConfig()
			target := path
			if tc.link {
				target = filepath.Join(paths.Home(), "dotfiles", "config")
				if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, target, original)
			if err := os.Chmod(target, tc.mode); err != nil {
				t.Fatal(err)
			}
			backup, err := AddInclude()
			if err != nil {
				t.Fatal(err)
			}
			stamp, ok := strings.CutPrefix(backup, path+".sx-backup-")
			if _, err := time.Parse("20060102-150405", stamp); !ok || err != nil {
				t.Fatalf("unexpected backup path %q", backup)
			}
			checkFile(t, backup, original)
			checkFile(t, target, includePrefix+original)
			if tc.link {
				checkLink(t, path, target)
			}
			if err := RemoveInclude(); err != nil {
				t.Fatal(err)
			}
			checkFile(t, target, original)
			checkFile(t, backup, original)
			if tc.link {
				checkLink(t, path, target)
			}
		})
	}
}

func TestIncludeRelativePath(t *testing.T) {
	testHome(t)
	if err := os.MkdirAll(paths.ConfigRoot(), 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"../.config/sx/ssh_config", paths.Home() + "/.config/./sx/ssh_config"} {
		line := "Include work " + file
		writeFile(t, paths.UserSSHConfig(), line+"\n")
		if !HasInclude() {
			t.Errorf("missed %q", line)
		}
		if got, ok := replaceInclude(line, "/tmp/aliases"); !ok || got != "Include work /tmp/aliases" {
			t.Errorf("replaced %q with %q", line, got)
		}
		if err := RemoveInclude(); err != nil {
			t.Fatal(err)
		}
		checkFile(t, paths.UserSSHConfig(), "Include work\n")
	}
}

func checkLink(t *testing.T, path, target string) {
	t.Helper()
	if got, err := os.Readlink(path); err != nil || got != target {
		t.Errorf("readlink %s = %q, %v, want %q", path, got, err, target)
	}
}

func TestRemoveIncludeKeepsComments(t *testing.T) {
	testHome(t)
	const original = "# Added by sx: my note\nHost web\n" +
		"# Added by sx: hosts from all sx tenants. Must stay above Host/Match blocks.\n"
	path := paths.UserSSHConfig()
	writeFile(t, path, original)
	if _, err := AddInclude(); err != nil {
		t.Fatal(err)
	}
	if err := RemoveInclude(); err != nil {
		t.Fatal(err)
	}
	checkFile(t, path, original)
}

func TestRemoveInclude(t *testing.T) {
	testHome(t)
	path := paths.UserSSHConfig()
	const ours = "~/.config/sx/ssh_config"
	const other = "# Include " + ours + "\nInclude work # " + ours + "\nHost web\n"
	for _, tc := range []struct {
		before, after string
		found         bool
	}{
		{other, other, false},
		{strings.ReplaceAll(includePrefix, "\n", "\r\n") + "Host web\r\n", "Host web\r\n", true},
		{"Include " + ours + ".old\n", "Include " + ours + ".old\n", false},
		{"  iNcLuDe='" + ours + "' # local\n \t\n" + other, other, true},
		{"Include \"" + paths.GeneratedSSHConfig() + "\"\n" + other, other, true},
		{"Include 'my hosts' " + ours + " work # local\n\n" + other,
			"Include \"my hosts\" work\n\n" + other, true},
		{"Include " + ours + "\nInclude work " + ours + "\n" + other,
			"Include work\n" + other, true},
	} {
		writeFile(t, path, tc.before)
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := HasInclude(); got != tc.found {
			t.Errorf("HasInclude for %q = %t, want %t", tc.before, got, tc.found)
		}
		if err := RemoveInclude(); err != nil {
			t.Fatal(err)
		}
		checkFile(t, path, tc.after)
		if HasInclude() {
			t.Errorf("Include still present after removing from %q", tc.before)
		}
	}
}

func TestAddIncludeDanglingSymlink(t *testing.T) {
	testHome(t)
	path := paths.UserSSHConfig()
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const target = "../dotfiles-config"
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if backup, err := AddInclude(); !os.IsNotExist(err) || backup != "" {
		t.Errorf("AddInclude = %q, %v, want no backup and a missing target error", backup, err)
	}
	checkLink(t, path, target)
}

func TestAddIncludeErrors(t *testing.T) {
	testHome(t)
	path := paths.UserSSHConfig()
	dir := filepath.Dir(path)
	writeFile(t, dir, "occupied")
	want := "mkdir " + dir + ": not a directory"
	if backup, err := AddInclude(); backup != "" || err == nil || err.Error() != want {
		t.Errorf("AddInclude = %q, %v, want no backup and %q", backup, err, want)
	}
	checkFile(t, dir, "occupied")
}

func TestRemoveIncludeEscapedQuote(t *testing.T) {
	testHome(t)
	path := paths.UserSSHConfig()
	writeFile(t, path, "Include a\\\"b ~/.config/sx/ssh_config\n")
	if err := RemoveInclude(); err != nil {
		t.Fatal(err)
	}
	checkFile(t, path, "Include \"a\\\"b\"\n")
}

func TestIncludeDirectory(t *testing.T) {
	testHome(t)
	path := paths.UserSSHConfig()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	want := "read " + path + ": is a directory"
	if backup, err := AddInclude(); backup != "" || err == nil || err.Error() != want {
		t.Errorf("AddInclude = %q, %v, want no backup and %q", backup, err, want)
	}
	if err := RemoveInclude(); err == nil || err.Error() != want {
		t.Errorf("RemoveInclude = %v, want %q", err, want)
	}
}

func TestIncludeParentAfterSymlink(t *testing.T) {
	testHome(t)
	dir := filepath.Dir(paths.GeneratedSSHConfig())
	other := filepath.Join(paths.Home(), "other")
	writeFile(t, paths.GeneratedSSHConfig(), "# ours\n")
	writeFile(t, filepath.Join(other, "ssh_config"), "# other\n")
	if err := os.Mkdir(filepath.Join(other, "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, "dir"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"~", "..", paths.Home()} {
		line := "Include " + prefix + "/.config/sx/link/../ssh_config\n"
		writeFile(t, paths.UserSSHConfig(), line)
		if HasInclude() {
			t.Errorf("matched another file: %q", line)
		}
		if err := RemoveInclude(); err != nil {
			t.Fatal(err)
		}
		checkFile(t, paths.UserSSHConfig(), line)
	}
}

func TestIncludeScope(t *testing.T) {
	testHome(t)
	for _, tc := range []struct {
		block  string
		active bool
	}{
		{"Host web", false}, {"  mATch host web", false}, {"Host=* !skip", false},
		{"Host * # defaults", true}, {"Match host db\nMATCH all", true},
		{"Host web *", true}, {"Host * web !db", false},
		{"Match all\nHost web", false}, {"# Host web", true},
	} {
		path := paths.UserSSHConfig()
		original := tc.block + "\n  " + IncludeLine() + "\n"
		writeFile(t, path, original)
		if got := HasInclude(); got != tc.active {
			t.Errorf("HasInclude after %q = %t", tc.block, got)
		}
		if !tc.active {
			if _, err := AddInclude(); err != nil {
				t.Fatal(err)
			}
			if !HasInclude() {
				t.Fatal("missing global Include")
			}
			if err := RemoveInclude(); err != nil {
				t.Fatal(err)
			}
			checkFile(t, path, original)
		}
	}
}

func TestIncludeForAlias(t *testing.T) {
	testHome(t)
	for _, tc := range []struct {
		block  string
		active bool
	}{
		{"Host=lab.* !lab.gate", true},
		{"Host !lab.web *", false},
		{"Host !lab.gate", false},
		{"Host lab.[w]eb", false},
		{"Match all", true},
		{"Match host lab.web", false},
		{"Match exec \"true\"", false},
	} {
		writeFile(t, paths.UserSSHConfig(), tc.block+"\n  "+IncludeLine()+"\n")
		if got := HasInclude("lab.web"); got != tc.active {
			t.Errorf("HasInclude after %q = %t", tc.block, got)
		}
	}
}

func TestRelativeIncludeFromSymlinkedSSHDir(t *testing.T) {
	testHome(t)
	dir := filepath.Join(paths.Home(), "dotfiles", "ssh")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Dir(paths.UserSSHConfig())); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.GeneratedSSHConfig(), "# aliases\n")
	writeFile(t, paths.UserSSHConfig(), "Include ../../.config/sx/ssh_config\n")
	if !HasInclude() {
		t.Fatal("missing relative include through symlink")
	}
	if err := RemoveInclude(); err != nil {
		t.Fatal(err)
	}
	checkFile(t, paths.UserSSHConfig(), "")
}

func TestIncludeLinkedDirectory(t *testing.T) {
	testHome(t)
	writeFile(t, paths.GeneratedSSHConfig(), "# aliases\n")
	writeFile(t, paths.UserSSHConfig(), "Include sx/ssh_config\n")
	if err := os.Symlink(paths.ConfigRoot(), filepath.Join(filepath.Dir(paths.UserSSHConfig()), "sx")); err != nil {
		t.Fatal(err)
	}
	if !HasInclude() {
		t.Fatal("missing include via linked config directory")
	}
}
