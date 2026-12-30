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

	"github.com/term-llm/term-llm/internal/app/clilogin"
	"github.com/term-llm/term-llm/internal/app/providers"
	"github.com/term-llm/term-llm/internal/app/proxy/deviceflow"
	"github.com/term-llm/term-llm/internal/app/runtime"
	"github.com/term-llm/term-llm/internal/app/serve/wire"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm"
)

const (
	maxRequestBytes   = 64 << 10
	replacedByGrokBin = "cursor-bin"
)

type Provider struct {
	ID          string `json:"id"`
	APIKey      bool   `json:"api_key"`
	Configured  bool   `json:"configured"`
	InstallURL  string `json:"install_url,omitempty"`
	SignIn      bool   `json:"sign_in"`
	SignInURL   string `json:"sign_in_url,omitempty"`
	SignInCode  string `json:"sign_in_code,omitempty"`
	SignInReply bool   `json:"sign_in_reply"`
	Error       string `json:"error,omitempty"`
}

type Status struct {
	Providers []Provider `json:"providers"`
}

type Request struct {
	Op       string `json:"op"`
	Provider string `json:"provider,omitempty"`
	APIKey   string `json:"api_key,omitempty"`
	Code     string `json:"code,omitempty"`
}

type Handler struct {
	Live     *runtime.LiveConfig
	Startup  *config.Config
	Shutdown <-chan struct{}
	Changed  func(provider string)

	start    deviceflow.Start
	mu       sync.Mutex
	attempts map[string]*signIn
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req Request
	if !wire.DecodeOwnerPost(w, r, maxRequestBytes, &req, "provider settings") {
		return
	}
	if status, err := h.apply(r.Context(), req); err != nil {
		kind := "invalid_request"
		if status >= http.StatusInternalServerError {
			kind = "server_error"
		}
		wire.WriteOpenAIError(w, status, kind, err.Error())
		return
	}
	providers := Read(h.config())
	h.describeSignIns(providers)
	wire.WriteLiteralJSON(w, Status{Providers: providers})
}

func (h *Handler) config() *config.Config { return h.Live.Current(h.Startup) }

func (h *Handler) apply(ctx context.Context, req Request) (int, error) {
	switch req.Op {
	case "read":
	case "update":
		key := strings.TrimSpace(req.APIKey)
		if key == "" {
			return http.StatusBadRequest, errors.New("API key is required")
		}
		if !h.provider(req.Provider).APIKey {
			return http.StatusBadRequest, errors.New("this provider does not take an API key here")
		}
		if err := h.Live.UpdateProvider(h.Startup, req.Provider, config.ProviderEdit{APIKey: key}); err != nil {
			return http.StatusInternalServerError, fmt.Errorf("could not save the API key: %w", err)
		}
		h.Changed(req.Provider)
	case "sign_in":
		if !h.provider(req.Provider).SignIn {
			return http.StatusBadRequest, errors.New("this provider cannot be signed in to here")
		}
		if err := h.beginSignIn(ctx, req.Provider); err != nil {
			return http.StatusBadGateway, err
		}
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

func (h *Handler) provider(id string) Provider {
	for _, p := range Read(h.config()) {
		if p.ID == id {
			return p
		}
	}
	return Provider{}
}

func Read(cfg *config.Config) []Provider {
	signedIn := func(name string) bool { return llm.ProviderHasLocalCredentialsForConfig(cfg, name) }
	var listed []Provider
	add := func(id string, spec config.ProviderSpec) {
		if cfg.ProviderDisabled(id) || cfg.ProviderProxyUnavailable(id) {
			return
		}
		entry := cfg.Providers[id]
		_, device := deviceSignIns[id]
		installed := spec.CommandInstalled()
		p := Provider{
			ID:         id,
			APIKey:     providers.TakesKey(id, entry),
			Configured: installed && providers.Ready(cfg, id, signedIn),
			SignIn:     (device || clilogin.Supports(id)) && installed && !providers.Proxied(entry),
		}
		if !installed {
			p.InstallURL = spec.InstallURL
		}
		listed = append(listed, p)
	}
	for _, spec := range config.BuiltinProviders() {
		if spec.Name == replacedByGrokBin {
			continue
		}
		if spec.RequiresAPIKey() || providers.SignsIn(spec) || cfg.ProviderDeclared(spec.Name) {
			add(spec.Name, spec)
		}
	}
	for name := range cfg.Providers {
		if _, builtin := config.BuiltinProvider(name); !builtin && cfg.ProviderDeclared(name) {
			add(name, config.ProviderSpec{})
		}
	}
	slices.SortFunc(listed, func(a, b Provider) int {
		if a.Configured != b.Configured {
			if a.Configured {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return listed
}
