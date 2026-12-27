package release

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestPendingReleaseNotes(t *testing.T) {
	data, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	if !hasPendingNotes(t, string(data)) {
		return
	}
	cmd := exec.Command("./scripts/changelog-notes.sh", "Unreleased")
	cmd.Dir = "../.."
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("extract notes: %v: %s", err, out)
	}
	if note := duplicateNote(string(out)); note != "" {
		t.Errorf("duplicate release note: %s", note)
	}
}

func hasPendingNotes(t *testing.T, changelog string) bool {
	t.Helper()
	lines := strings.Split(changelog, "\n")
	start := slices.Index(lines, "## [Unreleased]")
	if start < 0 {
		t.Fatal("missing Unreleased heading")
	}
	for _, line := range lines[start+1:] {
		if strings.HasPrefix(line, "## ") {
			break
		}
		if strings.TrimSpace(line) != "" {
			return true
		}
	}
	return false
}

func duplicateNote(text string) string {
	seen := map[string]bool{}
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(lines[i], "- ") {
			continue
		}
		note := strings.TrimSpace(lines[i])
		for i+1 < len(lines) && continuesNote(lines[i+1]) {
			i++
			note += " " + strings.TrimSpace(lines[i])
		}
		if seen[note] {
			return note
		}
		seen[note] = true
	}
	return ""
}

func continuesNote(line string) bool {
	return strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "- ") && !strings.HasPrefix(line, "#")
}

func TestEmptyPendingNotes(t *testing.T) {
	for _, gap := range []string{"", "\n"} {
		if hasPendingNotes(t, "## [Unreleased]\n"+gap+"## [0.49.0]\n- Previous note.") {
			t.Error("included notes from the previous release")
		}
	}
}

func TestWrappedNotes(t *testing.T) {
	const first = "- Fix a problem\n  with tabs.\n"
	if note := duplicateNote(first + "- Fix a problem\n  with panes."); note != "" {
		t.Errorf("distinct notes marked as duplicates: %s", note)
	}
	if note := duplicateNote(first + "- Fix a problem with\ntabs."); note != "- Fix a problem with tabs." {
		t.Errorf("missed wrapped duplicate: %q", note)
	}
}
