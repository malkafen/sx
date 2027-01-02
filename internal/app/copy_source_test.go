package app

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestUploadSourceBoundary(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		size int64
		want string
		ok   bool
	}{
		{"empty", "", 0, "commit\n", true},
		{"exact", "abc", 3, "abccommit\n", true},
		{"reported empty", "abc", 0, "", false},
		{"grew", "abc", 2, "ab", false},
		{"shrank", "ab", 3, "ab", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := &uploadSource{data: io.LimitedReader{R: strings.NewReader(tc.data), N: tc.size}}
			commit := strings.NewReader("commit\n")
			result, err := io.ReadAll(io.MultiReader(src, commit))
			if string(result) != tc.want || (err == nil) != tc.ok || err != src.err {
				t.Fatalf("read %q, error %v, source error %v", result, err, src.err)
			}
		})
	}
}

func TestUploadSourceReadError(t *testing.T) {
	failure := errors.New("read error")
	for _, n := range []int64{0, 1} {
		src := &uploadSource{data: io.LimitedReader{R: iotest.ErrReader(failure), N: n}}
		commit := strings.NewReader("commit\n")
		got, err := io.ReadAll(io.MultiReader(src, commit))
		if len(got) != 0 || err != failure || src.err != failure {
			t.Fatalf("read %q, error %v, source error %v", got, err, src.err)
		}
	}
}
