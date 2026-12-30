package providersettings

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/term-llm/term-llm/internal/app/clilogin"
	"github.com/term-llm/term-llm/internal/app/providers"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm"
)

const (
	replacedByGrokBin = "cursor-bin"
	customType        = "custom"
)

type Provider struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name,omitempty"`
	Type        string `json:"type"`
	APIKey      bool   `json:"api_key"`
	Configured  bool   `json:"configured"`
	SignIn      bool   `json:"sign_in"`
	SignOut     bool   `json:"sign_out"`
	SharedLogin string `json:"shared_login,omitempty"`
	Removable   bool   `json:"removable"`
	Custom      bool   `json:"custom"`
	SignInURL   string `json:"sign_in_url,omitempty"`
	SignInCode  string `json:"sign_in_code,omitempty"`
	SignInReply bool   `json:"sign_in_reply"`
	Error       string `json:"error,omitempty"`

	keepsEntry bool
}

func (p Provider) name() string { return cmp.Or(p.DisplayName, p.ID) }

type Choice struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Ready      bool   `json:"ready"`
	Custom     bool   `json:"custom"`
	APIKey     bool   `json:"api_key"`
	SignIn     bool   `json:"sign_in"`
	InstallURL string `json:"install_url,omitempty"`
}

func Added(cfg *config.Config) []Provider {
	listed := []Provider{}
	for _, spec := range config.BuiltinProviders() {
		if unavailable(cfg, spec.Name) || !offered(spec) && !cfg.ProviderDeclared(spec.Name) || !ready(cfg, spec) {
			continue
		}
		p := describe(cfg, spec.Name, spec.Type, signsInHere(spec))
		_, device := deviceLogins[spec.Name]
		p.Configured, p.keepsEntry = true, device || p.APIKey && cfg.Providers[spec.Name].APIKey != ""
		listed = append(listed, p)
	}
	for name, entry := range cfg.Providers {
		if _, builtin := config.BuiltinProvider(name); builtin || !cfg.ProviderDeclared(name) || unavailable(cfg, name) {
			continue
		}
		kind := config.InferProviderType(name, entry.Type)
		p := describe(cfg, name, kind, entry.Account != "" || clilogin.Supports(string(entry.Type)))
		p.Configured = providers.Ready(cfg, name, signedIn(cfg)) || entry.HasEndpoint()
		if !p.SignIn && p.Removable && entry.Proxy == nil && (entry.HasEndpoint() || !offeredType(kind)) {
			source, err := config.CustomProviderConfig(name)
			p.Custom = err == nil && source != ""
		}
		listed = append(listed, p)
	}
	slices.SortFunc(listed, func(a, b Provider) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.name()), strings.ToLower(b.name())), cmp.Compare(a.ID, b.ID))
	})
	return listed
}

func describe(cfg *config.Config, id string, kind config.ProviderType, signIn bool) Provider {
	entry := cfg.Providers[id]
	own := !providers.Proxied(entry)
	signOut := signIn && own && signsOutHere(string(kind))
	var shared string
	if clilogin.Supports(string(kind)) && !hasOwnToken(entry) {
		signOut = signOut && len(entry.Env) == 0
		if spec, ok := config.BuiltinProviderOfType(kind); ok && signOut {
			shared = spec.Command
		}
	}
	return Provider{
		ID: id, DisplayName: entry.DisplayName, Type: string(kind),
		APIKey: providers.TakesKey(id, entry), SignIn: signIn && own, SignOut: signOut, SharedLogin: shared, Removable: own,
	}
}

func unavailable(cfg *config.Config, name string) bool {
	return cfg.ProviderDisabled(name) || cfg.ProviderProxyUnavailable(name)
}

func Choices(cfg *config.Config) []Choice {
	choices := []Choice{}
	for _, spec := range config.BuiltinProviders() {
		entry := cfg.Providers[spec.Name]
		if !offered(spec) || cfg.ProviderProxyUnavailable(spec.Name) || providers.Proxied(entry) {
			continue
		}
		c := Choice{ID: spec.Name, Type: string(spec.Type), APIKey: providers.TakesKey(spec.Name, entry), SignIn: signsInHere(spec)}
		switch several := c.APIKey || hasOwnLogins(spec.Type); {
		case !spec.CommandInstalled():
			c.InstallURL = spec.InstallURL
		case ready(cfg, spec) && !cfg.ProviderDisabled(spec.Name):
			if !several {
				continue
			}
			c.ID = freeName(cfg, spec.Name)
		case !several && hasNamedEntry(cfg, spec.Type):
			continue
		default:
			c.Ready = ready(cfg, spec) && !(c.SignIn && signsOutHere(c.Type))
		}
		choices = append(choices, c)
	}
	slices.SortFunc(choices, func(a, b Choice) int { return cmp.Compare(a.Type, b.Type) })
	if cfg.Proxy.URL == "" {
		choices = append(choices, Choice{Type: customType, Custom: true})
	}
	return choices
}

func hasOwnToken(entry config.ProviderConfig) bool {
	return entry.Env[config.ClaudeTokenEnv] != ""
}

func hasOwnLogins(kind config.ProviderType) bool {
	return config.SupportsAccounts(kind) || kind == config.ProviderTypeClaudeBin
}

func hasNamedEntry(cfg *config.Config, kind config.ProviderType) bool {
	for name, entry := range cfg.Providers {
		if name != string(kind) && entry.Type == kind && !cfg.ProviderDisabled(name) {
			return true
		}
	}
	return false
}

func offered(spec config.ProviderSpec) bool {
	return spec.Name != replacedByGrokBin && (spec.RequiresAPIKey() || providers.SignsIn(spec))
}

func offeredType(kind config.ProviderType) bool {
	spec, ok := config.BuiltinProviderOfType(kind)
	return ok && offered(spec)
}

func signsInHere(spec config.ProviderSpec) bool {
	_, device := deviceLogins[spec.Name]
	return device || clilogin.Supports(spec.Name)
}

func signsOutHere(kind string) bool {
	_, device := deviceLogins[kind]
	return device || clilogin.SupportsLogout(kind)
}

func ready(cfg *config.Config, spec config.ProviderSpec) bool {
	return spec.CommandInstalled() && providers.Ready(cfg, spec.Name, signedIn(cfg))
}

func signedIn(cfg *config.Config) func(string) bool {
	return func(name string) bool { return llm.ProviderHasLocalCredentialsForConfig(cfg, name) }
}

func taken(cfg *config.Config, name string) bool {
	if _, builtin := config.BuiltinProvider(strings.ToLower(name)); builtin {
		return true
	}
	for id, entry := range cfg.Providers {
		if strings.EqualFold(id, name) || strings.EqualFold(entry.DisplayName, name) {
			return true
		}
	}
	return false
}

func freeName(cfg *config.Config, id string) string {
	for n := 2; ; n++ {
		if name := fmt.Sprintf("%s-%d", id, n); !taken(cfg, name) {
			return name
		}
	}
}
