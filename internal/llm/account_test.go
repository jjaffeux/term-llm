package llm

import (
	"errors"
	"testing"
	"time"

	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/credentials"
	"github.com/term-llm/term-llm/internal/testutil/must"
)

func TestNamedAccountNeverUsesTheSharedLogin(t *testing.T) {
	t.Setenv("TERM_LLM_CREDENTIALS_DIR", t.TempDir())
	expires := time.Now().Add(time.Hour).Unix()
	must.NoErr(t, credentials.SaveChatGPTCredentials(&credentials.ChatGPTCredentials{AccessToken: "shared", ExpiresAt: expires}))
	must.NoErr(t, credentials.SaveGrokCredentials(&credentials.GrokCredentials{AccessToken: "shared", RefreshToken: "r", ExpiresAt: expires, AccountID: "me"}))
	must.NoErr(t, credentials.SaveCopilotCredentials(&credentials.CopilotCredentials{AccessToken: "shared"}))
	signIn := map[config.ProviderType]func() error{
		config.ProviderTypeChatGPT: func() error {
			return credentials.SaveChatGPTCredentials(&credentials.ChatGPTCredentials{Account: "work", AccessToken: "work", ExpiresAt: expires})
		},
		config.ProviderTypeGrok: func() error {
			return credentials.SaveGrokCredentials(&credentials.GrokCredentials{Account: "work", AccessToken: "work", RefreshToken: "r", ExpiresAt: expires, AccountID: "work"})
		},
		config.ProviderTypeCopilot: func() error {
			return credentials.SaveCopilotCredentials(&credentials.CopilotCredentials{Account: "work", AccessToken: "work"})
		},
	}
	for kind, save := range signIn {
		cfg := &config.Config{Providers: map[string]config.ProviderConfig{"work": {Type: kind, Account: "work"}}}
		if _, err := NewProviderWithoutLogin(cfg, "work", ""); !errors.Is(err, ErrSignInRequired) {
			t.Errorf("%s signed out: err = %v", kind, err)
		}
		if _, err := NewProviderByName(cfg, "work", ""); !errors.Is(err, ErrSignInRequired) {
			t.Errorf("%s signed out in a terminal: err = %v", kind, err)
		}
		if ProviderHasLocalCredentialsForConfig(cfg, "work") {
			t.Errorf("%s reported the shared login for a named account", kind)
		}
		must.NoErr(t, save())
		if _, err := NewProviderWithoutLogin(cfg, "work", ""); err != nil {
			t.Errorf("%s signed in: %v", kind, err)
		}
		var cache ProviderCredentialCache
		if !ProviderHasLocalCredentialsForConfig(cfg, "work") || !cache.HasForConfig(cfg, "work") {
			t.Errorf("%s did not report its own login", kind)
		}
	}
	for name, entry := range map[string]config.ProviderConfig{
		"openai": {Account: "work"},
		"work":   {Type: config.ProviderTypeChatGPT, Account: "../x"},
	} {
		if config.ValidateProviderCompatibility(name, &entry) == nil {
			t.Errorf("%s accepted account %q", name, entry.Account)
		}
	}
}
