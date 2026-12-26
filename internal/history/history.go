// Package history records sx connections.
package history

import (
	"bytes"
	"encoding/json"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// Record is one connection. Commands and file paths are not stored.
type Record struct {
	Time       time.Time `json:"time"`
	Host       string    `json:"host"`
	Op         string    `json:"op"` // ssh or scp
	DurationMs int64     `json:"duration_ms"`
	Exit       int       `json:"exit"`
}

// Lock the directory because a rewrite replaces or unlinks the history inode.
func lock(tenant string) (*os.File, error) {
	dir := paths.TenantState(tenant)
	if err := fsutil.EnsureDir(dir); err != nil {
		return nil, err
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Append adds a record to the tenant history (errors are ignored by callers).
func Append(tenant string, r Record) error {
	dir, err := lock(tenant)
	if err != nil {
		return err
	}
	defer dir.Close()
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
	return rewrite(tenant, old, new)
}

// Forget removes the records of host name.
func Forget(tenant, name string) error {
	return rewrite(tenant, name, "")
}

func rewrite(tenant, old, new string) error {
	dir, err := lock(tenant)
	if err != nil {
		return err
	}
	defer dir.Close()
	path := paths.HistoryFile(tenant)
	var b bytes.Buffer
	var encodeErr error
	changed := false
	err = fsutil.ReadJSONL(path, func(line []byte) {
		var r Record
		if json.Unmarshal(line, &r) == nil && r.Host == old {
			changed = true
			if new == "" {
				return
			}
			r.Host = new
			data, err := json.Marshal(r)
			if err != nil {
				encodeErr = err
				return
			}
			line = data
		}
		b.Write(line)
		b.WriteByte('\n')
	})
	if err != nil {
		return err
	}
	if encodeErr != nil {
		return encodeErr
	}
	if !changed {
		return nil
	}
	if b.Len() == 0 {
		err := os.Remove(path)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return fsutil.WriteAtomic(path, b.Bytes(), 0600)
}
