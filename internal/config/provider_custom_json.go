package config

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"

	"gopkg.in/yaml.v3"
)

func CustomProviderConfig(name string) (string, error) {
	configEditMu.RLock()
	defer configEditMu.RUnlock()
	path, err := FindConfigFile()
	if err != nil || path == "" {
		return "", err
	}
	doc, err := readConfigDocument(path)
	if err != nil {
		return "", err
	}
	providers := lookupMapping(doc.Content[0], "providers")
	if providers == nil {
		return "", nil
	}
	i := mappingValueIndex(providers, name)
	if i < 0 || providers.Content[i].Kind != yaml.MappingNode || sharesNodes(providers.Content[i]) {
		return "", nil
	}
	var out bytes.Buffer
	if err := writeProviderJSON(&out, withoutDisplayName(providers.Content[i]), ""); err != nil {
		return "", err
	}
	return out.String(), nil
}

func withoutDisplayName(entry *yaml.Node) *yaml.Node {
	shown := *entry
	shown.Content = slices.Clone(entry.Content)
	deleteMappingKey(&shown, "display_name")
	return &shown
}

func sharesNodes(node *yaml.Node) bool {
	return node.Kind == yaml.AliasNode || node.Anchor != "" || slices.ContainsFunc(node.Content, sharesNodes)
}

func writeProviderJSON(out *bytes.Buffer, node *yaml.Node, indent string) error {
	inner := indent + "  "
	switch node.Kind {
	case yaml.MappingNode:
		separator := "{\n"
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i].Value
			out.WriteString(separator + inner)
			if err := writeJSONValue(out, key); err != nil {
				return err
			}
			out.WriteString(": ")
			if err := writeProviderJSON(out, node.Content[i+1], inner); err != nil {
				return err
			}
			separator = ",\n"
		}
		if separator == "{\n" {
			out.WriteString("{}")
			return nil
		}
		out.WriteString("\n" + indent + "}")
		return nil
	case yaml.SequenceNode:
		nested := slices.ContainsFunc(node.Content, func(item *yaml.Node) bool { return item.Kind != yaml.ScalarNode })
		out.WriteString("[")
		for i, item := range node.Content {
			switch {
			case nested && i > 0:
				out.WriteString(",\n" + inner)
			case nested:
				out.WriteString("\n" + inner)
			case i > 0:
				out.WriteString(", ")
			}
			if err := writeProviderJSON(out, item, inner); err != nil {
				return err
			}
		}
		if nested {
			out.WriteString("\n" + indent)
		}
		out.WriteString("]")
		return nil
	}
	if node.ShortTag() == "!!timestamp" {
		return writeJSONValue(out, node.Value)
	}
	var value any
	if err := node.Decode(&value); err != nil {
		return err
	}
	return writeJSONValue(out, value)
}

func writeJSONValue(out *bytes.Buffer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return err
	}
	out.Truncate(out.Len() - 1)
	return nil
}

func mergeSaved(saved, edited *yaml.Node) *yaml.Node {
	if edited.Kind != yaml.MappingNode {
		if saved != nil && sameValue(saved, edited) {
			return saved
		}
		if saved != nil {
			edited.LineComment = saved.LineComment
		}
		return edited
	}
	merged := *edited
	if saved != nil && saved.Kind == yaml.MappingNode {
		merged = *saved
	} else {
		saved = nil
	}
	merged.Content = nil
	for i := 0; i < len(edited.Content); i += 2 {
		key, before := edited.Content[i], (*yaml.Node)(nil)
		if saved != nil {
			if at := mappingValueIndex(saved, key.Value); at >= 0 {
				key, before = saved.Content[at-1], saved.Content[at]
			}
		}
		merged.Content = append(merged.Content, key, mergeSaved(before, edited.Content[i+1]))
	}
	return &merged
}

func sameValue(a, b *yaml.Node) bool {
	var x, y any
	return a.Decode(&x) == nil && b.Decode(&y) == nil && reflect.DeepEqual(x, y)
}
