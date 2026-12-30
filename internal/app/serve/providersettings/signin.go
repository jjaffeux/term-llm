package providersettings

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/term-llm/term-llm/internal/app/clilogin"
	"github.com/term-llm/term-llm/internal/app/proxy/deviceflow"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/credentials"
	"github.com/term-llm/term-llm/internal/oauth"
)

const signInLifetime = 15 * time.Minute

var deviceSignIns = map[string]func(deviceflow.Credentials) error{
	"chatgpt": func(c deviceflow.Credentials) error {
		return credentials.SaveChatGPTCredentials(&credentials.ChatGPTCredentials{
			AccessToken: c.AccessToken, RefreshToken: c.RefreshToken, ExpiresAt: c.ExpiresAt, AccountID: c.AccountID,
		})
	},
	"copilot": func(c deviceflow.Credentials) error {
		return credentials.SaveCopilotCredentials(&credentials.CopilotCredentials{AccessToken: c.GitHubToken})
	},
	"grok": func(c deviceflow.Credentials) error {
		return credentials.SaveGrokCredentials(&credentials.GrokCredentials{
			AccessToken: c.AccessToken, RefreshToken: c.RefreshToken, ExpiresAt: c.ExpiresAt, AccountID: c.AccountID,
		})
	},
}

type signIn struct {
	url, code string
	reply     func(string) error
	finish    func(context.Context) (save func() error, err error)
	stop      context.CancelFunc
	failure   string
}

func (h *Handler) requestSignIn(ctx, request context.Context, provider string) (*signIn, error) {
	if clilogin.Supports(provider) {
		login, err := clilogin.Start(ctx, request, provider)
		if err != nil {
			return nil, err
		}
		return &signIn{url: login.URL, code: login.Code, reply: login.Reply, finish: func(ctx context.Context) (func() error, error) {
			return func() error { return nil }, login.Wait(ctx)
		}}, nil
	}
	challenge, poll, err := h.start.Request(ctx, request, provider, nil)
	if err != nil {
		return nil, err
	}
	return &signIn{url: challenge.VerificationURL, code: challenge.UserCode, finish: func(ctx context.Context) (func() error, error) {
		issued, err := poll(ctx)
		return func() error { return deviceSignIns[provider](issued) }, err
	}}, nil
}

func (h *Handler) beginSignIn(request context.Context, provider string) error {
	h.cancelSignIn(provider)
	ctx, stop := context.WithTimeout(context.Background(), signInLifetime)
	attempt, err := h.requestSignIn(ctx, request, provider)
	if err != nil {
		stop()
		deviceflow.LogFailure(provider, err)
		if errors.Is(err, oauth.ErrChatGPTDeviceCodeNotEnabled) {
			return errors.New("ChatGPT device sign-in is unavailable; check your ChatGPT device code settings")
		}
		return fmt.Errorf("could not start %s sign-in; try again", deviceflow.Label(provider))
	}
	attempt.stop = stop
	h.mu.Lock()
	if previous := h.attempts[provider]; previous != nil {
		previous.stop()
	}
	if h.attempts == nil {
		h.attempts = make(map[string]*signIn)
	}
	h.attempts[provider] = attempt
	h.mu.Unlock()
	if attempt.url == "" {
		h.finishSignIn(ctx, provider, attempt)
		return nil
	}
	go func() {
		select {
		case <-h.Shutdown:
			stop()
		case <-ctx.Done():
		}
	}()
	go h.finishSignIn(ctx, provider, attempt)
	return nil
}

func (h *Handler) finishSignIn(ctx context.Context, provider string, attempt *signIn) {
	defer attempt.stop()
	save, err := attempt.finish(ctx)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.attempts[provider] != attempt {
		return
	}
	if err != nil {
		deviceflow.LogFailure(provider, err)
		attempt.failure = deviceflow.Failure(provider, err)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			attempt.failure = deviceflow.Label(provider) + " sign-in expired; start again"
		}
		return
	}
	if err := h.saveSignIn(provider, save); err != nil {
		log.Printf("save %s sign-in: %v", deviceflow.Label(provider), err)
		attempt.failure = "Could not save the " + deviceflow.Label(provider) + " sign-in"
		return
	}
	if !h.provider(provider).Configured {
		attempt.failure = "Signed in, but " + provider + " cannot use this login"
		return
	}
	delete(h.attempts, provider)
	h.Changed(provider)
}

func (h *Handler) saveSignIn(provider string, save func() error) error {
	if err := save(); err != nil {
		return err
	}
	if h.config().ProviderConfiguredVia(provider, func(string) bool { return true }) != "" {
		return nil
	}
	return h.Live.UpdateProvider(h.Startup, provider, config.ProviderEdit{Enable: true})
}

func (h *Handler) replyToSignIn(provider, code string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	attempt := h.attempts[provider]
	if attempt == nil || attempt.reply == nil || attempt.failure != "" {
		return errors.New("this sign-in is no longer waiting for a code")
	}
	if err := attempt.reply(code); err != nil {
		return fmt.Errorf("could not send the code to %s; start again", provider)
	}
	return nil
}

func (h *Handler) cancelSignIn(provider string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if attempt := h.attempts[provider]; attempt != nil {
		attempt.stop()
		delete(h.attempts, provider)
	}
}

func (h *Handler) describeSignIns(providers []Provider) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range providers {
		attempt := h.attempts[providers[i].ID]
		switch {
		case attempt == nil:
		case attempt.failure != "":
			providers[i].Error = attempt.failure
		default:
			providers[i].SignInURL, providers[i].SignInCode, providers[i].SignInReply = attempt.url, attempt.code, attempt.reply != nil
		}
	}
}
