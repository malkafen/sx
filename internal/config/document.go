package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
	"gopkg.in/yaml.v3"
)

// yaml.Unmarshal stops after one document. Saving that document would
// silently discard everything that follows it.
func decodeDocument(data []byte, dst any) error {
	d := yaml.NewDecoder(bytes.NewReader(data))
	if err := d.Decode(dst); err == io.EOF {
		return nil
	} else if err != nil {
		return err
	}
	var extra yaml.Node
	if err := d.Decode(&extra); err == io.EOF {
		return nil
	} else if err != nil {
		return err
	}
	return errors.New("expected a single YAML document")
}

// A linked FIFO must not hang the TUI before it can report the invalid target.
func readYAML(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() && !st.IsDir() {
		return nil, fmt.Errorf("%s: expected a regular file", path)
	}
	return io.ReadAll(f)
}
