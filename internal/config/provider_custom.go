package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/term-llm/term-llm/internal/providerspec"
	"gopkg.in/yaml.v3"
)

func AddCustomProvider(name, source string) (ApplyChange, error) {
	if name == "" {
		return nil, errors.New("a name is required")
	}
	if err := ValidateAccountName(name); err != nil {
		return nil, err
	}
	return saveCustomProvider(name, source, func(saved, entry *yaml.Node) (*yaml.Node, error) {
		if saved != nil {
			return nil, fmt.Errorf("%s is already in the config file", name)
		}
		return entry, nil
	})
}

var ErrProviderConflict = errors.New("provider changed; reopen the editor before saving")

func EditCustomProvider(name, displayName, source, revision string) (ApplyChange, error) {
	return saveCustomProvider(name, source, func(saved, entry *yaml.Node) (*yaml.Node, error) {
		if saved == nil {
			return nil, fmt.Errorf("%s can only be edited in the config file", name)
		}
		current, err := providerRevision(saved)
		if err != nil {
			return nil, err
		}
		if revision != current {
			return nil, ErrProviderConflict
		}
		merged := mergeSaved(saved, entry)
		deleteMappingKey(merged, "display_name")
		if displayName == "" {
			return merged, nil
		}
		return merged, setConfigValue(merged, "display_name", displayName)
	})
}

func saveCustomProvider(name, source string, merge func(saved, entry *yaml.Node) (*yaml.Node, error)) (ApplyChange, error) {
	entry, err := jsonMapping(source)
	if err != nil {
		return nil, err
	}
	dropEmptyValues(entry)
	if err := checkProviderFields("providers.custom", entry); err != nil {
		return nil, err
	}
	var pc ProviderConfig
	err = editProviderFile(name, func(providers *yaml.Node) (bool, error) {
		i := mappingValueIndex(providers, name)
		var saved *yaml.Node
		if i >= 0 {
			saved = providers.Content[i]
		}
		merged, err := merge(saved, entry)
		if err != nil {
			return false, err
		}
		if pc, err = checkCustomProvider(name, merged); err != nil {
			return false, err
		}
		if i >= 0 {
			providers.Content[i] = merged
			return true, nil
		}
		*childMapping(providers, name) = *merged
		return true, nil
	})
	return func(c *Config) { c.setProvider(name, pc) }, err
}

func checkCustomProvider(name string, entry *yaml.Node) (ProviderConfig, error) {
	root := &yaml.Node{Kind: yaml.MappingNode}
	*childMapping(childMapping(root, "providers"), name) = *entry
	data, err := yaml.Marshal(root)
	if err != nil {
		return ProviderConfig{}, fmt.Errorf("encode provider: %w", err)
	}
	cfg, err := LoadSetupSnapshot("provider", data)
	if err != nil {
		return ProviderConfig{}, err
	}
	pc := cfg.Providers[strings.ToLower(name)]
	if err := ValidateProviderCompatibility(name, &pc); err != nil {
		return ProviderConfig{}, err
	}
	kind := InferProviderType(name, pc.Type)
	if _, ok := providerspec.ByType(kind); !ok {
		return ProviderConfig{}, fmt.Errorf("unknown type %q", kind)
	}
	if (kind == ProviderTypeOpenAICompat || kind == ProviderTypeVLLM) && !pc.HasEndpoint() {
		return ProviderConfig{}, errors.New("base_url or url is required")
	}
	return pc, nil
}

func (cfg ProviderConfig) HasEndpoint() bool { return cfg.URL != "" || cfg.BaseURL != "" }

func jsonMapping(source string) (*yaml.Node, error) {
	var indented bytes.Buffer
	if err := json.Indent(&indented, []byte(source), "", "  "); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(indented.Bytes(), &doc); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the config must be a JSON object")
	}
	plainStyle(doc.Content[0])
	return doc.Content[0], nil
}

func plainStyle(node *yaml.Node) {
	node.Style = 0
	for _, child := range node.Content {
		plainStyle(child)
	}
}

func dropEmptyValues(mapping *yaml.Node) {
	var kept []*yaml.Node
	for i := 0; i < len(mapping.Content); i += 2 {
		if value := mapping.Content[i+1]; value.Kind != yaml.ScalarNode || value.Value != "" {
			kept = append(kept, mapping.Content[i], value)
		}
	}
	mapping.Content = kept
}

func checkProviderFields(prefix string, mapping *yaml.Node) error {
	for i := 0; i < len(mapping.Content); i += 2 {
		field, value := mapping.Content[i].Value, mapping.Content[i+1]
		path := prefix + "." + strings.ToLower(field)
		if !IsKnownKey(path) {
			return fmt.Errorf("unknown field %q", field)
		}
		if strings.HasSuffix(path, ".proxy") {
			return errors.New("proxy can only be set in the config file")
		}
		if value.Kind == yaml.MappingNode {
			if err := checkProviderFields(path, value); err != nil {
				return err
			}
		}
	}
	return nil
}
