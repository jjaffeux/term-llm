package providersettings

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/term-llm/term-llm/internal/app/proxy/deviceflow"
	"github.com/term-llm/term-llm/internal/app/runtime"
	"github.com/term-llm/term-llm/internal/app/serve/wire"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm/providerusage"
)

const (
	maxRequestBytes = 64 << 10
	maxNameLength   = 64
)

type Status struct {
	Providers []Provider `json:"providers"`
	Choices   []Choice   `json:"choices"`
}

type CustomConfig struct {
	Config   string `json:"config"`
	Revision string `json:"revision"`
}

type Request struct {
	Op       string  `json:"op"`
	Provider string  `json:"provider,omitempty"`
	Type     string  `json:"type,omitempty"`
	APIKey   string  `json:"api_key,omitempty"`
	Code     string  `json:"code,omitempty"`
	Name     *string `json:"name,omitempty"`
	Config   string  `json:"config,omitempty"`
	Revision string  `json:"revision,omitempty"`
}

// UsageLookup supplies optional subscription limits without coupling the server to the CLI.
type UsageLookup func(ctx context.Context, cfg *config.Config, provider string) (*providerusage.Report, error)

type Handler struct {
	Live     *runtime.LiveConfig
	Startup  *config.Config
	Shutdown <-chan struct{}
	Changed  func(provider string)
	Usage    UsageLookup

	start    deviceflow.Start
	mu       sync.Mutex
	attempts map[string]*signIn
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req Request
	if !wire.DecodeOwnerPost(w, r, maxRequestBytes, &req, "provider settings") {
		return
	}
	switch req.Op {
	case "read_account":
		wire.WriteLiteralJSON(w, h.account(r.Context(), req.Provider))
		return
	case "read_config":
		custom, err := h.customConfig(req.Provider)
		if err != nil {
			wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		wire.WriteLiteralJSON(w, custom)
		return
	}
	req.APIKey = strings.TrimSpace(req.APIKey)
	if status, err := h.apply(r.Context(), req); err != nil {
		kind := "invalid_request"
		if status >= http.StatusInternalServerError {
			kind = "server_error"
		}
		wire.WriteOpenAIError(w, status, kind, err.Error())
		return
	}
	wire.WriteLiteralJSON(w, h.status())
}

func (h *Handler) customConfig(id string) (CustomConfig, error) {
	if p, _ := h.added(id); !p.Custom {
		return CustomConfig{}, errors.New("this provider has no config to edit here")
	}
	source, revision, err := config.CustomProviderConfig(id)
	return CustomConfig{Config: source, Revision: revision}, err
}

func (h *Handler) config() *config.Config { return h.Live.Current(h.Startup) }

func (h *Handler) apply(ctx context.Context, req Request) (int, error) {
	switch req.Op {
	case "read":
	case "add":
		return h.add(ctx, req)
	case "edit":
		return h.edit(req)
	case "remove":
		return h.remove(ctx, req.Provider)
	case "sign_in":
		login, ok := h.loginFor(req.Provider)
		if !ok {
			return http.StatusBadRequest, errors.New("this provider cannot be signed in to here")
		}
		return h.beginSignIn(ctx, req.Provider, login)
	case "reply_sign_in":
		code := strings.TrimSpace(req.Code)
		if code == "" || strings.ContainsAny(code, "\r\n") {
			return http.StatusBadRequest, errors.New("sign-in code is required")
		}
		if err := h.replyToSignIn(req.Provider, code); err != nil {
			return http.StatusConflict, err
		}
	case "cancel_sign_in":
		h.cancelSignIn(req.Provider)
	default:
		return http.StatusBadRequest, errors.New("unknown op")
	}
	return http.StatusOK, nil
}

func (h *Handler) add(ctx context.Context, req Request) (int, error) {
	cfg := h.config()
	choices := Choices(cfg)
	i := slices.IndexFunc(choices, func(c Choice) bool { return c.Type == req.Type })
	if i < 0 || choices[i].InstallURL != "" {
		return http.StatusBadRequest, errors.New("this provider cannot be added here")
	}
	choice, id := choices[i], cmp.Or(strings.TrimSpace(req.Provider), choices[i].ID)
	if choice.Custom {
		return h.addCustom(id, req.Config)
	}
	edit := config.ProviderEdit{Enabled: new(true)}
	account := cfg.Providers[choice.Type].Account
	if id != choice.Type {
		if err := config.ValidateAccountName(id); err != nil {
			return http.StatusBadRequest, err
		}
		if config.SupportsAccounts(config.ProviderType(choice.Type)) {
			account = id
		}
		edit = config.ProviderEdit{Type: config.ProviderType(choice.Type), Model: cfg.Providers[choice.Type].Model}
	}
	if id != choice.ID && taken(cfg, id) || id != choice.Type && accountInUse(cfg, config.ProviderType(choice.Type), account, "") {
		return http.StatusBadRequest, fmt.Errorf("%s is already used; choose another name", id)
	}
	if id == choice.ID && choice.Ready {
		return h.save(id, edit)
	}
	if choice.SignIn {
		return h.beginSignIn(ctx, id, login{kind: choice.Type, account: account})
	}
	if choice.APIKey && req.APIKey == "" {
		return http.StatusBadRequest, errors.New("API key is required")
	}
	edit.APIKey = req.APIKey
	return h.save(id, edit)
}

func (h *Handler) addCustom(id, source string) (int, error) {
	if taken(h.config(), id) {
		return http.StatusBadRequest, fmt.Errorf("%s is already used; choose another name", id)
	}
	return h.saveCustom(id, func() (config.ApplyChange, error) { return config.AddCustomProvider(id, source) })
}

func (h *Handler) saveCustom(id string, save func() (config.ApplyChange, error)) (int, error) {
	if err := h.Live.UpdateProviders(h.Startup, save); err != nil {
		if errors.Is(err, config.ErrProviderConflict) {
			return http.StatusConflict, err
		}
		return http.StatusBadRequest, err
	}
	h.Changed(id)
	return http.StatusOK, nil
}

func (h *Handler) edit(req Request) (int, error) {
	p, ok := h.added(req.Provider)
	if !ok {
		return http.StatusBadRequest, errors.New("this provider cannot be edited")
	}
	if req.APIKey != "" && (!p.APIKey || p.Custom) || req.Config != "" && !p.Custom {
		return http.StatusBadRequest, errors.New("this provider does not take that setting here")
	}
	name := p.DisplayName
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	if name == p.ID {
		name = ""
	}
	if err := h.checkName(p, name); err != nil {
		return http.StatusBadRequest, err
	}
	if req.Config != "" {
		return h.saveCustom(p.ID, func() (config.ApplyChange, error) {
			return config.EditCustomProvider(p.ID, name, req.Config, req.Revision)
		})
	}
	if req.APIKey == "" && name == p.DisplayName {
		return http.StatusOK, nil
	}
	if err := h.update(p.ID, config.ProviderEdit{APIKey: req.APIKey, DisplayName: &name}); err != nil {
		return http.StatusInternalServerError, err
	}
	if req.APIKey != "" {
		h.Changed(p.ID)
	}
	return http.StatusOK, nil
}

func (h *Handler) checkName(p Provider, name string) error {
	if utf8.RuneCountInString(name) > maxNameLength || strings.ContainsFunc(name, unicode.IsControl) {
		return fmt.Errorf("use a name of up to %d characters", maxNameLength)
	}
	if name != "" && !strings.EqualFold(name, p.ID) && !strings.EqualFold(name, p.DisplayName) && taken(h.config(), name) {
		return fmt.Errorf("%s is already used; choose another name", name)
	}
	return nil
}

func (h *Handler) save(id string, edit config.ProviderEdit) (int, error) {
	if err := h.update(id, edit); err != nil {
		return http.StatusInternalServerError, err
	}
	h.Changed(id)
	return http.StatusOK, nil
}

func (h *Handler) update(id string, edit config.ProviderEdit) error {
	if err := h.Live.UpdateProviders(h.Startup, func() (config.ApplyChange, error) { return config.EditProvider(id, edit) }); err != nil {
		return fmt.Errorf("could not save %s: %w", id, err)
	}
	return nil
}

func (h *Handler) remove(ctx context.Context, id string) (int, error) {
	p, ok := h.added(id)
	if !ok || !p.Removable {
		return http.StatusBadRequest, errors.New("this provider cannot be removed here")
	}
	if id == h.config().DefaultProvider && !p.keepsEntry {
		return http.StatusConflict, fmt.Errorf("%s is the default provider; change default_provider first", p.name())
	}
	h.cancelSignIn(id)
	if p.SignOut {
		if err := h.signOut(ctx, id); err != nil {
			return http.StatusBadGateway, err
		}
	}
	if err := h.Live.UpdateProviders(h.Startup, func() (config.ApplyChange, error) { return config.RemoveProvider(id) }); err != nil {
		return http.StatusInternalServerError, fmt.Errorf("could not remove %s: %w", id, err)
	}
	h.Changed(id)
	if p, ok := h.added(id); ok && p.Configured && id != h.config().DefaultProvider {
		return h.save(id, config.ProviderEdit{Enabled: new(false)})
	}
	return http.StatusOK, nil
}

func (h *Handler) added(id string) (Provider, bool) {
	return addedProvider(h.config(), id)
}
