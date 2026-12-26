package app

import (
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestHistoryWarningAfterEdit(t *testing.T) {
	setup(t)
	if err := AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.HistoryFile("lab"), 0700); err != nil {
		t.Fatal(err)
	}
	err := RemoveHost("lab", "web")
	if !IsWarning(err) || !strings.Contains(err.Error(), "history.jsonl") || hosts(t).Find("web") != nil {
		t.Fatalf("delete: %v", err)
	}
}
