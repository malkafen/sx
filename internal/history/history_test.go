package history

import (
	"testing"
	"time"
)

func TestFrecency(t *testing.T) {
	now := time.Now()
	recs := []Record{
		{Time: now.Add(-40 * 24 * time.Hour), Host: "old"},
		{Time: now.Add(-40 * 24 * time.Hour), Host: "old"},
		{Time: now.Add(-time.Minute), Host: "fresh"},
	}
	s := Frecency(recs, now)
	if s["fresh"] <= s["old"] {
		t.Fatalf("recent use must win: %v", s)
	}
	if !Last(recs)["fresh"].Equal(now.Add(-time.Minute)) {
		t.Fatal("last")
	}
}
