package config

import "gopkg.in/yaml.v3"

type ProviderEdit struct {
	APIKey string
	Enable bool
}

func (e ProviderEdit) Save(name string) error {
	var values []configValue
	if e.APIKey != "" {
		values = append(values, configValue{"api_key", e.APIKey})
	}
	if e.Enable {
		values = append(values, configValue{"enabled", true})
	}
	return editConfigFile(func(root *yaml.Node) (bool, error) {
		return setConfigValues(childMapping(childMapping(root, "providers"), name), values)
	})
}

func (e ProviderEdit) Apply(c *Config, name string) {
	if c.Providers == nil {
		c.Providers = make(map[string]ProviderConfig)
	}
	entry := c.Providers[name]
	entry.FromDefaults = false
	if e.APIKey != "" {
		entry.APIKey, entry.ResolvedAPIKey, entry.ResolvedURL = e.APIKey, "", ""
		entry.credentialsResolved, entry.needsLazyResolution = false, false
	}
	if e.Enable {
		entry.Enabled = new(true)
	}
	c.Providers[name] = entry
}
