package tui

import (
	"maps"
	"testing"

	"github.com/malkafen/sx/internal/config"
)

func TestHostFormPreservesOptions(t *testing.T) {
	setup(t, "lab")
	for _, value := range []string{"LC_DEMO=red;ServerAliveInterval=7", "LC_DEMO=a;b;c", " A=one; B=two ", "A=back\\slash;B=two", "A=one"} {
		opts := map[string]string{"SetEnv": value, "ForwardAgent": "no"}
		h := config.Host{Name: "web", Host: "example.com", Options: opts}
		f := newHostForm("edit", "lab", h.Name, h)
		f.in[fNote].SetValue("edited")
		got, _, err := f.host()
		if err != nil || !maps.Equal(got.Options, opts) {
			t.Errorf("value %q: got %v, %v", value, got.Options, err)
		}
	}
}

func TestQuotedOptions(t *testing.T) {
	got, err := parseOptions(`SetEnv="NAME=red;blue"; Compression yes; ServerAliveCountMax=3`)
	if err != nil || !maps.Equal(got, map[string]string{"SetEnv": "NAME=red;blue", "Compression": "yes", "ServerAliveCountMax": "3"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	for _, bad := range []string{`SetEnv="A=x;Compression=no`, `SetEnv=""`, `SetEnv="A=x"extra`} {
		if _, err := parseOptions(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestHostFormRejectsDuplicateOptions(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	defer m.shutdown()
	for _, key := range []string{"LocalForward", "localforward"} {
		f := newHostForm("add", "lab", "", config.Host{Name: "web", Host: "web.example.com"})
		f.in[fOptions].SetValue("LocalForward=8080 127.0.0.1:80; " + key + "=8081 127.0.0.1:81")
		m.ov = f
		f.save(m)
		if m.ov != f || f.err != "duplicate SSH option LocalForward" || !f.in[fOptions].Focused() {
			t.Errorf("duplicate %s not flagged in the options field: %q", key, f.err)
		}
		if hostsOf(t, "lab").Find("web") != nil {
			t.Fatal("saved a host with incomplete forwarding options")
		}
	}
}
