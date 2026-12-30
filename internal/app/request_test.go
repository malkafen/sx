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
		parts, err := r.SplitLine(strings.Fields(tc.line))
		if err == nil || err.Error() != tc.wantErr || r.Preset != tc.wantPreset {
			t.Errorf("%q: preset %q, error %v", tc.line, r.Preset, err)
		}
		if parts.Name != "" || parts.Groups != nil || parts.Rest != nil {
			t.Errorf("%q: partial result %q, %q, %q", tc.line, parts.Name, parts.Groups, parts.Rest)
		}
	}
}

func TestSplitLineLastName(t *testing.T) {
	args := strings.Fields("-nfirst -J @gate @vpn +web -n second -- echo -n @direct +db")
	var r Request
	parts, err := r.SplitLine(args)
	if err != nil || r.Preset != "vpn" || parts.Name != "second" || !slices.Equal(parts.Groups, []string{"web"}) {
		t.Fatalf("preset %q, name %q, groups %q, error %v", r.Preset, parts.Name, parts.Groups, err)
	}
	if want := strings.Fields("-J @gate -- echo -n @direct +db"); !slices.Equal(parts.Rest, want) {
		t.Fatalf("SSH arguments %q, want %q", parts.Rest, want)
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
