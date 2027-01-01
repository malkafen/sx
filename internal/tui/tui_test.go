package tui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/askpass"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/vault"
)

const fakeSSH = `#!/bin/sh
for a in "$@"; do [ "$a" = "-G" ] && { echo "controlpath none"; exit 0; }; done
log=
prev=
for a in "$@"; do
  [ "$prev" = "-E" ] && log=$a
  prev=$a
done
auth() { echo 'Authenticated to h ([10.0.0.1]:22) using "publickey".' >> "$log"; }
case "$*" in
  *lost.example*) # the connection drops after a line of input
    auth
    printf 'PROMPT$ '
    read -r l
    echo "got:$l"
    printf 'PROMPT$ Connection to lost.example closed by remote host.\r\n' >&2
    printf 'Connection to lost.example closed.\r\n' >&2
    exit 255 ;;
  *.shell*) # an interactive shell
    auth
    printf 'PROMPT$ '
    while IFS= read -r l; do
      [ "$l" = exit ] && exit 0
      echo "got:$l"
      printf 'PROMPT$ '
    done
    exit 0 ;;
  *cmd.example*) auth; echo CMD-OUT; exit 3 ;;
  *bad.example*) echo 'ssh: Could not resolve hostname bad.example' >> "$log"; exit 255 ;;
  *slow.example*) sleep 30 ;;
  *retry.example*)
    "$SSH_ASKPASS" "u@retry.example's password: " >/dev/null
    echo 'Permission denied, please try again.' >> "$log"
    ans=$("$SSH_ASKPASS" "u@retry.example's password: ")
    [ "$ans" = typed-pw ] || { echo 'u@retry.example: Permission denied (password).' >> "$log"; exit 255; }
    echo 'Authenticated to retry.example ([10.0.0.1]:22) using "password".' >> "$log"
    exit 0 ;;
  *ask.example*)
    ans=$("$SSH_ASKPASS" "The authenticity of host 'ask.example' can't be established.
Are you sure you want to continue connecting (yes/no/[fingerprint])? ")
    [ "$ans" = yes ] || { echo 'Host key verification failed.' >> "$log"; exit 255; }
    ans=$("$SSH_ASKPASS" "u@ask.example's password: ")
    [ "$ans" = typed-pw ] || { echo 'u@ask.example: Permission denied (password).' >> "$log"; exit 255; }
    echo 'Authenticated to ask.example ([10.0.0.1]:22) using "password".' >> "$log"
    exit 0 ;;
esac
echo 'Authenticated to h ([10.0.0.1]:22) using "publickey".' >> "$log"
exit 0
`

func TestMain(m *testing.M) {
	if askpass.IsClient() { // ssh runs the test binary as askpass
		os.Exit(askpass.ClientMain(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func setup(t *testing.T, tenants ...string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	vault.WorkFactor = 10
	prog := filepath.Join(dir, "ssh")
	if err := os.WriteFile(prog, []byte(fakeSSH), 0o755); err != nil {
		t.Fatal(err)
	}
	old := app.SSHProg
	app.SSHProg = prog
	t.Cleanup(func() { app.SSHProg = old })
	for _, tn := range tenants {
		if err := config.CreateTenant(tn); err != nil {
			t.Fatal(err)
		}
	}
}

// waitLimit bounds every wait of these tests. It is generous on purpose: a
// passing test does not wait for it, and on a loaded machine (or a VM whose
// vCPUs are descheduled) one stop-the-world GC pause can take seconds.
const waitLimit = 30 * time.Second

func finalOpt() teatest.FinalOpt { return teatest.WithFinalTimeout(waitLimit) }

func hostsOf(t *testing.T, tn string) *config.HostsFile {
	t.Helper()
	f, err := config.LoadHosts(tn)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(waitLimit); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal("timeout: " + what)
}

func TestBrokenTenantShowsError(t *testing.T) {
	setup(t, "lab")
	file := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "sx", "tenants", "lab", "hosts.yaml")
	if err := os.WriteFile(file, []byte("hosts: [\n"), 0600); err != nil {
		t.Fatal(err)
	}
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "hosts.yaml: yaml: line 1:")
}

func TestSwitchToBrokenTenantDropsAliases(t *testing.T) {
	setup(t, "lab", "other")
	if err := app.AddHost("lab", config.Host{Name: "web", Host: "192.0.2.10"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "other"}).(*model)
	if err := os.WriteFile(paths.HostsFile("lab"), []byte("hosts: [\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	data, err := os.ReadFile(paths.GeneratedSSHConfig())
	if err != nil || m.tenant != "lab" || bytes.Contains(data, []byte("lab.web")) {
		t.Fatalf("tenant %q, aliases %s, %v", m.tenant, data, err)
	}
}

func TestEditLongGroups(t *testing.T) {
	setup(t, "lab")
	var groups []string
	for i := range 50 {
		groups = append(groups, fmt.Sprintf("group%04d", i))
	}
	m := New(Options{Tenant: "lab"}).(*model)
	m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	f := m.ov.(*hostForm)
	f.in[fName].SetValue("web1")
	f.in[fAddress].SetValue("192.0.2.1")
	f.in[fGroups].SetValue(strings.Join(groups, ","))
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if m.ov.(*hostForm).dirty() {
		t.Fatal("unchanged form is dirty")
	}
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := m.selected().Stored.Groups; !slices.Equal(got, groups) {
		t.Fatalf("groups after edit: %v", got)
	}
}

func TestAddWithoutConnecting(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Send(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	waitFor(t, tm, "new host")
	tm.Type("web1")                            // name field has focus
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab}) // address
	tm.Type("deploy@10.0.1.15:2222")
	for i := 0; i < 5; i++ { // address -> groups
		tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	tm.Type("prod, web")
	tm.Send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	waitFor(t, tm, "saved web1")
	h := hostsOf(t, "lab").Find("web1")
	if h == nil || h.Host != "10.0.1.15" || h.User != "deploy" || h.Port != 2222 || len(h.Groups) != 2 {
		t.Fatalf("%+v", hostsOf(t, "lab").Hosts)
	}

	// edit: rename
	tm.Send(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	waitFor(t, tm, "edit web1")
	for i := 0; i < 10; i++ {
		tm.Send(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	tm.Type("front")
	tm.Send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	waitFor(t, tm, "saved front")
	if f := hostsOf(t, "lab"); f.Find("front") == nil || f.Find("web1") != nil {
		t.Fatalf("rename: %+v", f.Hosts)
	}

	// delete needs y
	tm.Send(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	waitFor(t, tm, "Delete host front")
	tm.Type("n")
	waitFor(t, tm, "cancelled")
	tm.Send(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	waitFor(t, tm, "Delete host front")
	tm.Type("y")
	waitFor(t, tm, "deleted front")
	if len(hostsOf(t, "lab").Hosts) != 0 {
		t.Fatal("not deleted")
	}
}

// TestFormInitialFocus covers issue 1: add, edit and copy all start on the
// first field (name), not address.
func TestFormInitialFocus(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")

	tm.Send(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	waitFor(t, tm, "new host")
	tm.Type("newname") // name field has focus, not address
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	tm.Type("10.0.2.1")
	tm.Send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	waitFor(t, tm, "saved newname")
	if h := hostsOf(t, "lab").Find("newname"); h == nil || h.Host != "10.0.2.1" {
		t.Fatalf("%+v", hostsOf(t, "lab").Hosts)
	}

	tm.Send(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	waitFor(t, tm, "copy of newname")
	for i := 0; i < 10; i++ { // clear the pre-filled copy name, also on the name field
		tm.Send(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	tm.Type("copyname")
	tm.Send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	waitFor(t, tm, "saved copyname")
	if h := hostsOf(t, "lab").Find("copyname"); h == nil || h.Host != "10.0.2.1" {
		t.Fatalf("%+v", hostsOf(t, "lab").Hosts)
	}
}

// TestFormAuthChoice covers issue 2: auth is a key/password choice, not free
// text, and an untouched auth round-trips unchanged.
func TestFormAuthChoice(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "plain", Host: "10.0.4.1"}); err != nil {
		t.Fatal(err)
	}
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "plain")

	tm.Send(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	waitFor(t, tm, "new host")
	tm.Type("authhost")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	tm.Type("10.0.3.1")
	for i := 0; i < 7; i++ { // address -> auth
		tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	tm.Type("xyz")                               // free text must be ignored
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight}) // toggles key -> password
	tm.Send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	waitFor(t, tm, "saved authhost")
	if h := hostsOf(t, "lab").Find("authhost"); h == nil || h.Auth != "password" {
		t.Fatalf("%+v", hostsOf(t, "lab").Hosts)
	}

	tm.Send(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	waitFor(t, tm, "edit authhost")
	for i := 0; i < 8; i++ { // name -> auth
		tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	tm.Type("k") // the k shortcut selects "key" directly
	tm.Send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	// the status text repeats ("saved authhost" again), so poll the saved
	// file instead of waiting for new output.
	eventually(t, "auth changed to key", func() bool {
		h := hostsOf(t, "lab").Find("authhost")
		return h != nil && h.Auth == "key"
	})

	// an unset auth is not changed by an unrelated edit.
	tm.Type("/plain")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	tm.Send(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	waitFor(t, tm, "edit plain")
	for i := 0; i < 7; i++ { // name -> note
		tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	tm.Type("hello")
	tm.Send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	waitFor(t, tm, "saved plain")
	if h := hostsOf(t, "lab").Find("plain"); h == nil || h.Auth != "" || h.Note != "hello" {
		t.Fatalf("%+v", hostsOf(t, "lab").Hosts)
	}
}

// TestFormEscDiscardsConfirms covers issue 3: Esc on a changed form asks for
// confirmation; "n" returns to the form with values and focus intact, "y"
// discards. An untouched form closes right away.
func TestFormEscDiscardsConfirms(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")

	tm.Send(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	waitFor(t, tm, "new host")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc}) // untouched: closes right away
	waitFor(t, tm, "not saved")

	tm.Send(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	waitFor(t, tm, "new host")
	tm.Type("unsaved")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc})
	waitFor(t, tm, "Discard changes?")
	tm.Type("n")
	waitFor(t, tm, "new host")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	tm.Type("10.0.5.1")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc})
	waitFor(t, tm, "Discard changes?")
	tm.Type("y")
	// the status text repeats ("not saved" again); give the async discard a
	// moment instead of waiting for new output that may be deduped away.
	time.Sleep(100 * time.Millisecond)
	if hostsOf(t, "lab").Find("unsaved") != nil {
		t.Fatal("discarded host saved")
	}
}

// TestFormSaveErrorFocusesField covers issue 4: a failed save moves focus to
// the offending field, even if the user had since moved away from it.
func TestFormSaveErrorFocusesField(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")

	tm.Send(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	waitFor(t, tm, "new host")
	tm.Type("badport")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab}) // address
	tm.Type("10.0.6.1")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab}) // port
	tm.Type("abc")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab}) // user: moved away from port before saving
	tm.Send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	waitFor(t, tm, "port must be 1-65535")
	for i := 0; i < 10; i++ { // replaces "abc" only if focus jumped back to port
		tm.Send(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	tm.Type("2200")
	tm.Send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	waitFor(t, tm, "saved badport")
	if h := hostsOf(t, "lab").Find("badport"); h == nil || h.Port != 2200 || h.User != "" {
		t.Fatalf("%+v", hostsOf(t, "lab").Hosts)
	}

	// a config-level validation error (bad ssh option syntax) also refocuses.
	tm.Send(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	waitFor(t, tm, "edit badport")
	for i := 0; i < 10; i++ { // name -> options
		tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	tm.Type("nope")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab}) // wraps to name: moved away before saving
	tm.Send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	waitFor(t, tm, `option "nope": use Key=Value`)
	for i := 0; i < 10; i++ { // replaces "nope" only if focus jumped back to options
		tm.Send(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	tm.Type("ForwardAgent=no")
	tm.Send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	// "saved badport" repeats, so poll the saved file instead of waiting for
	// new output.
	eventually(t, "option saved", func() bool {
		h := hostsOf(t, "lab").Find("badport")
		return h != nil && h.Options["ForwardAgent"] == "no"
	})
}

// TestConnectGroups covers +group words in the search line and -g groups
// for a saved host.
func TestConnectGroups(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Type("/root@10.0.0.8 +bad!")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, `invalid group "bad!"`)
	for range len(" +bad!") {
		tm.Send(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	tm.Type(" -p 2200 -n lab8 +prod,web +db")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "as lab8")
	h := hostsOf(t, "lab").Find("lab8")
	if h == nil || h.Port != 2200 || !slices.Equal(h.Groups, []string{"prod", "web", "db"}) {
		t.Fatalf("%+v", hostsOf(t, "lab").Hosts)
	}

	if err := app.AddHost("lab", config.Host{Name: "web1", Host: "10.0.1.15", Groups: []string{"web"}}); err != nil {
		t.Fatal(err)
	}
	tm2 := start(t, Options{Tenant: "lab", Target: "web1", Groups: []string{"web", "prod"}})
	waitFor(t, tm2, "to groups prod")
	if h := hostsOf(t, "lab").Find("web1"); !slices.Equal(h.Groups, []string{"web", "prod"}) {
		t.Fatalf("%+v", h)
	}
}

func TestSaveFromSearchClearsStaleFilter(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	m.search(true)
	m.filter.SetValue("user@192.0.2.10 -p 2222 -n newhost")
	m.apply()
	m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	f, ok := m.ov.(*hostForm)
	if !ok {
		t.Fatalf("overlay %T, want hostForm", m.ov)
	}
	f.in[fPort].SetValue("2200")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	h := hostsOf(t, "lab").Find("newhost")
	if h == nil || h.Port != 2200 {
		t.Fatalf("saved host %+v", h)
	}
	if m.typing || m.filter.Value() != "" {
		t.Fatalf("stale search after save: typing %v, filter %q", m.typing, m.filter.Value())
	}
}

func TestCopyFromSearchClearsStaleFilter(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "web1", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	m.search(true)
	m.filter.SetValue("web1")
	m.apply()
	m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	f, ok := m.ov.(*hostForm)
	if !ok {
		t.Fatalf("overlay %T, want hostForm", m.ov)
	}
	f.in[fName].SetValue("api")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if hostsOf(t, "lab").Find("api") == nil {
		t.Fatal("copied host not saved")
	}
	if m.typing || m.filter.Value() != "" {
		t.Fatalf("stale search after copy: typing %v, filter %q", m.typing, m.filter.Value())
	}
}

func TestGroupCompletion(t *testing.T) {
	setup(t, "lab", "other")
	for _, h := range []config.Host{
		{Name: "web1", Host: "192.0.2.1", Groups: []string{"web", "prod"}},
		{Name: "db1", Host: "192.0.2.2", Groups: []string{"prod", "db"}},
	} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab"}).(*model)
	m.Update(tea.KeyPressMsg{Text: "/user@192.0.2.3 +"})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "+db  +prod  +web  · tab complete") {
		t.Fatal(view)
	}
	tab := tea.KeyPressMsg{Code: tea.KeyTab}
	m.Update(tab)
	if got := m.filter.Value(); got != "user@192.0.2.3 +db " {
		t.Fatal(got)
	}
	for _, tc := range []struct{ line, want string }{
		{"web2 +pr", "web2 +prod "},
		{"web2 @vpn +prod,w", "web2 @vpn +prod,web "},
		{"web2 +db +prod,", "web2 +db +prod,web "},
	} {
		m.filter.SetValue(tc.line)
		m.Update(tab)
		if got := m.filter.Value(); got != tc.want {
			t.Errorf("%q completed to %q, want %q", tc.line, got, tc.want)
		}
	}
	m.filter.SetValue("web1 +new")
	m.Update(tab)
	if m.tenant != "lab" || m.filter.Value() != "web1 +new" || m.status != "no matching group" {
		t.Fatalf("%s %q %q", m.tenant, m.filter.Value(), m.status)
	}
	for _, line := range []string{"+", "user+db", "'web +", "web1 -- echo +"} {
		m.filter.SetValue(line)
		if _, done := m.searchKey(tab); done {
			t.Errorf("unexpected completion for %q", line)
		}
	}
	m.enterTenant("other")
	m.filter.SetValue("web1 +")
	m.Update(tab)
	if got := m.filter.Value(); got != "web1 +" {
		t.Fatal(got)
	}
}

func TestConnectAddressSaves(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Type("/bad.example")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "bad.example (not saved): ")
	if len(hostsOf(t, "lab").Hosts) != 0 {
		t.Fatal("failed login saved")
	}
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc}) // clear the restored address
	tm.Type("/root@10.0.0.7 -p 2200")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "as 10.0.0.7-2200")
	h := hostsOf(t, "lab").Find("10.0.0.7-2200")
	if h == nil || h.User != "root" || h.Port != 2200 {
		t.Fatalf("%+v", hostsOf(t, "lab").Hosts)
	}
}

func TestConnectingAsksInTUI(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Type("/u@ask.example")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "yes / no / fingerprint")
	tm.Type("maybe") // visible, rejected, the question stays
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "type yes, no or the fingerprint")
	tm.Type("y")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "u@ask.example's password")
	tm.Type("typed-pw")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	// the typed password is offered for the vault without typing it again
	waitFor(t, tm, "Store it in the vault?")
	if hostsOf(t, "lab").Find("ask.example") == nil {
		t.Fatal("not saved")
	}
	tm.Type("y")
	waitFor(t, tm, "new master password for all tenants")
	tm.Type("lab master pass")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "repeat master password")
	tm.Type("lab master pass")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "stored in the vault")
	if pw, _ := app.Passwords("lab", "lab master pass", []string{"ask.example"}); pw["ask.example"] != "typed-pw" {
		t.Fatalf("%v", pw)
	}

	// esc cancels a login in progress
	tm.Type("/slow.example")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "connecting to slow.example")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc})
	waitFor(t, tm, "slow.example: cancelled")
	if hostsOf(t, "lab").Find("slow.example") != nil {
		t.Fatal("cancelled login saved")
	}
}

func TestPasswordRetryShowsRefusal(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Type("/u@retry.example")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "u@retry.example's password")
	tm.Type("wrong")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "the previous answer was refused, try again")
	_ = tm.Quit()
}

// TestNewTenantInOpenRequest: an sx command line with -t NEWNAME that
// reaches a running sx offers to create the tenant, as a fresh start does,
// instead of refusing it; declining leaves the running sx and its tenant.
func TestNewTenantInOpenRequest(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Send(openMsg{Options{Tenant: "ops2"}})
	waitFor(t, tm, `Tenant "ops2" does not exist`)
	tm.Type("n")
	waitFor(t, tm, "cancelled")
	if config.CurrentTenant("") != "lab" {
		t.Fatalf("tenant %q after declining", config.CurrentTenant(""))
	}
	tm.Send(openMsg{Options{Tenant: "ops2"}})
	waitFor(t, tm, `Tenant "ops2" does not exist`)
	tm.Type("y")
	waitFor(t, tm, "created tenant ops2")
	if config.CurrentTenant("") != "ops2" {
		t.Fatalf("tenant %q after creating ops2", config.CurrentTenant(""))
	}
}

func TestStartTargetAndNewTenant(t *testing.T) {
	setup(t)
	tm := start(t, Options{Tenant: "ops", Target: "admin@10.9.0.1", Name: "gw"})
	waitFor(t, tm, `Tenant "ops" does not exist`)
	tm.Type("y")
	waitFor(t, tm, "saved as gw")
	if h := hostsOf(t, "ops").Find("gw"); h == nil || h.User != "admin" {
		t.Fatalf("%+v", hostsOf(t, "ops").Hosts)
	}
	if config.CurrentTenant("") != "ops" {
		t.Fatal("last used tenant not remembered")
	}
}

func TestStartTargetSingleSuggestion(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "web10", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab", Target: "web1"}).(*model)
	if cmd := m.startTarget(); cmd != nil || m.conn != nil || !strings.Contains(m.status, "not found") || m.filter.Value() != "web1" {
		t.Fatalf("unexpected connection or status: %s", m.status)
	}
}

func TestStartTargetSeveralMatches(t *testing.T) {
	setup(t, "lab")
	for _, n := range []string{"web-frontend", "web-backend"} {
		if err := app.AddHost("lab", config.Host{Name: n, Host: "10.0.1.15"}); err != nil {
			t.Fatal(err)
		}
	}
	tm := start(t, Options{Tenant: "lab", Target: "web", Args: []string{"-p", "2222"}})
	waitFor(t, tm, "web-backend")
	tm.Quit()
	tm.WaitFinished(t, finalOpt())
	out := tm.FinalModel(t).(*model)
	if out.status != `host "web" not found; use user@web for a new address` || !out.isErr {
		t.Fatalf("status %q", out.status)
	}
	if out.filter.Value() != "web" || len(out.shown) != 2 || out.conn != nil {
		t.Fatal("connected or list not filtered")
	}
}

func TestNewTenantDeclinedQuits(t *testing.T) {
	setup(t)
	tm := start(t, Options{Tenant: "nope"})
	waitFor(t, tm, "does not exist")
	tm.Type("n")
	tm.WaitFinished(t, finalOpt())
	if app.TenantExists("nope") {
		t.Fatal("tenant created")
	}
}

func TestTenantsAndPassword(t *testing.T) {
	setup(t, "global", "lab")
	if err := app.AddHost("lab", config.Host{Name: "db", Host: "db.lan"}); err != nil {
		t.Fatal(err)
	}
	tm := start(t, Options{Tenant: "global"})
	waitFor(t, tm, "tenant: global")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	waitFor(t, tm, "tenant: lab")
	eventually(t, "current tenant", func() bool { return config.CurrentTenant("") == "lab" })

	// ctrl+p without a vault: password, then a new master twice
	tm.Send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	waitFor(t, tm, "password for db")
	tm.Type("db-secret")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "new master password")
	tm.Type("short")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "too short")
	tm.Type("lab master pass")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "repeat master password")
	tm.Type("lab master pass")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "stored in the vault")
	pw, err := app.Passwords("lab", "lab master pass", []string{"db"})
	if err != nil || pw["db"] != "db-secret" || !hostsOf(t, "lab").Find("db").IsPassword() {
		t.Fatalf("%v %v", pw, err)
	}

	// the master password is remembered: ctrl+p opens the menu at once
	tm.Send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	waitFor(t, tm, "delete stored password")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc})

	// ctrl+t: lock the vault (global, lab, new tenant, change master, lock)
	tm.Send(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	waitFor(t, tm, "lock vault")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "vault locked")

	// ctrl+p again: wrong master three times
	for i := 0; i < 2; i++ {
		tm.Send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
		waitFor(t, tm, "master password: ")
		tm.Type("wrong master pw")
		tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
		waitFor(t, tm, "attempts left: 2")
		tm.Type("wrong master pw")
		tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
		waitFor(t, tm, "attempts left: 1")
		if i == 0 {
			tm.Type("wrong master pw")
			tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
			waitFor(t, tm, "db: wrong master password")
			continue
		}
		tm.Type("lab master pass")
		tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	waitFor(t, tm, "delete stored password")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "password of db deleted")
	if ok, _ := app.HasPassword("lab", "lab master pass", "db"); ok {
		t.Fatal("not deleted")
	}

	// ctrl+t: new tenant
	tm.Send(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	waitFor(t, tm, "+ new tenant")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown}) // global, lab (current) -> new tenant
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "name [a-z0-9-]")
	tm.Type("dev")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "created tenant dev")
	if !app.TenantExists("dev") {
		t.Fatal("tenant not created")
	}
}

func TestHelpAndFilter(t *testing.T) {
	setup(t, "lab")
	for _, h := range []config.Host{{Name: "web1", Host: "10.0.1.15"}, {Name: "db1", Host: "10.0.2.1", Note: "postgres"}} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	tm := start(t, Options{Tenant: "lab", Filter: "postg"})
	waitFor(t, tm, "1/2 hosts")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc})
	waitFor(t, tm, " 2 hosts ")
	tm.Type("?")
	waitFor(t, tm, "this help")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc})
	tm.Type("/")
	waitFor(t, tm, "enter back to the list")
	tm.Send(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	tm.WaitFinished(t, finalOpt())
	out, _ := tm.FinalModel(t).(*model)
	if out == nil || !strings.Contains(ansi.Strip(out.View().Content), "tenant: lab") {
		t.Fatal("final view")
	}
}

func TestHelpKeys(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "db1", Host: "10.0.2.1", Note: "postgres"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab", Filter: "postg"}).(*model)
	m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	if _, ok := m.ov.(*text); !ok {
		t.Fatal("f1 with a filter does not open the help")
	}
	if m.filter.Value() != "postg" {
		t.Fatalf("f1 changed the filter to %q", m.filter.Value())
	}
	m.ov = nil
	m.Update(digitKey("?"))
	if _, ok := m.ov.(*text); !ok {
		t.Fatal("? in the list does not open the help")
	}
	m.ov = nil
	m.Update(digitKey("/"))
	m.Update(digitKey("?"))
	if m.ov != nil || m.filter.Value() != "postg?" {
		t.Fatalf("? in the search line: overlay %v, filter %q", m.ov, m.filter.Value())
	}
}

// TestListKeys covers moving in the list with arrows and hjkl, and the
// search line opened with /: enter goes back to the list with the filter,
// esc clears it, and letters in the list never filter.
func TestListKeys(t *testing.T) {
	setup(t, "lab")
	for i := range 30 {
		if err := app.AddHost("lab", config.Host{Name: fmt.Sprintf("web%02d", i), Host: "10.0.1.15"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.AddHost("lab", config.Host{Name: "db1", Host: "10.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	press := func(keys ...string) {
		for _, k := range keys {
			switch k {
			case "down":
				m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
			case "up":
				m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
			case "right":
				m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
			case "left":
				m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
			case "enter":
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			case "esc":
				m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
			default:
				m.Update(digitKey(k))
			}
		}
	}
	page := m.listHeight()
	for _, c := range []struct {
		keys []string
		cur  int
	}{
		{[]string{"j", "j", "down"}, 3},
		{[]string{"k", "up"}, 1},
		{[]string{"l"}, 1 + page},
		{[]string{"h", "right", "left"}, 1},
		{[]string{"k", "k"}, 0},
		{[]string{"G"}, 30},
		{[]string{"k", "g"}, 0},
	} {
		press(c.keys...)
		if m.cur != c.cur {
			t.Fatalf("%v: cur %d, want %d", c.keys, m.cur, c.cur)
		}
	}
	press("d", "b")
	if m.filter.Value() != "" || len(m.shown) != 31 || m.typing {
		t.Fatalf("letters in the list: filter %q, %d shown", m.filter.Value(), len(m.shown))
	}

	press("/", "w", "e", "b", "2")
	if !m.typing || m.filter.Value() != "web2" || len(m.shown) == 31 {
		t.Fatalf("search: typing %v, filter %q, %d shown", m.typing, m.filter.Value(), len(m.shown))
	}
	n := len(m.shown)
	press("enter")
	if m.typing || m.filter.Value() != "web2" || len(m.shown) != n || m.conn != nil {
		t.Fatalf("enter: typing %v, filter %q, %d shown, conn %v", m.typing, m.filter.Value(), len(m.shown), m.conn)
	}
	press("j", "k", "j")
	if m.cur != 1 || m.filter.Value() != "web2" {
		t.Fatalf("j k after the search: cur %d, filter %q", m.cur, m.filter.Value())
	}
	press("/", "x", "esc")
	if m.typing || m.filter.Value() != "" || len(m.shown) != 31 {
		t.Fatalf("esc: typing %v, filter %q, %d shown", m.typing, m.filter.Value(), len(m.shown))
	}
	press("jj") // typed fast: one key with several runes
	if m.cur != 2 {
		t.Fatalf("fast jj: cur %d", m.cur)
	}
	press("/db")
	if !m.typing || m.filter.Value() != "db" || len(m.shown) != 1 {
		t.Fatalf("fast /db: typing %v, filter %q, %d shown", m.typing, m.filter.Value(), len(m.shown))
	}
}

func TestMarkedHostsFollowEdits(t *testing.T) {
	setup(t, "lab")
	for _, name := range []string{"web1", "web2"} {
		if err := app.AddHost("lab", config.Host{Name: name, Host: name + ".example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(digitKey(" "))
	m.Update(digitKey(" "))
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	m.ov.(*hostForm).in[fName].SetValue("front")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if !slices.Equal(m.marked, []string{"front", "web2"}) {
		t.Fatalf("marks after rename: %v", m.marked)
	}
	m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	m.Update(digitKey("y"))
	if !slices.Equal(m.marked, []string{"web2"}) {
		t.Fatalf("marks after deletion: %v", m.marked)
	}

	if err := app.RemoveHost("lab", "web2"); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn != nil || !m.isErr || !strings.Contains(m.status, "not a saved host") {
		t.Fatalf("stale mark started a connection or gave no error: %q", m.status)
	}
}

// TestYankDeletePaste covers yy, dd (with its confirmation) and p in the
// list, also into another tenant and with a jump host missing there.
func TestYankDeletePaste(t *testing.T) {
	setup(t, "lab", "prod")
	for _, h := range []config.Host{
		{Name: "bastion", Host: "10.0.0.1"},
		{Name: "web1", Host: "10.0.1.15", User: "deploy", Groups: []string{"web"}, Jump: "bastion"},
	} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab"}).(*model)
	press := func(keys ...string) {
		for _, k := range keys {
			m.Update(digitKey(k))
		}
	}
	names := func(tn string) []string {
		var out []string
		for _, h := range hostsOf(t, tn).Hosts {
			out = append(out, h.Name)
		}
		return out
	}
	m.reload("web1")

	press("p")
	if !m.isErr || len(names("lab")) != 2 {
		t.Fatalf("p with an empty register: %q %v", m.status, names("lab"))
	}
	press("y", "j", "y", "p")
	if m.yanked != nil {
		t.Fatal("y j y yanked")
	}
	press("yy", "p")
	if got := names("lab"); !slices.Equal(got, []string{"bastion", "web1", "web1-2"}) || m.selected().Name != "web1-2" {
		t.Fatalf("yy p: %v, selected %s", got, m.selected().Name)
	}
	if h := hostsOf(t, "lab").Find("web1-2"); h.User != "deploy" || h.Jump != "bastion" || len(h.Groups) != 1 {
		t.Fatalf("pasted %+v", h)
	}

	press("d", "d")
	if m.ov == nil || len(names("lab")) != 3 {
		t.Fatal("dd without a confirmation")
	}
	press("y")
	if got := names("lab"); !slices.Equal(got, []string{"bastion", "web1"}) || m.yanked.Name != "web1-2" {
		t.Fatalf("dd y: %v, yanked %+v", got, m.yanked)
	}
	press("p")
	if got := names("lab"); !slices.Equal(got, []string{"bastion", "web1", "web1-2"}) {
		t.Fatalf("dd p: %v", got)
	}

	m.enterTenant("prod")
	press("p")
	if !m.isErr || len(names("prod")) != 0 {
		t.Fatalf("paste without the jump host: %q %v", m.status, names("prod"))
	}
	m.enterTenant("lab")
	m.reload("bastion")
	press("yy")
	m.enterTenant("prod")
	press("p")
	if got := names("prod"); !slices.Equal(got, []string{"bastion"}) {
		t.Fatalf("paste into prod: %v", got)
	}
}

// TestFilterFromDeepInList: typing a filter with the cursor far down a long
// list selects the best match and shows a full page of matches.
func TestFilterFromDeepInList(t *testing.T) {
	setup(t, "lab")
	f := &config.HostsFile{Version: 1}
	for i := range 200 {
		f.Hosts = append(f.Hosts, config.Host{Name: fmt.Sprintf("host%03d", i), Host: "app.example.com"})
	}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	m.Update(digitKey("G"))
	_ = m.View().Content
	for _, k := range []string{"/", "1", "5"} {
		m.Update(digitKey(k))
	}
	v := m.View().Content
	if m.cur != 0 || m.top != 0 || !strings.Contains(v, "host015") || !strings.Contains(v, "host150") {
		t.Fatalf("cur %d top %d, %d shown:\n%s", m.cur, m.top, len(m.shown), v)
	}
}

func TestHelpOrder(t *testing.T) {
	if l := helpLines(false, config.Prefix{Key: "ctrl+b"}, ""); !strings.HasPrefix(l[0], "↑↓ j k ") {
		t.Fatalf("host list help starts with %q", l[0])
	}
	l := helpLines(true, config.Prefix{Key: "ctrl+b"}, "")
	if !strings.HasPrefix(l[0], "Tabs: ") {
		t.Fatalf("session help starts with %q", l[0])
	}
	if last := l[len(l)-1]; !strings.HasSuffix(last, "(ctrl+t: lock vault).") {
		t.Fatalf("session help ends with %q", last)
	}
}

func TestTextScroll(t *testing.T) {
	var lines []string
	for i := range 25 {
		lines = append(lines, fmt.Sprint("line ", i))
	}
	tx := &text{ttl: "keys", lines: lines}
	first := func() string { return tx.view(80, 10)[0] }
	last := func() string { v := tx.view(80, 10); return v[len(v)-1] }
	press := func(k tea.KeyPressMsg) { tx.update(nil, k) }
	if first() != "line 0" {
		t.Fatalf("start at %q", first())
	}
	press(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if first() != "line 10" {
		t.Fatalf("page down at %q", first())
	}
	press(tea.KeyPressMsg{Code: tea.KeyPgDown})
	press(tea.KeyPressMsg{Code: tea.KeyDown})
	if first() != "line 15" || last() != "line 24" {
		t.Fatalf("past the end: %q .. %q", first(), last())
	}
	press(tea.KeyPressMsg{Code: tea.KeyPgUp})
	press(tea.KeyPressMsg{Code: tea.KeyHome})
	press(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if first() != "line 10" {
		t.Fatalf("space at %q", first())
	}
	press(tea.KeyPressMsg{Code: tea.KeyEnd})
	if first() != "line 15" {
		t.Fatalf("end at %q", first())
	}
	short := &text{lines: lines[:5]}
	short.update(nil, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if v := short.view(80, 10); len(v) != 5 || short.top != 0 {
		t.Fatalf("short text scrolled to %d", short.top)
	}
}

// TestMenuScroll: a menu longer than its window keeps the chosen item in
// sight, and a click picks the item shown on that row.
func TestMenuScroll(t *testing.T) {
	ran := -1
	u := &menu{}
	for i := range 30 {
		u.items = append(u.items, menuItem{fmt.Sprint("item ", i), func(m *model) tea.Cmd { ran = i; return nil }})
	}
	shown := func() []string { return u.view(80, 10)[1:] }
	if v := shown(); len(v) != 9 || !strings.Contains(v[0], "item 0") {
		t.Fatalf("start %q", v)
	}
	u.cur = 20
	if v := shown(); u.top != 12 || !strings.Contains(v[8], "▸ item 20") {
		t.Fatalf("down to 20: top %d %q", u.top, v)
	}
	u.cur = 15
	if shown(); u.top != 12 {
		t.Fatalf("up to 15: top %d", u.top)
	}
	u.cur = 3
	if v := shown(); u.top != 3 || !strings.Contains(v[0], "▸ item 3") {
		t.Fatalf("up to 3: top %d %q", u.top, v)
	}
	u.cur = 29
	shown()
	m := &model{w: 80, h: 14, ov: u} // listHeight 5: the menu shows 9 items
	if n := m.overlayHeight() - 1; n != 9 {
		t.Fatalf("menu rows %d", n)
	}
	m.release(10, 3) // the second item row
	if ran != u.top+1 || ran != 22 {
		t.Fatalf("click ran item %d, top %d", ran, u.top)
	}
}

// TestTextVimKeys covers j k, ctrl+d ctrl+u, b f, g G, fast "jj" and q in a
// text window.
func TestTextVimKeys(t *testing.T) {
	var lines []string
	for i := range 25 {
		lines = append(lines, fmt.Sprint("line ", i))
	}
	m := &model{}
	tx := &text{ttl: "keys", lines: lines}
	m.ov = tx
	tx.view(80, 10)
	for _, c := range []struct {
		key tea.KeyPressMsg
		top int
	}{
		{digitKey("j"), 1},
		{digitKey("jj"), 3},
		{digitKey("k"), 2},
		{tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}, 7},
		{tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, 2},
		{digitKey("f"), 12},
		{digitKey("b"), 2},
		{digitKey("G"), 15},
		{digitKey("g"), 0},
	} {
		tx.update(m, c.key)
		if tx.top != c.top {
			t.Fatalf("%v: top %d, want %d", c.key, tx.top, c.top)
		}
	}
	tx.update(m, digitKey("q"))
	if m.ov != nil {
		t.Fatal("q did not close the text")
	}
}

// TestMenuVimKeys covers j k (wrapping), g G, fast "jj", q, and choosing a
// tenant in the ctrl+t menu with them.
func TestMenuVimKeys(t *testing.T) {
	setup(t, "lab", "dev")
	m := New(Options{Tenant: "lab"}).(*model)
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	u, ok := m.ov.(*menu)
	if !ok {
		t.Fatalf("ctrl+t opened %T", m.ov)
	}
	n := len(u.items)
	for _, c := range []struct {
		keys string
		cur  int
	}{
		{"g", 0},
		{"k", n - 1},
		{"j", 0},
		{"jj", 2},
		{"G", n - 1},
		{"j", 0},
	} {
		m.Update(digitKey(c.keys))
		if u.cur != c.cur {
			t.Fatalf("%q: cur %d, want %d", c.keys, u.cur, c.cur)
		}
	}
	for i, tn := range m.tenants {
		if tn == "dev" {
			for range i {
				m.Update(digitKey("j"))
			}
			break
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.ov != nil || m.tenant != "dev" {
		t.Fatalf("enter: overlay %T, tenant %q", m.ov, m.tenant)
	}
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	m.Update(digitKey("q"))
	if m.ov != nil || m.tenant != "dev" {
		t.Fatalf("q: overlay %T, tenant %q", m.ov, m.tenant)
	}
}

func prefix(tm *testModel, k string) {
	tm.Send(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	tm.Type(k)
}

// TestConnectionLost: a dropped connection keeps the pane with its screen
// and says shortly why until enter; r connects again in the same pane.
func TestConnectionLost(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Type("/u@lost.example")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "PROMPT$")
	tm.Type("before")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitAll(t, tm, "got:before",
		" lost.example: server closed the connection · r reconnect · enter close ")
	tm.Type("r")
	waitFor(t, tm, "lost.example reconnected")
	tm.Type("again")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitAll(t, tm, "got:again", "server closed the connection · r reconnect")
	checkLost := func(count int) {
		t.Helper()
		done := make(chan struct{})
		var view string
		tm.Send(applyMsg(func(m *model) tea.Cmd {
			defer close(done)
			view = ansi.Strip(m.View().Content)
			return nil
		}))
		<-done
		if strings.Count(view, "server closed the connection") != count {
			t.Fatalf("expected %d disconnect messages:\n%s", count, view)
		}
	}
	checkLost(1)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "search:")
	checkLost(0)
	if hostsOf(t, "lab").Find("lost.example") == nil {
		t.Fatal("a lost session that logged in is not saved")
	}
}

// TestShutdownCancelsLogin: quitting (e.g. on SIGHUP) while a login is in
// progress stops its ssh and removes its askpass socket and log.
func TestShutdownCancelsLogin(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Type("/u@slow.example")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "connecting to u@slow.example")
	if ents, _ := os.ReadDir(paths.RuntimeDir()); len(ents) == 0 {
		t.Fatal("no askpass socket or log while connecting")
	}
	_ = tm.Quit()
	m := tm.FinalModel(t, finalOpt()).(*model)
	m.shutdown()
	if ents, _ := os.ReadDir(paths.RuntimeDir()); len(ents) != 0 {
		t.Fatalf("left in the runtime directory: %v", ents)
	}
}

func TestTabs(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Type("/u@one.shell")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitAll(t, tm, "⌨ saved as one.shell", "PROMPT$") // saved at login, shown in the tab bar
	if hostsOf(t, "lab").Find("one.shell") == nil {
		t.Fatal("not saved at login")
	}
	tm.Type("hello")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "got:hello")

	prefix(tm, ",")
	waitFor(t, tm, "rename tab")
	tm.Send(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	tm.Type("api")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "tab renamed to api")

	// a second tab from the host list
	prefix(tm, "m")
	waitFor(t, tm, "search:")
	tm.Type("/u@two.shell") // the search line starts empty
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitAll(t, tm, "PROMPT$", " 2 two.shell ")
	prefix(tm, "1")
	waitFor(t, tm, "got:hello")

	// close tab 1: confirm, ssh ends, the list is shown
	prefix(tm, "x")
	waitFor(t, tm, "Close tab api")
	tm.Type("y")
	waitFor(t, tm, "api closed")

	// tab numbers are stable: two.shell keeps 2, not renumbered to 1
	prefix(tm, "1")
	waitFor(t, tm, "no tab 1")

	// exit in the shell closes the tab
	prefix(tm, "2")
	tm.Type("exit")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "saved as two.shell")

	// a remote command keeps its output until enter
	tm.Type("/u@cmd.example -- true")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitAll(t, tm, "CMD-OUT", "exit 3 · r reconnect · enter close")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "saved as cmd.example; exit 3")

	// quitting with an open session asks first
	tm.Type("/one.shell")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter}) // a saved host: back to the list
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitAll(t, tm, "PROMPT$", " 1 one.shell ")
	prefix(tm, "0")
	tm.Send(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	waitFor(t, tm, "1 ssh session is open")
	tm.Type("y")
	tm.WaitFinished(t, finalOpt())
}

// TestBatchFailsKept: every host of a batch that did not connect is
// reported at its end, not only the last one.
func TestBatchFailsKept(t *testing.T) {
	setup(t, "lab")
	for _, n := range []string{"x.bad.example", "a.shell", "y.bad.example"} {
		if err := app.AddHost("lab", config.Host{Name: n, Host: n}); err != nil {
			t.Fatal(err)
		}
	}
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "3 hosts")
	for _, n := range []string{"x.bad.example", "a.shell", "y.bad.example"} {
		tm.Type("/" + n)
		tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
		tm.Type(" ")
		tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc})
	}
	waitFor(t, tm, "3 marked")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitAll(t, tm, "not connected", "x.bad.example: ssh: Could not resolve hostname",
		"y.bad.example: ssh: Could not resolve hostname", "2 of 3 hosts not connected")
}

func TestPanes(t *testing.T) {
	setup(t, "lab")
	for _, n := range []string{"a.shell", "b.shell", "c.shell"} {
		if err := app.AddHost("lab", config.Host{Name: n, Host: n}); err != nil {
			t.Fatal(err)
		}
	}
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "3 hosts")
	for _, n := range []string{"a.shell", "b.shell"} {
		tm.Type("/" + n)
		tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
		tm.Type(" ") // marks the found host
		tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc})
	}
	waitFor(t, tm, "2 marked")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	// "connecting to b.shell" may never be drawn: the renderer skips the
	// states between its frames
	two := regexp.MustCompile(`PROMPT\$[^│\n]*│PROMPT\$`)
	waitScreen(t, tm, two.String(), func(s string) bool {
		return two.MatchString(s) && strings.Contains(s, " 1 a.shell ")
	})

	tm.Type("one") // the last opened pane has the focus
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "got:one")
	tm.Send(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyLeft})
	tm.Type("two")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "got:two")

	prefix(tm, "%")
	waitFor(t, tm, "new pane in a.shell")
	tm.Type("/c.shell")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	re := regexp.MustCompile(`PROMPT\$[^│\n]*│PROMPT\$[^│\n]*│[^│\n]*PROMPT\$`) // 3 panes in a row
	waitScreen(t, tm, re.String(), re.MatchString)
	prefix(tm, "x")
	waitFor(t, tm, "Close pane c.shell")
	tm.Type("y")
	waitFor(t, tm, "c.shell closed")

	prefix(tm, "a")
	waitFor(t, tm, "multi-input: 2 panes")
	tm.Type("both")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "got:both")
	prefix(tm, "s")
	waitFor(t, tm, "multi-input: 1 pane, not this one")
	tm.Type("solo")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "got:solo")

	prefix(tm, "0")
	tm.Send(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	waitFor(t, tm, "2 ssh sessions are open")
	tm.Type("y")
	m, _ := tm.FinalModel(t, finalOpt()).(*model)
	if len(m.tabs) != 1 {
		t.Fatalf("%d tabs", len(m.tabs))
	}
	ps := m.tabs[0].root.panes()
	if len(ps) != 2 || ps[0].label() != "a.shell" || ps[1].label() != "b.shell" {
		t.Fatalf("panes %v", ps)
	}
	a, b := strings.Join(ps[0].scr.lines(false), "\n"), strings.Join(ps[1].scr.lines(false), "\n")
	if !strings.Contains(a, "got:two") || strings.Contains(a, "got:one") || !strings.Contains(b, "got:one") || strings.Contains(b, "got:two") {
		t.Fatalf("input went to the wrong pane:\n%s\n---\n%s", a, b)
	}
	if !strings.Contains(a, "got:both") || !strings.Contains(b, "got:both") {
		t.Fatalf("multi-input missed a pane:\n%s\n---\n%s", a, b)
	}
	solo := m.tabs[0].focus
	for _, p := range ps {
		got := strings.Contains(strings.Join(p.scr.lines(false), "\n"), "got:solo")
		if got != (p == solo) || p.sync == (p == solo) {
			t.Fatalf("%s: solo input %v, sync %v", p.label(), got, p.sync)
		}
	}
}

func TestUsedCell(t *testing.T) {
	if got := usedCell(true, time.Time{}); ansi.Strip(got) != "    open" {
		t.Fatalf("open cell: %q", got)
	}
	last := time.Now().Add(-2 * time.Minute)
	if got := usedCell(false, last); got != "  2m ago" || ansi.Strip(got) != got {
		t.Fatalf("plain cell: %q", got)
	}
}

// TestOpenHostNames checks that a host with a live pane is reported as
// open only for the current tenant, and not once its pane has exited.
func TestOpenHostNames(t *testing.T) {
	setup(t, "lab", "other")
	if err := app.AddHost("lab", config.Host{Name: "db1", Host: "10.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := app.AddHost("other", config.Host{Name: "db1", Host: "10.0.3.1"}); err != nil {
		t.Fatal(err)
	}
	live, err := app.Prepare(app.Request{Tenant: "lab", Target: "db1"})
	if err != nil {
		t.Fatal(err)
	}
	otherTenant, err := app.Prepare(app.Request{Tenant: "other", Target: "db1"})
	if err != nil {
		t.Fatal(err)
	}
	exited, err := app.Prepare(app.Request{Tenant: "lab", Target: "db1"})
	if err != nil {
		t.Fatal(err)
	}
	m := &model{tenant: "lab", tabs: []*tab{{root: &node{p: &pane{s: live}}}, {root: &node{p: &pane{s: otherTenant}}}, {root: &node{p: &pane{s: exited, done: true}}}}}
	open := m.openHostNames()
	if !open["db1"] || len(open) != 1 {
		t.Fatalf("open hosts: %v", open)
	}
}

func TestFilterClearedWhenConnecting(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Type("/u@one.shell")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitAll(t, tm, "PROMPT$", " 1 one.shell ")

	// back in the list the search line is empty: a new address is not appended
	prefix(tm, "m")
	waitFor(t, tm, "search:")
	tm.Type("/u@two.shell")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitAll(t, tm, "PROMPT$", " 2 two.shell ")

	prefix(tm, "0")
	tm.Send(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	waitFor(t, tm, "2 ssh sessions are open")
	tm.Type("y")
	m, _ := tm.FinalModel(t, finalOpt()).(*model)
	if m.filter.Value() != "" || len(m.tabs) != 2 {
		t.Fatalf("filter %q, %d tabs", m.filter.Value(), len(m.tabs))
	}
}

func TestFilterClearedWhenPickingAgain(t *testing.T) {
	setup(t, "lab")
	for _, n := range []string{"a.shell", "b.shell", "c.shell"} {
		if err := app.AddHost("lab", config.Host{Name: n, Host: n}); err != nil {
			t.Fatal(err)
		}
	}
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "3 hosts")
	tm.Type("/a.shell")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitAll(t, tm, "PROMPT$", " 1 a.shell ")

	for _, c := range []struct{ host, titles string }{ // prompts of 2, then 3 panes in a row
		{"b.shell", `PROMPT\$[^│\n]*│[^│\n]*PROMPT\$`},
		{"c.shell", `PROMPT\$[^│\n]*│[^│\n]*PROMPT\$[^│\n]*│[^│\n]*PROMPT\$`},
	} {
		prefix(tm, "%")
		waitFor(t, tm, "new pane in a.shell")
		tm.Type("/" + c.host) // the picker starts with an empty search line
		tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
		tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
		re := regexp.MustCompile(c.titles)
		waitScreen(t, tm, re.String(), re.MatchString)
	}
	prefix(tm, "0")
	tm.Send(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	waitFor(t, tm, "3 ssh sessions are open")
	tm.Type("y")
	m, _ := tm.FinalModel(t, finalOpt()).(*model)
	if m.filter.Value() != "" || len(m.tabs) != 1 || len(m.tabs[0].root.panes()) != 3 {
		t.Fatalf("filter %q, %d tabs", m.filter.Value(), len(m.tabs))
	}
}

func TestInitialFilterKept(t *testing.T) {
	setup(t, "lab")
	for _, h := range []config.Host{{Name: "web1", Host: "10.0.1.15"}, {Name: "db1", Host: "10.0.2.1"}} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab", Filter: "web"}).(*model)
	if m.filter.Value() != "web" || len(m.shown) != 1 || m.shown[0].Name != "web1" {
		t.Fatalf("filter %q, %d shown", m.filter.Value(), len(m.shown))
	}
}

func TestReattachFilterLeavesSearch(t *testing.T) {
	setup(t, "lab")
	const filter = "missing.example.com"
	for _, opts := range []Options{{Filter: filter}, {Target: filter}} {
		m := New(Options{Tenant: "lab"}).(*model)
		t.Cleanup(m.shutdown)
		m.Update(digitKey("/web10"))
		m.Update(openMsg{Options{}})
		if !m.typing || m.filter.Value() != "web10" {
			t.Fatal("plain reattach interrupted search")
		}
		m.Update(openMsg{opts})
		if m.typing || m.filter.Focused() {
			t.Fatalf("reattaching with %+v left search active", opts)
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.conn != nil || m.filter.Value() != filter {
			t.Fatalf("Enter submitted the unmatched filter from %+v as an address", opts)
		}
	}
}

func TestExactNameFilterFollowsSelection(t *testing.T) {
	setup(t, "lab")
	for _, h := range []config.Host{
		{Name: "web1", Host: "192.0.2.1", Note: "nginx frontend"},
		{Name: "web10", Host: "192.0.2.10"},
		{Name: "web11", Host: "192.0.2.11"},
	} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab"}).(*model)
	m.Update(digitKey("/web1"))
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.shown) != 3 || m.cur != 0 || m.shown[0].Name != "web1" {
		t.Fatalf("exact name not selected first: %d, %+v", m.cur, m.shown)
	}
	check := func(want string) {
		t.Helper()
		if r := m.target(); r == nil || r.Target != want {
			t.Fatalf("enter targets %+v, want %s", r, want)
		}
	}
	check("web1")
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	check("web10")
	m.press(5, 6)
	check("web11")

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 8})
	_ = m.View().Content
	m.Update(openMsg{Options{}})
	check("web11")
	if m.top == 0 {
		t.Fatal("lost scroll position on reattach")
	}
	m.Update(openMsg{Options{Filter: "web1"}})
	check("web1")
	if m.top != 0 {
		t.Fatal("new filter did not scroll to the first result")
	}
}

func TestDoubleClickIgnoresSearchArguments(t *testing.T) {
	setup(t, "lab")
	for _, name := range []string{"web1", "web10"} {
		h := config.Host{Name: name, Host: name + ".example.com", User: "user", Groups: []string{"prod"}}
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{"web1 prod", "user@web"} {
		m := New(Options{Tenant: "lab"}).(*model)
		t.Cleanup(m.shutdown)
		m.Update(digitKey("/" + q))
		if len(m.shown) != 2 || m.shown[1].Name != "web10" {
			t.Fatalf("%q: unexpected matches %v", q, m.shown)
		}
		for range 2 {
			m.press(5, 5)
			m.release(5, 5)
		}
		if m.conn == nil || m.conn.s == nil {
			t.Fatalf("%q: no connection, %s", q, m.status)
		}
		if r := m.conn.s.Retry(); r.Target != "web10" || len(r.Args) != 0 || m.retype != "" {
			t.Fatalf("%q: request %+v, retry %q", q, r, m.retype)
		}
	}
}

func TestSearchEnterDoesNotRunTrailingWord(t *testing.T) {
	setup(t, "lab")
	for _, name := range []string{"web1", "web10"} {
		h := config.Host{Name: name, Host: name + ".example.com", User: "user", Groups: []string{"prod"}}
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(digitKey("/web1 prod"))
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn != nil || m.typing {
		t.Fatalf("search enter connected unexpectedly: conn %v typing %v", m.conn != nil, m.typing)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn == nil || m.conn.s == nil {
		t.Fatal("second enter did not connect selected host")
	}
	if r := m.conn.s.Retry(); r.Target != "web10" || len(r.Args) != 0 {
		t.Fatalf("unexpected retry %+v", r)
	}
}

func TestFilteredListUsesSavedHostsOnly(t *testing.T) {
	setup(t, "lab", "other")
	if err := app.AddHost("lab", config.Host{Name: "web1", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab", Filter: "web1"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(digitKey("/"))
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn != nil || strings.Contains(m.View().Content, "enter connects to") {
		t.Fatal("inactive filter treated as an address in another tenant")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	m.ov.(*hostForm).in[fName].SetValue("api")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if r := m.target(); r == nil || r.Target != "api" || !r.SavedOnly {
		t.Fatalf("renamed host: %+v", r)
	}
	m.Update(digitKey("/api"))
	m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	m.Update(digitKey("y"))
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn != nil || m.target() != nil {
		t.Fatal("deleted host treated as an address")
	}
}

func TestListRejectsStaleRow(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "web1", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	if err := app.RemoveHost("lab", "web1"); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn != nil || !strings.Contains(m.status, "not a saved host") {
		t.Fatalf("stale row: %q", m.status)
	}
}

func TestMarkedHostIgnoresIncompleteSearch(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "web1", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	m.Update(digitKey("/web1 -n"))
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.typing || m.conn != nil {
		t.Fatal("first Enter did not return to the list")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn == nil || m.conn.s == nil || m.conn.s.Host != "web1" || m.retype != "" {
		t.Fatalf("marked host: %s, retry %q", m.status, m.retype)
	}
}

func TestExactFilterDoesNotConnect(t *testing.T) {
	setup(t, "lab")
	for _, h := range []config.Host{{Name: "web1", Host: "10.0.1.15", Groups: []string{"prod"}}, {Name: "w-pr-od", Host: "10.0.2.1"}} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		q     string
		shown int
	}{{"'prod web", 1}, {"'nothing", 0}} {
		m := New(Options{Tenant: "lab", Filter: c.q}).(*model)
		if len(m.shown) != c.shown {
			t.Fatalf("%q: %d shown", c.q, len(m.shown))
		}
		m.search(true)
		if cmd, _ := m.searchKey(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || m.typing || m.filter.Value() != c.q {
			t.Fatalf("%q: enter connected or cleared the filter %q", c.q, m.filter.Value())
		}
	}
}

func TestExactFilterNoMatchIsNotAnAddress(t *testing.T) {
	setup(t, "lab")
	for _, h := range []config.Host{{Name: "web1", Host: "10.0.1.15", Groups: []string{"prod"}}} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab", Filter: "'nothing"}).(*model)
	if len(m.shown) != 0 {
		t.Fatalf("%d shown", len(m.shown))
	}
	if r := m.target(); r != nil {
		t.Fatalf("enter targets %q, want nothing: an exact word is no address", r.Target)
	}
	if cmd := m.enter(); cmd != nil {
		t.Fatal("enter in the list connects the exact-word line")
	}
	m = New(Options{Tenant: "lab", Filter: "'prod web"}).(*model)
	if r := m.target(); r == nil || r.Target != "web1" || len(r.Args) > 0 {
		t.Fatalf("enter targets %+v, want the host web1", r)
	}
}

func TestFailedLoginRestoresTypedAddress(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Type("/u@bad.example")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "bad.example (not saved): ")
	tm.Type("x") // continues the restored address
	tm.Quit()
	tm.WaitFinished(t, finalOpt())
	m, _ := tm.FinalModel(t).(*model)
	if m.filter.Value() != "u@bad.examplex" || !m.typing {
		t.Fatalf("filter %q", m.filter.Value())
	}
}

func TestFailedLoginRestoresSavedHostArguments(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "bad.example", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "bad.example")
	const line = "bad.example -p 2222 -- echo QA"
	tm.Type("/" + line)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "Could not resolve hostname")
	tm.Type("x")
	waitFor(t, tm, line+"x")
}

// TestMouseConnectAndCopy double clicks a host and copies a drag over its
// pane.
func TestMouseConnectAndCopy(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "web.shell", Host: "web.shell"}); err != nil {
		t.Fatal(err)
	}
	var got atomic.Value
	old := copyText
	copyText = func(s string) error { got.Store(s); return nil }
	t.Cleanup(func() { copyText = old })
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "web.shell")
	mouse := func(a mouseAction, x, y int) {
		tm.Send(mouseMessage(a, tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
	}
	for range 2 {
		mouse(mousePress, 5, 4) // the first host row
		mouse(mouseRelease, 5, 4)
	}
	waitAll(t, tm, "PROMPT$", " 1 web.shell ")
	mouse(mousePress, 0, 1)
	mouse(mouseMotion, 4, 1)
	mouse(mouseRelease, 4, 1)
	waitFor(t, tm, "copied 5 characters")
	if s, _ := got.Load().(string); s != "PROMP" {
		t.Fatalf("copied %q", s)
	}
}

// TestOverlayStartsWithEmptyStatus: the list's status does not leak into an
// overlay, and an empty master password keeps the prompt open.
func TestOverlayStartsWithEmptyStatus(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	m.setStatus("saved web1", false)
	m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	if m.ov == nil || m.statusLine() != "" {
		t.Fatalf("ov %v status %q", m.ov, m.statusLine())
	}
	m.setStatus("address is required", true)
	if m.statusLine() == "" {
		t.Fatal("status produced inside the overlay is hidden")
	}

	m.ov = nil
	m.askMaster("test", func(string) error { return errors.New("boom") }, func(*model, error) tea.Cmd { return nil })
	p, ok := m.ov.(*prompt)
	if !ok {
		t.Fatalf("overlay %T", m.ov)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.ov != p || p.err == "" || p.busy {
		t.Fatalf("empty master closed the prompt: err %q busy %v", p.err, p.busy)
	}
}

// TestLocalShell: ! opens a local shell in a tab, prefix c another one;
// from the split pick ! puts one in a new pane of the tab.
func TestLocalShell(t *testing.T) {
	setup(t, "lab")
	sh := filepath.Join(t.TempDir(), "sh")
	if err := os.WriteFile(sh, []byte("#!/bin/sh\necho LOCAL-$$\nexec cat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", sh)
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Type("!")
	waitAll(t, tm, "1 local", "LOCAL-")
	prefix(tm, "c")
	waitFor(t, tm, "2 local")
	prefix(tm, "%")
	waitFor(t, tm, "! local shell")
	tm.Type("!")
	waitFor(t, tm, "│LOCAL-") // the split: a second local shell beside the first
	if hs := hostsOf(t, "lab").Hosts; len(hs) != 0 {
		t.Fatalf("saved %+v", hs)
	}
}

// TestPrefixTenants covers prefix t: the tenant menu from a session tab, a
// choice there shows that tenant's host list.
func TestPrefixTenants(t *testing.T) {
	setup(t, "lab", "prod")
	t.Setenv("SHELL", "/bin/cat")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "no hosts yet")
	tm.Type("!")
	waitFor(t, tm, "1 local")
	prefix(tm, "t")
	waitAll(t, tm, "● lab", "prod", "+ new tenant")
	tm.Type("j")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitAll(t, tm, "tenant: prod", "tenant prod")
}

func TestConnectionSettings(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	m.connectionMenu()
	m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	f := m.ov.(*hostForm)
	f.in[fUser].SetValue("user")
	f.update(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m.connectionMenu()
	m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.ov.(*prompt).submit(m, "vpn")
	f = m.ov.(*hostForm)
	f.in[fJump].SetValue("!")
	f.update(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m.search(true)
	m.filter.SetValue("web @v")
	m.searchKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.filter.Value() != "web @vpn " {
		t.Fatal(m.filter.Value())
	}
	r := m.target()
	if _, err := r.SplitLine(r.Args); err != nil || r.Preset != "vpn" {
		t.Fatalf("%+v %v", r, err)
	}
	f = newHostForm("new host", "lab", "", config.Host{Name: "web", Host: "192.0.2.1"})
	f.in[fPreset].SetValue("vpn")
	f.save(m)
	if len(m.all) != 1 || m.all[0].User != "user" || !m.all[0].Direct || m.all[0].Stored.User != "" {
		t.Fatalf("%+v", m.all)
	}
}

func TestSearchEnterHint(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "web1", Host: "192.0.2.1", User: "user"}); err != nil {
		t.Fatal(err)
	}
	if err := app.SavePreset("lab", "vpn", &config.Preset{User: "deploy"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query            string
		marked, connects bool
	}{
		{"", false, false},
		{"web1", false, false},
		{"web1 @vpn", false, true},
		{"user@192.0.2.1", false, true},
		{"new.example.com", false, true},
		{"'missing", false, false},
		{"new.example.com", true, false},
	} {
		m := New(Options{Tenant: "lab", Filter: tc.query}).(*model)
		if tc.marked {
			m.toggleMark("web1")
		}
		m.search(true)
		view := ansi.Strip(m.View().Content)
		if strings.Contains(view, "enter connect ·") != tc.connects ||
			strings.Contains(view, "enter back to the list") == tc.connects ||
			(!tc.connects && strings.Contains(view, "enter connects to")) {
			t.Errorf("query %q, marked %t, want connect %t:\n%s", tc.query, tc.marked, tc.connects, view)
		}
	}
}

func TestPresetSearchAndSave(t *testing.T) {
	setup(t, "lab", "other")
	if err := app.SavePreset("lab", "vpn", &config.Preset{User: "deploy"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	m.search(true)
	m.filter.SetValue("192.0.2.3:22 @missing")
	if _, ok := m.searchKey(tea.KeyPressMsg{Code: tea.KeyTab}); !ok {
		t.Fatal("unmatched preset switched tenant")
	}
	m.filter.SetValue("192.0.2.3:22 @v")
	m.searchKey(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	f := m.ov.(*hostForm)
	h, _, err := f.host()
	if err != nil || h.Preset != "vpn" || h.Port != 22 {
		t.Fatalf("seed: %+v, %v", h, err)
	}
}

func TestAddFromSearchOptions(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "gateway", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := app.SavePreset("lab", "vpn", &config.Preset{User: "user", Jump: "gateway"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		line, name, jump string
		direct           bool
	}{
		{"user@192.0.2.10:22 -l deploy -p 2222 -i ~/.ssh/test -J gateway -n web1 @vpn +prod +web", "web1", "gateway", false},
		{"192.0.2.10 -ldeploy -p2222 -i~/.ssh/test -J192.0.2.1 -nweb2 @vpn +prod,web", "web2", "gateway", false},
		{"deploy@192.0.2.10:2222 -i ~/.ssh/test -J none -n web3 @vpn +prod,web -- echo -p 3333", "web3", "", true},
	} {
		m := New(Options{Tenant: "lab", Filter: tc.line}).(*model)
		m.search(true)
		m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
		if _, ok := m.ov.(*hostForm); !ok {
			t.Fatalf("no form: %q", m.status)
		}
		m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		h := hostsOf(t, "lab").Find(tc.name)
		if h == nil || h.Host != "192.0.2.10" || h.User != "deploy" || h.Port != 2222 ||
			h.Identity != "~/.ssh/test" || h.Jump != tc.jump || h.Direct != tc.direct ||
			h.Preset != "vpn" || !slices.Equal(h.Groups, []string{"prod", "web"}) || m.conn != nil {
			t.Fatalf("%q saved %+v: %s", tc.line, h, m.status)
		}
	}
}

func TestAddFromSearchRejectsInvalidOptions(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "gateway", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{
		"-J missing", "-J user@192.0.2.1:2222", "-J first,second", "-J", "-p 99999", "-i", "-n",
		"-vJ gateway", "-o ProxyJump=gateway", "-J none -J gateway", "-i first -isecond",
	} {
		line := "192.0.2.10 " + args
		m := New(Options{Tenant: "lab", Filter: line}).(*model)
		m.search(true)
		m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
		if m.ov != nil || !m.isErr || !m.typing || m.filter.Value() != line || m.conn != nil {
			t.Fatalf("%q: overlay %T, status %q", line, m.ov, m.status)
		}
	}
}

func TestAmbiguousTargetPreset(t *testing.T) {
	setup(t, "lab")
	for _, n := range []string{"web1", "web2"} {
		if err := app.AddHost("lab", config.Host{Name: n, Host: "192.0.2.1"}); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab", Target: "web", Preset: "missing"}).(*model)
	m.startTarget()
	u, ok := m.ov.(*menu)
	if !ok || len(u.items) != 2 {
		t.Fatal("no choice of matching hosts")
	}
	u.update(m, tea.KeyPressMsg{Code: tea.KeyDown})
	u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(m.status, "unknown preset") {
		t.Fatalf("lost preset: %s", m.status)
	}
}

func TestFormScrollsWithFocus(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	check := func(label string) {
		t.Helper()
		v := m.view()
		for _, row := range strings.Split(v, "\n") {
			if strings.Contains(row, cellMark(0)) && strings.Contains(ansi.Strip(row), label) {
				return
			}
		}
		t.Fatalf("missing cursor on %s:\n%s", label, v)
	}
	sized(m, 60, 11)
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	check("options")
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m.Update(digitKey("p"))
	sized(m, 24, 11)
	if v := m.view(); !regexp.MustCompile(`auth +password`).MatchString(ansi.Strip(v)) {
		t.Fatalf("selected auth hidden:\n%s", v)
	}
	sized(m, 60, 11)
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	check("address")
	if v := m.View().Content; !strings.Contains(v, "address is required") {
		t.Fatalf("missing error:\n%s", v)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	check("name")
	sized(m, 60, 24)
	if v := m.View().Content; !strings.Contains(v, "options") {
		t.Fatalf("form still clipped:\n%s", v)
	}
}

func TestInputResize(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	m.search(true)
	line := strings.Repeat("界", 24) + "end"
	m.filter.SetValue(line)
	for _, w := range []int{100, 42, 100} {
		sized(m, w, 20)
		v := m.view()
		if !strings.Contains(v, "end"+cellMark(0)) || w == 100 && !strings.Contains(v, line) {
			t.Fatalf("search at width %d:\n%s", w, v)
		}
	}
	m.filter.SetCursor(18)
	sized(m, 42, 20)
	if v := m.view(); m.filter.Position() != 18 || !strings.Contains(v, cellMark(0)+"界") {
		t.Fatalf("cursor moved during resize:\n%s", v)
	}
	p := newPrompt("change password", "new master password for all tenants (min 12 chars)", true)
	p.in.SetValue("abc")
	p.text = make([]string, 10)
	p.err = "try again"
	m.ov = p
	sized(m, 42, 11)
	if v := m.view(); !strings.Contains(v, "•••"+cellMark(0)) || !strings.Contains(v, p.err) {
		t.Fatalf("missing prompt input:\n%s", v)
	}
}

func TestFrameWidth(t *testing.T) {
	tenant := strings.Repeat("a", 32)
	setup(t, tenant)
	m := New(Options{Tenant: tenant}).(*model)
	for _, w := range []int{60, 40, 32, 24, 18, 80} {
		sized(m, w, 12)
		for _, o := range []overlay{nil, &menu{ttl: strings.Repeat("界", 30), items: []menuItem{{label: "web"}}}} {
			m.ov = o
			for _, row := range strings.Split(m.view(), "\n") {
				if n := ansi.StringWidth(row); n != w {
					t.Fatalf("width %d, want %d: %s", n, w, row)
				}
			}
		}
	}
}

func TestShortListAndMenu(t *testing.T) {
	m, mk := guestModel(t)
	if err := app.AddHost(m.tenant, config.Host{Name: "web1", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m.reload("")
	m.Update(digitKey("/web"))
	for bar := range 2 {
		if bar == 1 {
			mk("shell", m.tenant)
		}
		for _, h := range []int{9, 8, 7, 10} {
			sized(m, 63, h+bar)
			v := m.view()
			if strings.Count(v, "\n")+1 > m.h || !strings.Contains(v, "web"+cellMark(0)) {
				t.Fatalf("search at height %d:\n%s", m.h, v)
			}
			lines := strings.Split(ansi.Strip(v), "\n")
			y := slices.IndexFunc(lines, func(s string) bool { return strings.Contains(s, "▸ web1") })
			if y < 0 || m.hit(5, y).host != 0 || m.hit(5, y+1).host != -1 {
				t.Fatalf("host hit at row %d:\n%s", y, v)
			}
			m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
			v = m.view()
			lines = strings.Split(ansi.Strip(v), "\n")
			y = slices.IndexFunc(lines, func(s string) bool { return strings.Contains(s, "app2") })
			if len(lines) > m.h || y < 0 || m.hit(5, y).item != 1 || m.hit(5, bar+h-2).item != -1 {
				t.Fatalf("menu hit at row %d:\n%s", y, v)
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		}
	}
}

func TestShortFormAndPrompt(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	sized(m, 45, 7)
	m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	f := m.ov.(*hostForm)
	f.in[fPort].SetValue("99999")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	v := m.view()
	if strings.Count(v, "\n")+1 > m.h || !strings.Contains(v, "99999"+cellMark(0)) || !strings.Contains(v, "port must be") {
		t.Fatal(v)
	}
	p := newPrompt("host key", "answer", false)
	p.text = []string{"one", "two", "three", "four"}
	m.ov = p
	for _, err := range []string{"", "try again"} {
		p.err = err
		v = m.view()
		if strings.Count(v, "\n")+1 > m.h || !strings.Contains(v, cellMark(0)) || !strings.Contains(v, err) || !strings.Contains(v, "pgup/pgdn") {
			t.Fatal(v)
		}
	}
}

func TestTinyFrameInput(t *testing.T) {
	m, mk := guestModel(t)
	tb := mk("shell", m.tenant)
	m.Update(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	sized(m, 63, 7)
	if m.prefix || !strings.Contains(m.View().Content, "Enlarge window") {
		t.Fatal("hidden list kept prefix or did not ask for room")
	}
	m.Update(digitKey("/web"))
	if m.typing {
		t.Fatal("hidden search accepted input")
	}
	sized(m, 63, 8)
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	menu := m.ov
	sized(m, 63, 7)
	m.Update(tea.MouseClickMsg{X: 5, Y: 3, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 5, Y: 3, Button: tea.MouseLeft})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.ov != menu || m.tenant != "app1" {
		t.Fatal("hidden menu accepted input")
	}
	sized(m, 63, 8)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.switchTab(m.tabIndex(tb))
	sized(m, 63, 6)
	if strings.Contains(m.View().Content, "Enlarge window") {
		t.Fatal("small session hidden")
	}
	m.Update(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if !m.prefix {
		t.Fatal("session lost prefix")
	}
}

func TestTinyFrameEscAndQuit(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	sized(m, 63, 7)
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if m.ov == nil {
		t.Fatal("tenant menu did not open")
	}
	sized(m, 63, 6)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.ov != nil {
		t.Fatalf("Esc did not close tiny-frame overlay: %T", m.ov)
	}
	sized(m, 63, 7)
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if m.ov == nil {
		t.Fatal("tenant menu did not reopen")
	}
	sized(m, 63, 6)
	menu := m.ov
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	if cmd == nil && m.ov == menu {
		t.Fatal("Ctrl+Q was ignored in tiny frame")
	}
}
