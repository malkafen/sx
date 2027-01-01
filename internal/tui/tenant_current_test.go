package tui

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestTenantSwitchSaveFailure(t *testing.T) {
	for _, how := range []string{"tab", "backtab", "menu", "tabs"} {
		t.Run(how, func(t *testing.T) {
			setup(t, "global", "lab")
			m := New(Options{Tenant: "global"}).(*model)
			defer m.shutdown()
			write := func(text string) {
				t.Helper()
				if err := os.WriteFile(paths.GlobalConfig(), []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			const broken = "current: global\nstats: wrong\n"
			write(broken)
			switch how {
			case "tab":
				m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			case "backtab":
				m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
			case "menu":
				runMenuItem(t, m, m.tenantMenu(), "  lab")
			case "tabs":
				runMenuItem(t, m, m.tabMenu(), "  lab · host list")
			}
			if m.tenant != "lab" || !m.isErr || !strings.Contains(m.status, "not saved as current (lab)") || strings.Contains(m.status, "\n") {
				t.Errorf("tenant %q, status %q", m.tenant, m.status)
			}
			if got, err := os.ReadFile(paths.GlobalConfig()); err != nil || string(got) != broken {
				t.Fatalf("changed config: %q, %v", got, err)
			}
			write("current: global\n")
			runMenuItem(t, m, m.tenantMenu(), "● lab")
			if m.isErr || config.CurrentTenant("") != "lab" {
				t.Fatalf("retry failed: %q", m.status)
			}
		})
	}
}

func TestTenantCurrentWarningWidth(t *testing.T) {
	name := strings.Repeat("x", 32)
	setup(t, "global", name)
	m := New(Options{Tenant: "global"}).(*model)
	defer m.shutdown()
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	if err := os.WriteFile(paths.GlobalConfig(), []byte("current: global\nstats: wrong\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.tenant != name || !strings.Contains(m.View().Content, "not saved as current") {
		t.Error("missing warning in 40 columns")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.tenant != "global" || m.isErr || m.status != "tenant global" {
		t.Errorf("false warning for saved tenant: %q", m.status)
	}
}

func TestTenantChangePartialResult(t *testing.T) {
	for _, action := range []string{"created", "deleted", "deleted with load error", "switch with load error"} {
		t.Run(action, func(t *testing.T) {
			setup(t, "global", "lab")
			m := New(Options{Tenant: "global"}).(*model)
			defer m.shutdown()
			const broken = "current: global\nstats: wrong\n"
			if err := os.WriteFile(paths.GlobalConfig(), []byte(broken), 0o600); err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(action, "load error") {
				if err := os.WriteFile(paths.HostsFile("lab"), []byte("hosts: [\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			switch action {
			case "created":
				runMenuItem(t, m, m.tenantMenu(), "+ new tenant…")
				m.ov.(*prompt).submit(m, "dev")
				if m.tenant != "dev" || !config.TenantExists("dev") {
					t.Fatal("tenant not created")
				}
			case "switch with load error":
				m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			default:
				runMenuItem(t, m, m.tenantMenu(), "delete tenant global…")
				m.Update(digitKey("y"))
				if m.tenant != "lab" || config.TenantExists("global") {
					t.Fatal("tenant not deleted")
				}
			}
			if action == "created" || action == "deleted" {
				name := "dev"
				if action == "deleted" {
					name = "global"
				}
				if !strings.Contains(m.status, action+" tenant "+name) {
					t.Errorf("missing name of %s tenant", action)
				}
				m.Update(tea.WindowSizeMsg{Width: 18, Height: 24})
				if !strings.Contains(m.View().Content, "not saved") {
					t.Error("hidden warning at 18 columns")
				}
			}
			if !m.isErr || m.brief {
				t.Error("missing persistent error")
			}
			if !strings.HasPrefix(action, "switch") && !strings.Contains(m.status, strings.Fields(action)[0]+" tenant") {
				t.Errorf("lost operation result: %q", m.status)
			}
			if strings.HasSuffix(action, "load error") {
				if !strings.Contains(m.status, "hosts.yaml") || strings.Index(m.status, "hosts.yaml") >= strings.Index(m.status, "not saved as current") {
					t.Errorf("load error hidden: %q", m.status)
				}
			} else if !strings.Contains(m.status, "not saved as current") {
				t.Errorf("save failure hidden: %q", m.status)
			}
			if b, err := os.ReadFile(paths.GlobalConfig()); err != nil || string(b) != broken {
				t.Fatal("rewrote invalid settings")
			}
		})
	}
}

func TestCreateRequestedTenantSaveFailure(t *testing.T) {
	for _, how := range []string{"startup", "request"} {
		t.Run(how, func(t *testing.T) {
			setup(t, "global")
			opts := Options{Tenant: "ops"}
			var m *model
			if how == "startup" {
				m = New(opts).(*model)
			} else {
				m = New(Options{Tenant: "global"}).(*model)
				m.openRequest(opts)
			}
			defer m.shutdown()
			const broken = "current: global\nstats: wrong\n"
			if err := os.WriteFile(paths.GlobalConfig(), []byte(broken), 0o600); err != nil {
				t.Fatal(err)
			}
			answerTenant(t, m, "y")
			if m.tenant != "ops" || !config.TenantExists("ops") || !m.isErr || !strings.Contains(m.status, "created tenant ops") || !strings.Contains(m.status, "not saved as current") {
				t.Errorf("incomplete create status %q", m.status)
			}
			if data, err := os.ReadFile(paths.GlobalConfig()); err != nil || string(data) != broken {
				t.Error("invalid settings rewritten")
			}
		})
	}
}

func TestSwitchTabClearsSavedTenantWarning(t *testing.T) {
	setup(t, "global", "lab")
	m := New(Options{Tenant: "global"}).(*model)
	defer m.shutdown()
	defer func() { m.tabs = nil }()
	for _, tenant := range []string{"global", "lab"} {
		p := &pane{}
		m.tabs = append(m.tabs, &tab{tenant: tenant, num: 1, root: &node{p: p}, focus: p})
	}
	m.switchTab(1)
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(paths.GlobalConfig(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("current: global\nstats: wrong\n")
	m.switchTab(2)
	if !m.isErr || !strings.Contains(m.status, "not saved") {
		t.Fatal("missing warning")
	}
	write("current: global\n")
	m.switchTab(1)
	m.switchTab(2)
	if m.isErr || strings.Contains(m.status, "not saved") || config.CurrentTenant("") != "lab" {
		t.Errorf("stale warning: %q", m.status)
	}
	m.setStatus("unrelated", true)
	m.switchTab(1)
	checkStatus(t, m, "unrelated", true)
}

func TestTenantSaveFileError(t *testing.T) {
	setup(t, "global", "lab")
	m := New(Options{Tenant: "global"}).(*model)
	defer m.shutdown()
	if err := os.Remove(paths.GlobalConfig()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(paths.GlobalConfig(), 0o700); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if !m.isErr || !strings.Contains(m.status, "not saved") || !strings.Contains(m.status, "directory") {
		t.Errorf("missing file error: %q", m.status)
	}
}

func TestTenantWarningDuringRestore(t *testing.T) {
	for _, how := range []string{"saved", "off"} {
		t.Run(how, func(t *testing.T) {
			setup(t, "global", "lab")
			opts := Options{Tenant: "lab"}
			want := "restore off"
			if how == "saved" {
				st := newStore(t)
				if _, err := st.Save(twoTabs(t).snapshot()); err != nil {
					t.Fatal(err)
				}
				opts.Restore = newStoreAt(st)
				want = "restored 2 tabs"
			} else {
				opts.RestoreErr = os.ErrPermission
			}
			if err := os.WriteFile(paths.GlobalConfig(), []byte("current: global\nstats: wrong\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			m := New(opts).(*model)
			defer m.shutdown()
			check := func() {
				t.Helper()
				m.expireStatus(m.statusGen)
				if !m.isErr || !strings.Contains(m.status, "not saved as current") || !strings.Contains(m.status, want) {
					t.Errorf("missing restore or selection message: %q", m.status)
				}
			}
			check()
			if m.redo != nil {
				m.batch, m.redo = m.redo, nil
				m.batch.queue = nil
				m.batch.ok = m.batch.n
				m.setStatus("", false)
				m.connEnded(&connecting{})
				want = "panes connected"
				check()
			}
		})
	}
}

func TestTenantDeleteReplacementFailure(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	defer m.shutdown()
	if err := os.Symlink("missing", paths.TenantDir("global")); err != nil {
		t.Fatal(err)
	}
	runMenuItem(t, m, m.tenantMenu(), "delete tenant lab…")
	m.Update(digitKey("y"))
	if !m.isErr || m.brief || !strings.Contains(m.status, "deleted tenant lab") || !strings.Contains(m.status, "cannot create global") {
		t.Errorf("lost replacement failure: %q", m.status)
	}
	if config.TenantExists("lab") || config.TenantExists("global") || m.tenant == "lab" || len(m.all) != 0 {
		t.Error("stale tenant after deletion")
	}
	if tname, _ := config.RecordedTenant(); tname == "global" {
		t.Error("persisted missing replacement")
	}
}

func TestRemovedTenantInOpenMenu(t *testing.T) {
	for _, menu := range []string{"tenants", "tabs"} {
		t.Run(menu, func(t *testing.T) {
			setup(t, "global", "lab")
			m := New(Options{Tenant: "global"}).(*model)
			defer m.shutdown()
			m.ov = m.tenantMenu()
			if menu == "tabs" {
				m.ov = m.tabMenu()
			}
			if err := os.Rename(paths.TenantDir("lab"), paths.TenantDir("lab")+".offline"); err != nil {
				t.Fatal(err)
			}
			m.Update(digitKey("j"))
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.tenant != "global" || !m.isErr || !strings.Contains(m.status, "lab") {
				t.Errorf("selected %q with status %q", m.tenant, m.status)
			}
			if saved, err := config.RecordedTenant(); err != nil || saved != "global" {
				t.Errorf("saved tenant %q, error %v", saved, err)
			}
			if len(m.tenants) != 1 || m.tenants[0] != "global" {
				t.Errorf("stale tenant list: %v", m.tenants)
			}
		})
	}
}
