package config

import (
	"cmp"
	"fmt"
	"maps"

	"gopkg.in/yaml.v3"
)

const ClaudeTokenEnv = "CLAUDE_CODE_OAUTH_TOKEN"

type ProviderEdit struct {
	Type        ProviderType
	Account     string
	Model       string
	APIKey      string
	Token       string
	Enabled     *bool
	DisplayName *string
}

type ApplyChange func(*Config)

// Refuse writes that would replace an alias or change a shared value in
// another provider. Unrelated entries can still use anchors and aliases.
func editProviderFile(name string, edit func(providers *yaml.Node) (bool, error)) error {
	return editConfigFile(func(root *yaml.Node) (bool, error) {
		providers, err := lookupOptionalMapping(root, "providers", true)
		if err != nil || guardMappingNode(root, true) != nil {
			return false, fmt.Errorf("providers can only be edited in the config file")
		}
		entry, err := lookupOptionalMapping(providers, name, true)
		if err != nil || guardSubtreeNoAnchorsOrAliases(entry) != nil {
			return false, fmt.Errorf("%s can only be edited in the config file", name)
		}
		return edit(childMapping(root, "providers"))
	})
}

func EditProvider(name string, e ProviderEdit) (ApplyChange, error) {
	err := editProviderFile(name, func(providers *yaml.Node) (bool, error) {
		entry := childMapping(providers, name)
		var values []configValue
		for _, v := range []configValue{{"type", string(e.Type)}, {"account", e.Account}, {"model", e.Model}, {"api_key", e.APIKey}, {"env." + ClaudeTokenEnv, e.Token}} {
			if v.value != "" {
				values = append(values, v)
			}
		}
		if e.Enabled != nil {
			values = append(values, configValue{"enabled", *e.Enabled})
		}
		cleared := false
		if e.DisplayName != nil {
			if *e.DisplayName == "" {
				cleared = deleteMappingKey(entry, "display_name")
			} else {
				values = append(values, configValue{"display_name", *e.DisplayName})
			}
		}
		changed, err := setConfigValues(entry, values)
		return changed || cleared, err
	})
	return func(c *Config) { c.setProvider(name, e.apply(c.Providers[name])) }, err
}

func (e ProviderEdit) apply(entry ProviderConfig) ProviderConfig {
	entry.FromDefaults = false
	entry.Type = cmp.Or(e.Type, entry.Type)
	entry.Account = cmp.Or(e.Account, entry.Account)
	entry.Model = cmp.Or(e.Model, entry.Model)
	entry.Enabled = cmp.Or(e.Enabled, entry.Enabled)
	if e.DisplayName != nil {
		entry.DisplayName = *e.DisplayName
	}
	if e.APIKey != "" {
		entry.setAPIKey(e.APIKey)
	}
	if e.Token != "" {
		entry.setClaudeToken(e.Token)
	}
	return entry
}

func RemoveProvider(name string) (ApplyChange, error) {
	_, builtin := BuiltinProvider(name)
	deleted := false
	err := editProviderFile(name, func(providers *yaml.Node) (bool, error) {
		entry := childMapping(providers, name)
		deleteMappingKey(entry, "api_key")
		deleteMappingKey(entry, "display_name")
		if env := lookupMapping(entry, "env"); env != nil {
			deleteMappingKey(env, ClaudeTokenEnv)
			if len(env.Content) == 0 {
				deleteMappingKey(entry, "env")
			}
		}
		if deleted = !builtin || onlyEnables(entry); deleted {
			deleteMappingKey(providers, name)
		}
		return true, nil
	})
	return func(c *Config) {
		if !builtin {
			delete(c.Providers, name)
			return
		}
		entry := c.Providers[name]
		entry.FromDefaults = deleted
		if deleted {
			entry.Enabled = nil
		}
		entry.DisplayName = ""
		entry.setAPIKey("")
		entry.setClaudeToken("")
		c.setProvider(name, entry)
	}, err
}

func onlyEnables(entry *yaml.Node) bool {
	for i := 0; i < len(entry.Content); i += 2 {
		if entry.Content[i].Value != "enabled" {
			return false
		}
	}
	return true
}

func (c *Config) setProvider(name string, entry ProviderConfig) {
	if c.Providers == nil {
		c.Providers = make(map[string]ProviderConfig)
	}
	c.Providers[name] = entry
}

func (cfg *ProviderConfig) setAPIKey(key string) {
	cfg.APIKey, cfg.ResolvedAPIKey, cfg.ResolvedURL = key, "", ""
	cfg.credentialsResolved, cfg.needsLazyResolution = false, false
}

func (cfg *ProviderConfig) setClaudeToken(token string) {
	cfg.Env = maps.Clone(cfg.Env)
	delete(cfg.Env, ClaudeTokenEnv)
	if token != "" {
		if cfg.Env == nil {
			cfg.Env = make(map[string]string)
		}
		cfg.Env[ClaudeTokenEnv] = token
	}
	cfg.credentialsResolved, cfg.needsLazyResolution = false, false
}
