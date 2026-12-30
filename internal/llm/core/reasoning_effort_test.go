package core

import (
	"slices"
	"testing"
)

func TestOrderReasoningEfforts(t *testing.T) {
	reported := []string{"ultra", "xhigh", "High", "custom", "low", "max", "none", "medium", "minimal"}
	before := slices.Clone(reported)
	want := []string{"none", "minimal", "low", "medium", "High", "xhigh", "max", "ultra", "custom"}
	if got := OrderReasoningEfforts(reported); !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if !slices.Equal(reported, before) {
		t.Fatalf("input was reordered: %v", reported)
	}
	if got := OrderReasoningEfforts(nil); got != nil {
		t.Fatalf("nil efforts = %#v", got)
	}
}
