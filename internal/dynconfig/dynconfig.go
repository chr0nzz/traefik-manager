package dynconfig

import (
	"errors"
	"log"
	"os"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

var protoSections = []struct {
	proto    string
	sections []string
}{
	{"http", []string{"routers", "services", "middlewares", "serversTransports"}},
	{"tcp", []string{"routers", "services", "middlewares", "serversTransports"}},
	{"udp", []string{"routers", "services"}},
	{"tls", []string{"options", "stores"}},
}

func isNull(n *yaml.Node) bool {
	return n != nil && n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

func Load(path string) (*yamlrt.Doc, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Empty(), nil
	}
	if err != nil {
		return nil, err
	}
	d, err := yamlrt.Parse(raw)
	if err != nil {
		return nil, err
	}
	if d.Root == nil || d.Root.Kind != yaml.MappingNode || len(d.Root.Content) == 0 {
		return Empty(), nil
	}
	Normalize(d)
	return d, nil
}

func Empty() *yamlrt.Doc {
	d, _ := yamlrt.Parse([]byte("{}\n"))
	return d
}

func Normalize(d *yamlrt.Doc) {
	for _, ps := range protoSections {
		block := yamlrt.Lookup(d.Root, ps.proto)
		if block == nil {
			continue
		}
		if isNull(block) {
			d.Set(d.Root, ps.proto, yamlrt.Map{})
			continue
		}
		if block.Kind != yaml.MappingNode {
			continue
		}
		for _, s := range ps.sections {
			if isNull(yamlrt.Lookup(block, s)) {
				d.Set(block, s, yamlrt.Map{})
			}
		}
	}
}

func falsy(n *yaml.Node) bool {
	if n == nil {
		return true
	}
	switch n.Kind {
	case yaml.MappingNode, yaml.SequenceNode:
		return len(n.Content) == 0
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!null":
			return true
		case "!!str":
			return n.Value == ""
		case "!!bool":
			return n.Value == "false" || n.Value == "False" || n.Value == "FALSE"
		case "!!int":
			return n.Value == "0"
		}
	}
	return false
}

func StripEmpty(d *yamlrt.Doc) {
	for _, proto := range []string{"http", "tcp", "udp"} {
		block := yamlrt.Lookup(d.Root, proto)
		if block == nil {
			continue
		}
		for _, s := range []string{"routers", "services", "middlewares", "serversTransports"} {
			if v := yamlrt.Lookup(block, s); v != nil && falsy(v) {
				d.Delete(block, s)
			}
		}
		if falsy(block) {
			d.Delete(d.Root, proto)
		}
	}
	tls := yamlrt.Lookup(d.Root, "tls")
	if tls != nil && tls.Kind == yaml.MappingNode {
		for _, s := range []string{"options", "certificates", "stores"} {
			if v := yamlrt.Lookup(tls, s); v != nil && falsy(v) {
				d.Delete(tls, s)
			}
		}
		if falsy(tls) {
			d.Delete(d.Root, "tls")
		}
	}
}

func Save(path string, d *yamlrt.Doc, logger *log.Logger) error {
	templates := map[string]string{}
	if raw, err := os.ReadFile(path); err == nil {
		_, templates = yamlrt.SanitizeTemplates(string(raw))
	}
	data, err := d.BytesWith(templates)
	if err != nil {
		return err
	}
	if err := fileio.WriteAtomic(path, data, fileio.Options{Logger: logger}); err != nil {
		return err
	}
	if logger != nil {
		logger.Printf("Configuration saved: %s", path)
	}
	return nil
}
