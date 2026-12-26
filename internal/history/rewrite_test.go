package history

import (
	"bytes"
	"os"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestIncompleteHistory(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := Append("lab", Record{Host: "web"}); err != nil {
		t.Fatal(err)
	}
	path := paths.HistoryFile("lab")
	line, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Join([][]byte{bytes.TrimSpace(line), bytes.Repeat([]byte(" "), 4<<20), line}, []byte("\n"))
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Rename("lab", "web", "new"); err == nil {
		t.Error("rename ignored read error")
	}
	if err := Forget("lab", "web"); err == nil {
		t.Error("forget ignored read error")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("history changed: %d bytes, %v", len(got), err)
	}
}

func TestHistoryKeepsUnknownLines(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := Append("lab", Record{Host: "web"}); err != nil {
		t.Fatal(err)
	}
	path := paths.HistoryFile("lab")
	line, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const extra = "\ninvalid\n"
	if err := os.WriteFile(path, append(line, extra...), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Rename("lab", "web", "new"); err != nil {
		t.Fatal(err)
	}
	if got := Read("lab"); len(got) != 1 || got[0].Host != "new" {
		t.Fatalf("rename: %v", got)
	}
	if err := Forget("lab", "new"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != extra {
		t.Fatalf("unexpected history %q, %v", got, err)
	}
}
