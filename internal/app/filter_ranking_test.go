package app

import (
	"testing"

	"github.com/malkafen/sx/internal/config"
)

func TestFilterWordRanking(t *testing.T) {
	hosts := []HostView{
		{Host: config.Host{Name: "db-web", Host: "192.0.2.1", Note: "prod"}},
		{Host: config.Host{Name: "web-db", Host: "192.0.2.2", Note: "prod"}},
	}
	for _, tc := range []struct{ query, first, second string }{
		{"'prod db", "db-web", "web-db"},
		{"'prod web", "web-db", "db-web"},
		{"'prod web db", "db-web", "web-db"},
		{"'prod db web", "db-web", "web-db"},
		{"'prod web db web", "web-db", "db-web"},
	} {
		got := Filter(tc.query, hosts)
		if len(got) != 2 {
			t.Fatalf("%q: got %d hosts, want 2", tc.query, len(got))
		}
		if got[0].Name != tc.first || got[1].Name != tc.second {
			t.Errorf("%q: got %s, %s, want %s, %s", tc.query, got[0].Name, got[1].Name, tc.first, tc.second)
		}
	}
}
