// Package history records sx connections and computes frecency.
package history

import (
	"bytes"
	"encoding/json"
	"os"
	"time"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// Record is one connection. Commands and file paths are not stored.
type Record struct {
	Time       time.Time `json:"time"`
	Host       string    `json:"host"`
	Op         string    `json:"op"` // ssh
	DurationMs int64     `json:"duration_ms"`
	Exit       int       `json:"exit"`
}

// Append adds a record to the tenant history (errors are ignored by callers).
func Append(tenant string, r Record) error {
	if r.Time.IsZero() {
		r.Time = time.Now()
	}
	return fsutil.AppendJSONL(paths.HistoryFile(tenant), r)
}

// Read returns all records.
func Read(tenant string) []Record {
	var out []Record
	_ = fsutil.ReadJSONL(paths.HistoryFile(tenant), func(b []byte) {
		var r Record
		if json.Unmarshal(b, &r) == nil {
			out = append(out, r)
		}
	})
	return out
}

// Last returns the last connection time per host.
func Last(recs []Record) map[string]time.Time {
	m := map[string]time.Time{}
	for _, r := range recs {
		if r.Time.After(m[r.Host]) {
			m[r.Host] = r.Time
		}
	}
	return m
}

// Rename moves the records of host old to host new.
func Rename(tenant, old, new string) error {
	recs := Read(tenant)
	changed := false
	var b bytes.Buffer
	for _, r := range recs {
		if r.Host == old {
			r.Host = new
			changed = true
		}
		line, err := json.Marshal(r)
		if err != nil {
			return err
		}
		b.Write(append(line, '\n'))
	}
	if !changed {
		return nil
	}
	return fsutil.WriteAtomic(paths.HistoryFile(tenant), b.Bytes(), 0o600)
}

// Forget removes the records of host name.
func Forget(tenant, name string) error {
	recs := Read(tenant)
	var b bytes.Buffer
	n := 0
	for _, r := range recs {
		if r.Host == name {
			n++
			continue
		}
		line, _ := json.Marshal(r)
		b.Write(append(line, '\n'))
	}
	if n == 0 {
		return nil
	}
	if b.Len() == 0 {
		err := os.Remove(paths.HistoryFile(tenant))
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return fsutil.WriteAtomic(paths.HistoryFile(tenant), b.Bytes(), 0o600)
}
