package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPublishLinkedConcurrentChange(t *testing.T) {
	for _, change := range []string{"redirect", "replace", "edit"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "link")
			dst := filepath.Join(dir, "shared")
			tmp := filepath.Join(dir, "tmp")
			other := filepath.Join(dir, "other")
			for file, text := range map[string]string{dst: "initial", tmp: "ours", other: "theirs"} {
				if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(dst, path); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "redirect":
				if err := os.Symlink(other, path+".new"); err != nil {
					t.Fatal(err)
				}
				err = os.Rename(path+".new", path)
			case "replace":
				err = os.Rename(other, dst)
			case "edit":
				err = os.WriteFile(dst, []byte("theirs"), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := publishLinked(path, before, tmp, dst); err == nil {
				t.Fatal("published over concurrent change")
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != "theirs" {
				t.Errorf("link reads %q, %v", b, err)
			}
		})
	}
}
