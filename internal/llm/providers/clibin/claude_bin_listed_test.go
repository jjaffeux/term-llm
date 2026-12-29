package clibin

import (
	"context"
	"slices"
	"testing"

	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/testutil/must"
)

func claudeListing(models string) []byte {
	return []byte(`{"type":"control_response","response":{"subtype":"success","request_id":"term-llm-list-models","response":{"models":[` + models + `]}}}`)
}

func TestClaudeListedModelNames(t *testing.T) {
	for _, tc := range []struct {
		name, listing string
		want          [][2]string
	}{
		{
			// Trimmed from Claude Code 2.1.345 without a login.
			"signed out",
			`{"value":"default","resolvedModel":"claude-opus-5-5","displayName":"Default (recommended)","description":"Use the default model (currently Opus 5.5) · $4/$20 per Mtok"},` +
				`{"value":"opus","resolvedModel":"claude-opus-5-5","displayName":"Opus","description":"Opus 5.5 · Best for everyday, complex tasks · $4/$20 per Mtok"}`,
			[][2]string{{"opus", "Opus 5.5"}},
		},
		{
			"default not otherwise listed",
			`{"value":"default","resolvedModel":"claude-opus-5-5","displayName":"Default (recommended)","description":"Use the default model (currently Opus 5.5) · $4/$20 per Mtok"},` +
				`{"value":"opus","resolvedModel":"claude-opus-5-6","displayName":"Opus 5.6","description":"For complex work and everyday tasks"}`,
			[][2]string{{"opus", "Opus 5.6"}, {"claude-opus-5-5", "Opus 5.5"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			models, err := parseClaudeListModelsOutput(claudeListing(tc.listing))
			must.NoErr(t, err, "parse")
			got := make([][2]string, 0, len(models))
			for _, m := range models {
				got = append(got, [2]string{m.ID, m.DisplayName})
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("models = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestClaudeBinUnavailableModelIsListedButNotCached(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	original := claudeModelsCommandOutput
	t.Cleanup(func() { claudeModelsCommandOutput = original })
	const reason = "Not supported in this version of Claude Code"
	claudeModelsCommandOutput = func(context.Context, *ClaudeBinProvider) ([]byte, error) {
		return claudeListing(`{"value":"opus","resolvedModel":"claude-opus-5-5","displayName":"Opus 5.5"},` +
			`{"value":"claude-opus-5-6","resolvedModel":"claude-opus-5-6","displayName":"Opus 5.6","description":"` + reason + `","disabled":true}`), nil
	}
	models, err := NewClaudeBinProvider("", nil).ListModels(context.Background())
	must.NoErr(t, err, "list")
	i := slices.IndexFunc(models, func(m core.ModelInfo) bool { return m.ID == "claude-opus-5-6" })
	if i < 0 || models[i].UnavailableReason != reason {
		t.Fatalf("models = %+v, want claude-opus-5-6 unavailable: %s", models, reason)
	}
	if ids := GetCachedClaudeBinModels(); !slices.Equal(ids, []string{"opus"}) {
		t.Fatalf("cached models = %v, want only opus", ids)
	}
}

func TestClaudeOverflowModelsAreOtherVersions(t *testing.T) {
	models, err := parseClaudeListModelsOutput(claudeListing(`{"value":"opus","displayName":"Opus 5.6"},{"value":"claude-opus-5","displayName":"Opus 5","overflow":true}`))
	must.NoErr(t, err, "parse")
	if len(models) != 2 || models[0].OtherVersion || !models[1].OtherVersion {
		t.Fatalf("models = %+v, want only claude-opus-5 marked as another version", models)
	}
}
