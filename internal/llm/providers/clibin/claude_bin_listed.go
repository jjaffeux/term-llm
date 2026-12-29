package clibin

import (
	"strings"

	"github.com/term-llm/term-llm/internal/llm/core"
)

func claudeListedModelsToInfos(listed []claudeListedModel) []core.ModelInfo {
	models := make([]core.ModelInfo, 0, len(listed))
	seen := make(map[string]bool, len(listed))
	resolved := make(map[string]bool, len(listed))
	add := func(id string, m claudeListedModel) {
		id = strings.TrimSpace(id)
		if !validClaudeModelID(id) || seen[id] {
			return
		}
		seen[id] = true
		info := core.ModelInfo{ID: id, DisplayName: claudeModelName(m), OtherVersion: m.Overflow, OwnedBy: "anthropic", InputPrice: -1, OutputPrice: -1}
		if m.SupportsEffort {
			info.ReasoningEfforts = cloneEfforts(m.SupportedEffortLevels)
		}
		if m.Disabled {
			info.UnavailableReason = strings.TrimSpace(m.Description)
			if info.UnavailableReason == "" {
				info.UnavailableReason = "Unavailable in Claude Code"
			}
		} else {
			resolved[strings.TrimSpace(m.ResolvedModel)] = true
		}
		models = append(models, info)
	}
	var defaultModel *claudeListedModel
	for i, m := range listed {
		if strings.TrimSpace(m.Value) == claudeDefaultModelValue {
			defaultModel = &listed[i]
			continue
		}
		add(m.Value, m)
	}
	if defaultModel != nil && !resolved[strings.TrimSpace(defaultModel.ResolvedModel)] {
		add(defaultModel.ResolvedModel, *defaultModel)
	}
	return models
}

// claudeModelName returns a name that says which version an entry selects.
// Signed-out listings name an alias just "Opus" and the default entry never
// names its model; both start their description with it: "Opus 5.5 · Best for…".
func claudeModelName(m claudeListedModel) string {
	name := strings.TrimSpace(m.DisplayName)
	described, _, _ := strings.Cut(m.Description, " · ")
	described = strings.TrimSpace(described)
	if strings.TrimSpace(m.Value) == claudeDefaultModelValue {
		if _, current, ok := strings.Cut(described, "(currently "); ok {
			described = strings.TrimSuffix(current, ")")
		}
		if described == "" {
			return strings.TrimSpace(m.ResolvedModel)
		}
		return described
	}
	if name != "" && strings.HasPrefix(described, name+" ") {
		return described
	}
	return name
}
