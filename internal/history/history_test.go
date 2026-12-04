package history

import (
	"testing"
	"time"
)

func TestLast(t *testing.T) {
	now := time.Now()
	recs := []Record{
		{Time: now.Add(-40 * 24 * time.Hour), Host: "fresh"},
		{Time: now.Add(-time.Minute), Host: "fresh"},
		{Time: now.Add(-time.Hour), Host: "fresh"},
	}
	if !Last(recs)["fresh"].Equal(now.Add(-time.Minute)) {
		t.Fatal("last")
	}
}
