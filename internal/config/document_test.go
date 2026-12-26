package config

import (
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestRejectExtraYAMLDocument(t *testing.T) {
	configHome(t)
	for _, extra := range []string{"---\ncurrent: [\n", "---\ncurrent: other\n", "---\n"} {
		global := "current: lab\n" + extra
		writeFile(t, paths.GlobalConfig(), global)
		if tenant, err := RecordedTenant(); tenant != "" || err == nil {
			t.Errorf("RecordedTenant with %q = %q, %v", extra, tenant, err)
		}
		if err := SetCurrentTenant("web"); err == nil {
			t.Errorf("saved config with %q", extra)
		}
		checkFile(t, paths.GlobalConfig(), global)
		writeFile(t, paths.HostsFile("lab"), "hosts: []\n"+extra)
		if f, err := LoadHosts("lab"); f != nil || err == nil {
			t.Errorf("LoadHosts with %q = %v, %v", extra, f, err)
		}
	}
}

func TestEmptyAndSingleYAMLDocument(t *testing.T) {
	configHome(t)
	for _, data := range []string{"", "# comment\n", "---\n{}\n...\n# end\n"} {
		writeFile(t, paths.GlobalConfig(), data)
		if tenant, err := RecordedTenant(); tenant != DefaultTenant || err != nil {
			t.Errorf("RecordedTenant with %q = %q, %v", data, tenant, err)
		}
		writeFile(t, paths.HostsFile("lab"), data)
		if f, err := LoadHosts("lab"); f == nil || err != nil {
			t.Errorf("LoadHosts with %q = %v, %v", data, f, err)
		}
	}
}
