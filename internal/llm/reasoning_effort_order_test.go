package llm

import (
	"slices"
	"testing"

	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm/core"
)

// Grok's catalog reports efforts highest first; pickers list them lowest first.
func TestDiscoveryCatalogOrdersReasoningEfforts(t *testing.T) {
	raw := []core.ModelInfo{{ID: "grok-next", ReasoningEfforts: []string{"xhigh", "high", "medium", "low"}}}
	want := []string{"low", "medium", "high", "xhigh"}
	cfg := &config.Config{}
	if got := DiscoveryModelCatalog(cfg, "grok", raw); len(got) != 1 || !slices.Equal(got[0].ReasoningEfforts, want) {
		t.Errorf("catalog = %+v, want efforts %v", got, want)
	}
	if got := MentionModelOptions(cfg, "grok", raw); len(got) != 1 || !slices.Equal(got[0].Efforts, want) {
		t.Errorf("mentions = %+v, want efforts %v", got, want)
	}
}
