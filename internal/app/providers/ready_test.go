package providers

import (
	"slices"
	"testing"

	"github.com/term-llm/term-llm/internal/config"
)

func TestReadyForChat(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	cfg := &config.Config{ProviderDiscovery: config.ProviderDiscoveryConfig, DefaultProvider: "xai", Providers: map[string]config.ProviderConfig{
		"xai":        {Model: "m"},
		"openai":     {Model: "m"},
		"anthropic":  {APIKey: "k"},
		"venice":     {BaseURL: "http://localhost:1234/v1"},
		"ollama":     {Model: "m"},
		"local":      {Type: config.ProviderTypeOpenAICompat, BaseURL: "http://localhost:8000/v1"},
		"cursor-bin": {Model: "m"},
		"chatgpt":    {Model: "m"},
	}}
	var got []string
	for _, p := range ReadyForChat(cfg, func(name string) bool { return name == "chatgpt" }) {
		got = append(got, p.Name)
	}
	if want := []string{"anthropic", "chatgpt", "local", "ollama", "venice", "xai"}; !slices.Equal(got, want) {
		t.Fatalf("ready = %v, want %v", got, want)
	}
}
