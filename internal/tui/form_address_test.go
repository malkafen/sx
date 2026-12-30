package tui

import (
	"testing"

	"github.com/malkafen/sx/internal/config"
)

func TestFormAddress(t *testing.T) {
	orig := config.Host{Name: "web", Host: "example.com"}
	for _, tc := range []struct {
		address, user, host string
		port                int
	}{
		{"192.0.2.1", "user", "192.0.2.1", 2222},
		{"2001:db8::1", "user", "2001:db8::1", 2222},
		{"deploy@192.0.2.1", "deploy", "192.0.2.1", 2222},
		{"[2001:db8::1]:22", "user", "2001:db8::1", 22},
		{"deploy@[2001:db8::1]:2200", "deploy", "2001:db8::1", 2200},
	} {
		f := hostFormWithConfig("edit", "lab", orig.Name, orig, nil)
		f.in[fAddress].SetValue(tc.address)
		f.in[fUser].SetValue("user")
		f.in[fPort].SetValue("2222")
		h, field, err := f.host()
		if err != nil || field != -1 || h.User != tc.user || h.Host != tc.host || h.Port != tc.port {
			t.Errorf("%q: got %q %q %d, field %d, %v", tc.address, h.User, h.Host, h.Port, field, err)
		}
	}
}

func TestFormAddressErrors(t *testing.T) {
	f := hostFormWithConfig("add", "lab", "", config.Host{}, nil)
	f.in[fAddress].SetValue("deploy@example.com:0")
	f.in[fPort].SetValue("65536")
	if _, field, err := f.host(); field != fPort || err == nil || err.Error() != "port must be 1-65535" {
		t.Fatalf("port: field %d, %v", field, err)
	}
	f.in[fPort].SetValue("22")
	if _, field, err := f.host(); field != fAddress || err == nil || err.Error() != `invalid port in "example.com:0"` {
		t.Fatalf("address: field %d, %v", field, err)
	}
}
