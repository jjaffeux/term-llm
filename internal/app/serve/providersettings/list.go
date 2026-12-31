package providersettings

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"sync"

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

func addedBuiltin(cfg *config.Config, spec config.ProviderSpec) (Provider, bool) {
	if unavailable(cfg, spec.Name) || !offered(spec) && !cfg.ProviderDeclared(spec.Name) || cfg.ProviderNotEnabledError(spec.Name) != nil || !ready(cfg, spec) {
		return Provider{}, false
	}
	p := describe(cfg, spec.Name, spec.Type, signsInHere(spec))
	_, device := deviceLogins[spec.Name]
	p.Configured, p.keepsEntry = true, device || p.APIKey && cfg.Providers[spec.Name].APIKey != ""
	return p, true
}

func addedNamed(cfg *config.Config, name string, editable func() map[string]bool) (Provider, bool) {
	if !cfg.ProviderDeclared(name) || unavailable(cfg, name) {
		return Provider{}, false
	}
	entry := cfg.Providers[name]
	kind := config.InferProviderType(name, entry.Type)
	p := describe(cfg, name, kind, entry.Account != "" || clilogin.Supports(string(entry.Type)))
	p.Configured = entry.HasEndpoint() || providers.Ready(cfg, name, signedIn(cfg))
	p.Custom = !p.SignIn && p.Removable && entry.Proxy == nil && (entry.HasEndpoint() || !offeredType(kind)) && editable()[name]
	return p, true
}

func addedProvider(cfg *config.Config, id string) (Provider, bool) {
	if spec, ok := config.BuiltinProvider(id); ok {
		return addedBuiltin(cfg, spec)
	}
	return addedNamed(cfg, id, config.EditableProviderEntries)
}

func Added(cfg *config.Config) []Provider {
	listed := []Provider{}
	for _, spec := range config.BuiltinProviders() {
		if p, ok := addedBuiltin(cfg, spec); ok {
			listed = append(listed, p)
		}
	}
	editable := sync.OnceValue(config.EditableProviderEntries)
	for name := range cfg.Providers {
		if _, builtin := config.BuiltinProvider(name); builtin {
			continue
		}
		if p, ok := addedNamed(cfg, name, editable); ok {
			listed = append(listed, p)
		}
	}
	slices.SortFunc(listed, func(a, b Provider) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.name()), strings.ToLower(b.name())), cmp.Compare(a.ID, b.ID))
	})
	return listed
}

func describe(cfg *config.Config, id string, kind config.ProviderType, signIn bool) Provider {
	entry := cfg.Providers[id]
	own := !providers.Proxied(entry)
	// CLI sign-in runs in the server's environment, not a custom Grok profile.
	if kind == config.ProviderTypeGrokBin && entry.Env["GROK_AUTH_PATH"] != "" {
		signIn = false
	}
	signOut := signIn && own && signsOutHere(string(kind)) && !accountInUse(cfg, kind, entry.Account, id)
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
		if !offered(spec) || cfg.ProviderProxyUnavailable(spec.Name) || providers.Proxied(entry) || spec.Type == config.ProviderTypeGrokBin && entry.Env["GROK_AUTH_PATH"] != "" {
			continue
		}
		c := Choice{ID: spec.Name, Type: string(spec.Type), APIKey: providers.TakesKey(spec.Name, entry), SignIn: signsInHere(spec)}
		if !spec.CommandInstalled() {
			c.InstallURL = spec.InstallURL
			choices = append(choices, c)
			continue
		}
		available := providers.Ready(cfg, spec.Name, signedIn(cfg))
		switch several := c.APIKey || hasOwnLogins(spec.Type); {
		case available && !cfg.ProviderDisabled(spec.Name) && cfg.ProviderNotEnabledError(spec.Name) == nil:
			if !several {
				continue
			}
			c.ID = freeName(cfg, spec.Name)
		case !several && hasNamedEntry(cfg, spec.Type):
			continue
		default:
			c.Ready = available && !(c.SignIn && signsOutHere(c.Type))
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

// Account slots are keyed by provider type and account, not the config key.
// Disabled entries still own their named login.
func accountInUse(cfg *config.Config, kind config.ProviderType, account, except string) bool {
	if account == "" || !config.SupportsAccounts(kind) {
		return false
	}
	for name, entry := range cfg.Providers {
		if name != except && entry.Account == account && config.InferProviderType(name, entry.Type) == kind {
			return true
		}
	}
	return false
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
		if name := fmt.Sprintf("%s-%d", id, n); !taken(cfg, name) && !accountInUse(cfg, config.ProviderType(id), name, "") {
			return name
		}
	}
}
