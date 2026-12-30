package config

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func loadPolicy(t *testing.T, policy string) (*HostsFile, error) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	data := "version: 1\nhosts:\n  - {name: web1, host: 192.0.2.1, groups: [web, prod]}\n  - {name: db1, host: 192.0.2.2, jump: web1}\n" + policy
	if err := os.WriteFile(paths.HostsFile("lab"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return LoadHosts("lab")
}

func TestPolicyInvalid(t *testing.T) {
	for policy, want := range map[string]string{
		"policy: readonly":                                              "policy needs keys",
		"policy: {host: {db1: {mode: deny}}}":                           `unsupported policy key "host"`,
		"policy: {hosts: }":                                             `"hosts" has no value`,
		"policy: {hosts: {db1: }}":                                      "the rule is empty",
		"policy: {hosts: {db1: {}}}":                                    "the rule is empty",
		"policy: {hosts: {db2: {mode: deny}}}":                          `host "db2" not found`,
		"policy: {groups: {'a b': {mode: deny}}}":                       `invalid group "a b"`,
		"policy: {tenant: {mode: read-only}}":                           `invalid mode "read-only"`,
		"policy: {tenant: {mode: , cp: none}}":                          `"mode" has no value`,
		"policy: {tenant: {mode: ''}}":                                  `"mode" has no value`,
		"policy: {tenant: {mode: readonly, confirm: true}}":             `unsupported policy key "confirm"`,
		"policy: {tenant: {mode: deny, cp: download}}":                  "mode deny goes without",
		"policy: {tenant: {mode: readonly, deny: [rm]}}":                "deny patterns need mode allow",
		"policy: {tenant: {allow: [df]}}":                               "allow patterns need mode readonly",
		"policy: {tenant: {mode: readonly, allow: df}}":                 "allow needs a non-empty list",
		"policy: {tenant: {mode: readonly, allow: ['']}}":               "allow needs non-empty strings",
		"policy: {tenant: {mode: readonly, allow: ['cat /var/log/*']}}": "* as a whole word",
		"policy: {tenant: {mode: readonly, allow: ['df | wc']}}":        "invalid pattern",
		"policy: {tenant: {cp: read}}":                                  `invalid cp "read"`,
		"policy: {tenant: {cp: none, cp_paths: [/tmp]}}":                "cp_paths needs cp",
		"policy: {tenant: {mode: readonly, cp_paths: [/tmp]}}":          "cp_paths needs cp",
		"policy: {tenant: {cp_paths: [tmp]}}":                           "clean absolute path",
		"policy: {tenant: {cp_paths: [/tmp/../etc]}}":                   "clean absolute path",
		"policy: {tenant: {max_hosts: 0}}":                              "max_hosts needs",
		"policy: {tenant: {max_hosts: 1.5}}":                            "max_hosts needs",
		"policy: {tenant: {max_hosts: -1}}":                             "max_hosts needs",
		"policy: {tenant: {cp: none, cp: both}}":                        "already",
	} {
		if _, err := loadPolicy(t, policy+"\n"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", policy, err, want)
		}
	}
}

func TestPolicyRuleErrorOrder(t *testing.T) {
	r := Rule{Mode: ModeAllow, Allow: []string{"a|b"}, CP: "bad", CPPaths: []string{"tmp"}, MaxHosts: -1}
	checkError(t, r.validate(), "allow patterns need mode readonly")

	r.Mode = ModeReadonly
	checkError(t, r.validate(), `invalid pattern "a|b": use plain words and * as a whole word`)

	r.Allow = []string{"uptime"}
	checkError(t, r.validate(), `invalid cp "bad": use none, download, upload or both`)

	r.CP = ""
	checkError(t, r.validate(), "cp_paths needs cp download, upload or both")

	r.CP = CopyDownload
	checkError(t, r.validate(), `invalid cp_paths entry "tmp": use a clean absolute path`)

	r.CPPaths = []string{"/tmp"}
	checkError(t, r.validate(), "max_hosts needs a number from 1")

	r.MaxHosts = 1
	checkError(t, r.validate(), "")
}

func TestPolicyYAML(t *testing.T) {
	for policy, want := range map[string]string{
		"policy: {tenant: {cp: download, cp_paths: [null]}}":           "line 5: cp_paths",
		"policy: {tenant: {deny: [reboot, ~]}}":                        "line 5: deny",
		"policy: {tenant: {mode: readonly, allow: [!!null null, df]}}": "line 5: allow",
		"policy:\n  tenant:\n    deny:\n      - reboot\n      - ":      "line 9: deny",
		"policy: {tenant: {deny: [true]}}":                             "line 5: deny",
		"policy: {tenant: {mode: readonly, allow: [123]}}":             "line 5: allow",
		"policy: {tenant: {deny: [' ']}}":                              "line 5: deny",
		"policy: {tenant: {cp_paths: ['']}}":                           "line 5: cp_paths",
		"policy: {tenant: {deny: [[reboot]]}}":                         "line 5: deny",
		"policy: {tenant: {cp_paths: /tmp}}":                           "line 5: cp_paths",
		"policy: {tenant: {cp: download, cp_paths: []}}":               "line 5: cp_paths",
		"policy: {tenant: {mode: deny, allow: []}}":                    "line 5: allow",
		"policy: {tenant: {allow: []}}":                                "line 5: allow",
		"policy: {tenant: {mode: allow, deny: []}}":                    "line 5: deny",
		"policy: {tenant: {deny: [df], deny: [uptime]}}":               "line 5: mapping key",
		"x: &x null\npolicy: {tenant: {deny: [*x]}}":                   "line 6: deny",
		"x: &x null\npolicy: {tenant: {cp_paths: *x}}":                 "line 6:",
		"x: &x [/tmp, null]\npolicy: {tenant: {cp_paths: *x}}":         "line 5: cp_paths",
		"policy: {groups: {null: {mode: deny}}}":                       "line 5:",
		"policy: {groups: {prod: null}}":                               "line 5:",
		"x: &x ~\npolicy: {hosts: {web1: *x}}":                         "line 6:",
		"policy: {groups: {<<: {prod: null}}}":                         "line 5:",
		"policy: {tenant: {<<: {deny: [null]}}}":                       "line 5:",
	} {
		_, err := loadPolicy(t, policy+"\n")
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: %v, want one line containing %q", policy, err, want)
		}
	}
}

func TestPolicyAliases(t *testing.T) {
	f, err := loadPolicy(t, `policy:
  tenant: {deny: &commands [&cmd reboot, "true", '123', !!str null]}
  groups:
    web: {deny: *commands}
    123: {mode: readonly}
  hosts:
    web1: {deny: [*cmd]}
`)
	if err != nil {
		t.Fatal(err)
	}
	if f.Policy.Groups["123"].Mode != ModeReadonly ||
		!reflect.DeepEqual(f.Policy.Groups["web"].Deny, []string{"reboot", "true", "123", "null"}) ||
		!reflect.DeepEqual(f.Policy.Hosts["web1"].Deny, []string{"reboot"}) {
		t.Fatalf("%+v", f.Policy)
	}
}

func TestPolicyRules(t *testing.T) {
	f, err := loadPolicy(t, `policy:
  tenant: {max_hosts: 5}
  groups:
    prod: {mode: readonly, allow: [uptime]}
    other: {mode: deny}
  hosts:
    web1: {cp: download}
    db1: {mode: deny}
`)
	if err != nil {
		t.Fatal(err)
	}
	want := []ScopedRule{
		{"tenant", "", Rule{Mode: "allow", CP: "both", MaxHosts: 5}},
		{"group", "prod", Rule{Mode: "readonly", Allow: []string{"uptime"}, CP: "none"}},
		{"host", "web1", Rule{Mode: "allow", CP: "download"}},
	}
	if got := f.RulesFor(*f.Find("web1")); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}

	if err := f.Replace("web1", Host{Name: "web2", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if !f.Remove("db1") {
		t.Fatal("db1 not removed")
	}
	if err := SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	f, err = LoadHosts("lab")
	if err != nil {
		t.Fatal(err)
	}
	if p := f.Policy; p.Tenant.MaxHosts != 5 || len(p.Groups) != 2 || len(p.Hosts) != 1 || p.Hosts["web2"].CP != "download" {
		t.Fatalf("after rename and removal: %+v", p)
	}
}

func TestPolicyAbsent(t *testing.T) {
	for _, policy := range []string{"", "policy:\n"} {
		f, err := loadPolicy(t, policy)
		if err != nil || len(f.RulesFor(*f.Find("web1"))) != 0 {
			t.Fatalf("%q: %v", policy, err)
		}
		if err := SaveHosts("lab", f); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(paths.HostsFile("lab")); err != nil || strings.Contains(string(b), "policy") {
			t.Fatalf("saved %s %v", b, err)
		}
	}
}

func TestDenyRun(t *testing.T) {
	readonly := Rule{Mode: "readonly", Allow: []string{"uptime", "systemctl status *", "ip * show"}}
	deny := Rule{Deny: []string{"reboot", "rm *"}}
	for _, c := range []struct {
		rule    Rule
		command []string
		ok      bool
	}{
		{readonly, []string{"uptime"}, true},
		{readonly, []string{" uptime "}, true},
		{readonly, []string{"uptime", "-p"}, false},
		{readonly, []string{"/usr/bin/uptime"}, false},
		{readonly, []string{"systemctl status nginx"}, true},
		{readonly, []string{"systemctl", "status"}, true},
		{readonly, []string{"systemctl", "status", "nginx", "--no-pager"}, true},
		{readonly, []string{"systemctl", "stop", "nginx"}, false},
		{readonly, []string{"systemctl"}, false},
		{readonly, []string{"ip", "addr", "show"}, true},
		{readonly, []string{"ip", "addr add", "show"}, false},
		{readonly, []string{"A=1", "uptime"}, false},
		{readonly, []string{"systemctl\u00a0status"}, false},
		{deny, []string{"uptime"}, true},
		{deny, []string{"reboot"}, false},
		{deny, []string{"reboot", "--help"}, true},
		{deny, []string{"rm"}, false},
		{deny, []string{"rm -rf", "/tmp/x"}, false},
		{deny, []string{"A=1", "B=2", "rm", "x"}, false},
		{Rule{Mode: "readonly", CP: "download"}, []string{"uptime"}, false},
		{Rule{Mode: "deny"}, []string{"uptime"}, false},
		{Rule{CP: "none"}, []string{"uptime; rm x"}, true},
	} {
		r := ScopedRule{Rule: c.rule.effective()}
		if why := r.DenyRun(c.command, false, 1); (why == "") != c.ok {
			t.Errorf("%+v %q: %q", c.rule, c.command, why)
		}
	}
	for _, s := range []string{";", "|", "&", "$(rm)", "`rm`", ">f", "<f", "\nrm", "\trm", "\rrm", "'x'", `"x"`, `\x`, "{a,b}", "/*", "?", "[a]", "#", "!"} {
		for _, rule := range []Rule{{Mode: "readonly", Allow: []string{"*"}}, deny} {
			r := ScopedRule{Rule: rule.effective()}
			if why := r.DenyRun([]string{"uptime", s}, false, 1); !strings.Contains(why, "no shell syntax") {
				t.Errorf("%s %q: %q", r.Mode, s, why)
			}
		}
	}
}

func TestDenyCopy(t *testing.T) {
	logs := Rule{CP: "download", CPPaths: []string{"/var/log"}}
	for _, c := range []struct {
		rule   Rule
		upload bool
		path   string
		ok     bool
	}{
		{logs, false, "/var/log", true},
		{logs, false, "/var/log/nginx/", true},
		{logs, false, "//var/log/x", true},
		{logs, true, "/var/log/x", false},
		{logs, false, "/var", false},
		{logs, false, "/var/logs", false},
		{logs, false, "/var/log/../../etc/shadow", false},
		{logs, false, "var/log/x", false},
		{logs, false, "", false},
		{Rule{CPPaths: []string{"/"}}, true, "/etc/x", true},
		{Rule{CP: "upload"}, true, "x", true},
		{Rule{CP: "upload"}, false, "x", false},
		{Rule{CP: "none"}, true, "x", false},
		{Rule{CP: "download"}, false, "/x /etc/shadow", false},
		{Rule{CP: "download"}, false, "$(reboot)", false},
		{Rule{Deny: []string{"rm"}}, false, "`rm`", false},
		{Rule{Mode: "readonly", Allow: []string{"df"}}, false, "/x", false},
		{Rule{Mode: "readonly", CP: "both"}, true, "/x", true},
		{Rule{Mode: "deny"}, false, "/x", false},
		{Rule{MaxHosts: 1}, true, "a b*", true},
	} {
		r := ScopedRule{Rule: c.rule.effective()}
		if why := r.DenyCopy(c.upload, c.path); (why == "") != c.ok {
			t.Errorf("%+v upload=%t %q: %q", c.rule, c.upload, c.path, why)
		}
	}
}
