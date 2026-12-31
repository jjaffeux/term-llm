package providersettings

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/term-llm/term-llm/internal/app/clilogin"
	"github.com/term-llm/term-llm/internal/app/proxy/deviceflow"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/credentials"
	"github.com/term-llm/term-llm/internal/llm/providers/responsesproviders"
	"github.com/term-llm/term-llm/internal/oauth"
)

const signInLifetime = 15 * time.Minute

type deviceLogin struct {
	save  func(account string, issued deviceflow.Credentials) error
	clear func(ctx context.Context, account string) error
}

var deviceLogins = map[string]deviceLogin{
	"chatgpt": {
		save: func(account string, c deviceflow.Credentials) error {
			return credentials.SaveChatGPTCredentials(&credentials.ChatGPTCredentials{
				Account:     account,
				AccessToken: c.AccessToken, RefreshToken: c.RefreshToken, ExpiresAt: c.ExpiresAt, AccountID: c.AccountID,
			})
		},
		clear: func(_ context.Context, account string) error { return credentials.ClearChatGPTAccount(account) },
	},
	"copilot": {
		save: func(account string, c deviceflow.Credentials) error {
			return credentials.SaveCopilotCredentials(&credentials.CopilotCredentials{Account: account, AccessToken: c.GitHubToken})
		},
		clear: func(_ context.Context, account string) error { return credentials.ClearCopilotAccount(account) },
	},
	"grok": {
		save: func(account string, c deviceflow.Credentials) error {
			return credentials.SaveGrokCredentials(&credentials.GrokCredentials{
				Account:     account,
				AccessToken: c.AccessToken, RefreshToken: c.RefreshToken, ExpiresAt: c.ExpiresAt, AccountID: c.AccountID,
			})
		},
		clear: func(ctx context.Context, account string) error {
			warning, err := responsesproviders.LogoutGrokAccount(ctx, account)
			if warning != "" {
				log.Printf("sign out of Grok: %s", warning)
			}
			return err
		},
	},
}

type login struct{ kind, account string }

type saveLogin func(*config.ProviderEdit) error

type signIn struct {
	login
	url, code string
	reply     func(string) error
	finish    func(context.Context) (saveLogin, error)
	stop      context.CancelFunc
	failure   string
}

func (h *Handler) loginFor(id string) (login, bool) {
	h.mu.Lock()
	attempt := h.attempts[id]
	h.mu.Unlock()
	if attempt != nil {
		return attempt.login, true
	}
	p, _ := h.added(id)
	return login{kind: p.Type, account: h.config().Providers[id].Account}, p.SignIn
}

func (h *Handler) requestSignIn(ctx, request context.Context, l login) (*signIn, error) {
	if clilogin.Supports(l.kind) {
		started, err := clilogin.Start(ctx, request, l.kind)
		if err != nil {
			return nil, err
		}
		return &signIn{login: l, url: started.URL, code: started.Code, reply: started.Reply, finish: func(ctx context.Context) (saveLogin, error) {
			token, err := started.Wait(ctx)
			return func(edit *config.ProviderEdit) error {
				edit.Token = token
				return nil
			}, err
		}}, nil
	}
	challenge, poll, err := h.start.Request(ctx, request, l.kind, nil)
	if err != nil {
		return nil, err
	}
	return &signIn{login: l, url: challenge.VerificationURL, code: challenge.UserCode, finish: func(ctx context.Context) (saveLogin, error) {
		issued, err := poll(ctx)
		return func(*config.ProviderEdit) error { return deviceLogins[l.kind].save(l.account, issued) }, err
	}}, nil
}

func (h *Handler) beginSignIn(request context.Context, id string, l login) (int, error) {
	ctx, stop := context.WithTimeout(context.Background(), signInLifetime)
	// Reserve the slot before contacting the issuer. A cancellation or newer
	// request must win even if the previous challenge takes longer to arrive.
	pending := &signIn{login: l, stop: stop}
	h.mu.Lock()
	if previous := h.attempts[id]; previous != nil {
		previous.stop()
	}
	if h.attempts == nil {
		h.attempts = make(map[string]*signIn)
	}
	h.attempts[id] = pending
	h.mu.Unlock()
	go func() {
		select {
		case <-h.Shutdown:
			stop()
		case <-ctx.Done():
		}
	}()
	attempt, err := h.requestSignIn(ctx, request, l)
	h.mu.Lock()
	cancelled := ctx.Err() != nil
	current := h.attempts[id] == pending
	if current {
		if err == nil && !cancelled {
			attempt.stop = stop
			h.attempts[id] = attempt
		} else {
			delete(h.attempts, id)
		}
	}
	h.mu.Unlock()
	if !current || cancelled {
		stop()
		if attempt != nil && clilogin.Supports(l.kind) {
			_, _ = attempt.finish(ctx)
		}
		return http.StatusConflict, errors.New("sign-in was cancelled")
	}
	if err != nil {
		stop()
		deviceflow.LogFailure(l.kind, err)
		if errors.Is(err, oauth.ErrChatGPTDeviceCodeNotEnabled) {
			return http.StatusBadGateway, errors.New("ChatGPT device sign-in is unavailable; check your ChatGPT device code settings")
		}
		return http.StatusBadGateway, fmt.Errorf("could not start %s sign-in; try again", deviceflow.Label(l.kind))
	}
	if attempt.url == "" {
		h.finishSignIn(ctx, id, attempt)
		return http.StatusOK, nil
	}
	go h.finishSignIn(ctx, id, attempt)
	return http.StatusOK, nil
}

func (h *Handler) finishSignIn(ctx context.Context, id string, attempt *signIn) {
	defer attempt.stop()
	save, err := attempt.finish(ctx)
	h.mu.Lock()
	if err == nil {
		err = ctx.Err()
	}
	defer h.mu.Unlock()
	if h.attempts[id] != attempt {
		return
	}
	label := deviceflow.Label(attempt.kind)
	if err != nil {
		deviceflow.LogFailure(attempt.kind, err)
		attempt.failure = deviceflow.Failure(attempt.kind, err)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			attempt.failure = label + " sign-in expired; start again"
		}
		return
	}
	if err := h.saveSignIn(id, attempt.login, save); err != nil {
		log.Printf("save %s sign-in: %v", label, err)
		attempt.failure = "Could not save the " + label + " sign-in"
		return
	}
	if p, _ := h.added(id); !p.Configured {
		attempt.failure = "Signed in, but " + id + " cannot use this login"
		return
	}
	delete(h.attempts, id)
	h.Changed(id)
}

func (h *Handler) saveSignIn(id string, l login, save saveLogin) error {
	var edit config.ProviderEdit
	if err := save(&edit); err != nil {
		return err
	}
	cfg := h.config()
	switch {
	case id != l.kind && !cfg.ProviderDeclared(id):
		edit.Type, edit.Account, edit.Model = config.ProviderType(l.kind), l.account, cfg.Providers[l.kind].Model
	case cfg.ProviderConfiguredVia(id, func(string) bool { return true }) == "":
		edit.Enabled = new(true)
	case edit.Token == "":
		return nil
	}
	if err := h.update(id, edit); err != nil {
		return err
	}
	if kind := config.ProviderType(l.kind); edit.Type != "" && !hasOwnLogins(kind) {
		return h.update(l.kind, config.ProviderEdit{Enabled: new(false)})
	}
	return nil
}

func (h *Handler) signOut(ctx context.Context, id string) error {
	l, _ := h.loginFor(id)
	var err error
	if device, ok := deviceLogins[l.kind]; ok {
		err = device.clear(ctx, l.account)
	} else if !hasOwnToken(h.config().Providers[id]) {
		err = clilogin.Logout(ctx, l.kind)
	}
	if err != nil {
		log.Printf("sign out of %s: %v", id, err)
		return fmt.Errorf("could not sign out of %s; it may already be signed out", id)
	}
	return nil
}

func (h *Handler) replyToSignIn(id, code string) error {
	h.mu.Lock()
	attempt := h.attempts[id]
	if attempt == nil || attempt.reply == nil || attempt.failure != "" {
		h.mu.Unlock()
		return errors.New("this sign-in is no longer waiting for a code")
	}
	// Claim the reply once, but never hold the handler lock during CLI I/O.
	reply := attempt.reply
	attempt.reply = nil
	h.mu.Unlock()
	if err := reply(code); err != nil {
		h.mu.Lock()
		attempt.reply = reply
		h.mu.Unlock()
		return fmt.Errorf("could not send the code to %s; start again", id)
	}
	return nil
}

func (h *Handler) cancelSignIn(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if attempt := h.attempts[id]; attempt != nil {
		attempt.stop()
		delete(h.attempts, id)
	}
}

func (h *Handler) status() Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	cfg := h.config()
	listed := Added(cfg)
	for _, id := range slices.Sorted(maps.Keys(h.attempts)) {
		attempt := h.attempts[id]
		if attempt.finish == nil {
			continue
		}
		i := slices.IndexFunc(listed, func(p Provider) bool { return p.ID == id })
		if i < 0 {
			listed = slices.Insert(listed, 0, Provider{ID: id, Type: attempt.kind, SignIn: true})
			i = 0
		}
		if listed[i].Error = attempt.failure; attempt.failure == "" {
			listed[i].SignInURL, listed[i].SignInCode, listed[i].SignInReply = attempt.url, attempt.code, attempt.reply != nil
		}
	}
	return Status{Providers: listed, Choices: Choices(cfg)}
}
