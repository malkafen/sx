package config

import (
	"bytes"
	"errors"
	"io"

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
