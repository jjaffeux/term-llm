package providers

import (
	"maps"

	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/proxyclient"
)

func ReadyForChat(cfg *config.Config, signedIn func(string) bool) []Info {
	var ready []Info
	for _, p := range BuildListWith(cfg, signedIn) {
		if p.Configured && (cfg == nil || !p.IsBuiltin || p.Name == cfg.DefaultProvider || hasEndpoint(cfg.Providers[p.Name]) || Ready(cfg, p.Name, signedIn)) {
			ready = append(ready, p)
		}
	}
	return ready
}

func Ready(cfg *config.Config, name string, signedIn func(string) bool) bool {
	entry := cfg.Providers[name]
	if Proxied(entry) {
		return true
	}
	if spec, ok := config.BuiltinProvider(name); ok && SignsIn(spec) {
		return signedIn(name)
	}
	if !TakesKey(name, entry) {
		return cfg.ProviderDeclared(name)
	}
	if entry.ResolvedAPIKey != "" || config.Cred(entry.APIKey).Configured() {
		return true
	}
	entry.Env = maps.Clone(entry.Env)
	return entry.ResolveCredentials(name) != nil || entry.ResolvedAPIKey != ""
}

func TakesKey(name string, entry config.ProviderConfig) bool {
	providerType := config.InferProviderType(name, entry.Type)
	spec, ok := config.BuiltinProviderOfType(providerType)
	return !Proxied(entry) && (!ok || spec.RequiresAPIKey() || providerType == config.ProviderTypeVLLM)
}

func SignsIn(spec config.ProviderSpec) bool {
	return spec.Availability != "" && spec.Setup != ""
}

func Proxied(entry config.ProviderConfig) bool {
	_, ok := proxyclient.Lookup(entry.BaseURL)
	return ok || entry.ProxyBinding != ""
}

func hasEndpoint(entry config.ProviderConfig) bool {
	return entry.URL != "" || entry.BaseURL != ""
}
