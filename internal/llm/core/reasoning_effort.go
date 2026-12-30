package core

import (
	"cmp"
	"slices"
	"strings"
)

var reasoningEffortOrder = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// OrderReasoningEfforts returns a copy of efforts from lowest to highest, so
// every picker lists them alike whatever order a provider reports. Unknown
// efforts keep their relative order after the known ones.
func OrderReasoningEfforts(efforts []string) []string {
	rank := func(effort string) int {
		if i := slices.Index(reasoningEffortOrder, strings.ToLower(strings.TrimSpace(effort))); i >= 0 {
			return i
		}
		return len(reasoningEffortOrder)
	}
	ordered := slices.Clone(efforts)
	slices.SortStableFunc(ordered, func(a, b string) int { return cmp.Compare(rank(a), rank(b)) })
	return ordered
}
