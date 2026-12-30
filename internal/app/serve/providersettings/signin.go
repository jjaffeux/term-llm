package providersettings

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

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
	challenge deviceflow.Challenge
	stop      context.CancelFunc
	failure   string
}

func (h *Handler) beginSignIn(request context.Context, provider string) error {
	ctx, stop := context.WithTimeout(context.Background(), signInLifetime)
	challenge, poll, err := h.start.Request(ctx, request, provider, nil)
	if err != nil {
		stop()
		deviceflow.LogFailure(provider, err)
		if errors.Is(err, oauth.ErrChatGPTDeviceCodeNotEnabled) {
			return errors.New("ChatGPT device sign-in is unavailable; check your ChatGPT device code settings")
		}
		return fmt.Errorf("could not start %s sign-in; try again", deviceflow.Label(provider))
	}
	attempt := &signIn{challenge: challenge, stop: stop}
	h.mu.Lock()
	defer h.mu.Unlock()
	if previous := h.attempts[provider]; previous != nil {
		previous.stop()
	}
	if h.attempts == nil {
		h.attempts = make(map[string]*signIn)
	}
	h.attempts[provider] = attempt
	go func() {
		select {
		case <-h.Shutdown:
			stop()
		case <-ctx.Done():
		}
	}()
	go h.finishSignIn(ctx, provider, attempt, poll)
	return nil
}

func (h *Handler) finishSignIn(ctx context.Context, provider string, attempt *signIn, poll deviceflow.Poll) {
	defer attempt.stop()
	issued, err := poll(ctx)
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
	if err := h.saveSignIn(provider, issued); err != nil {
		log.Printf("save %s sign-in: %v", deviceflow.Label(provider), err)
		attempt.failure = "Could not save the " + deviceflow.Label(provider) + " sign-in"
		return
	}
	delete(h.attempts, provider)
	h.Changed(provider)
}

func (h *Handler) saveSignIn(provider string, issued deviceflow.Credentials) error {
	if err := deviceSignIns[provider](issued); err != nil {
		return err
	}
	if h.config().ProviderConfiguredVia(provider, func(string) bool { return true }) != "" {
		return nil
	}
	return h.Live.UpdateProvider(h.Startup, provider, config.ProviderEdit{Enable: true})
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
			providers[i].SignInURL, providers[i].SignInCode = attempt.challenge.VerificationURL, attempt.challenge.UserCode
		}
	}
}
