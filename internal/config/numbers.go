package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

type inventoryInteger struct{}

func (*inventoryInteger) UnmarshalYAML(n *yaml.Node) error {
	if n.ShortTag() == "!!float" {
		return fmt.Errorf("line %d: expected an integer, got %q", n.Line, n.Value)
	}
	return nil
}

// yaml.v3 silently truncates floats decoded into int fields. Decode just
// those fields again with their tags, including aliases and merge keys.
func decodeHosts(data []byte, f *HostsFile) error {
	var doc yaml.Node
	if err := decodeDocument(data, &doc); err != nil {
		return err
	}
	if err := doc.Decode(f); err != nil {
		return err
	}
	type connection struct{ Port inventoryInteger }
	var numbers struct {
		Version  inventoryInteger
		Defaults connection
		Presets  map[string]connection
		Hosts    []connection
	}
	return doc.Decode(&numbers)
}
