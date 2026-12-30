package app

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestSplitLineErrorState(t *testing.T) {
	for _, tc := range []struct{ preset, line, wantPreset, wantErr string }{
		{"", "@vpn -nweb +prod -p 22 @other", "vpn", "use one @preset"},
		{"", "@vpn -nweb +prod -p 22 -n", "vpn", "-n needs a name"},
		{"", "@vpn -nweb +prod -p 22 -n .bad", "vpn", `invalid host name ".bad": use [A-Za-z0-9._-], must not start with '.'`},
		{"", "@vpn -nweb +prod -p 22 +a/b", "vpn", `invalid group "a/b": use [A-Za-z0-9_.-], up to 32 chars`},
		{"direct", "-nweb +prod -p 22 @vpn", "direct", "use one @preset"},
	} {
		r := Request{Preset: tc.preset}
		name, groups, rest, err := r.SplitLine(strings.Fields(tc.line))
		if err == nil || err.Error() != tc.wantErr || r.Preset != tc.wantPreset {
			t.Errorf("%q: preset %q, error %v", tc.line, r.Preset, err)
		}
		if name != "" || groups != nil || rest != nil {
			t.Errorf("%q: partial result %q, %q, %q", tc.line, name, groups, rest)
		}
	}
}

func TestSplitLineLastName(t *testing.T) {
	args := strings.Fields("-nfirst -J @gate @vpn +web -n second -- echo -n @direct +db")
	var r Request
	name, groups, rest, err := r.SplitLine(args)
	if err != nil || r.Preset != "vpn" || name != "second" || !slices.Equal(groups, []string{"web"}) {
		t.Fatalf("preset %q, name %q, groups %q, error %v", r.Preset, name, groups, err)
	}
	if want := strings.Fields("-J @gate -- echo -n @direct +db"); !slices.Equal(rest, want) {
		t.Fatalf("SSH arguments %q, want %q", rest, want)
	}
}

func TestDraftHostLineErrorBeforeInventory(t *testing.T) {
	setup(t)
	if err := os.WriteFile(paths.HostsFile("lab"), []byte("hosts: ["), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := DraftHost("lab", "example.com", []string{"@vpn", "@other"})
	if err == nil || err.Error() != "use one @preset" {
		t.Fatalf("draft error: %v", err)
	}
}
