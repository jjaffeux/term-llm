package modelcatalog

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/term-llm/term-llm/internal/cache"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/llm/providers/agyacp"
	"github.com/term-llm/term-llm/internal/testutil/must"
)

// The menu shows only the first few models, so a different starter order made
// Claude models appear seconds later, once agy's live listing landed.
func TestStarterIDsMatchLoadedCatalogOrder(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	listed := []core.ModelInfo{{ID: "gemini-4-neon"}, {ID: "gemini-helium"}, {ID: "claude-opus-5-5"}, {ID: "gemini-4-carbon"}}
	var saved []cache.CachedModel
	for _, model := range listed {
		saved = append(saved, cache.CachedModel{ID: model.ID})
	}
	must.NoErr(t, cache.WriteModelInfoCache(agyacp.ModelCacheKey, saved))
	cfg := &config.Config{Providers: map[string]config.ProviderConfig{
		"agy-bin": {Type: config.ProviderTypeAgyBin, Model: "gemini-helium"},
		"empty":   {Type: config.ProviderTypeOpenAICompat, BaseURL: "https://example.invalid/v1"},
	}}
	var loaded []string
	for _, row := range Rows(cfg, "agy-bin", listed) {
		loaded = append(loaded, row["id"].(string))
	}
	if got := StarterIDs(cfg, "agy-bin"); len(got) != len(listed) || !slices.Equal(got, loaded) {
		t.Errorf("starter = %v, loaded catalog = %v", got, loaded)
	}
	if got := StarterIDs(cfg, "empty"); got == nil || len(got) != 0 {
		t.Errorf("starter without models = %#v, want an empty list", got)
	}
	if got := llm.SavedSlowCatalog(cfg, "agy-bin"); len(got) != len(listed) {
		t.Errorf("saved agy catalog = %v", got)
	}
	if got := llm.SavedSlowCatalog(cfg, "claude-bin"); got != nil {
		t.Errorf("claude-bin is listed live, got saved %v", got)
	}
}

func TestRefreshBehindServesSavedRowsWhileListing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c RowCache
		listings := 0
		list := func(ctx context.Context) ([]core.ModelInfo, bool, error) {
			listings++
			time.Sleep(3 * time.Second)
			return []core.ModelInfo{{ID: "live"}}, true, ctx.Err()
		}
		fetch := func(saved []core.ModelInfo, want string, wait time.Duration) {
			t.Helper()
			ctx, cancel := context.WithCancel(t.Context())
			start := time.Now()
			rows, err := c.RefreshBehind(ctx, "p", func() []core.ModelInfo { return saved }, list)
			cancel() // The request ending must not stop the background listing.
			must.NoErr(t, err)
			if len(rows) != 1 || rows[0].ID != want || time.Since(start) != wait {
				t.Fatalf("rows = %v after %v, want %s after %v", rows, time.Since(start), want, wait)
			}
		}
		saved := []core.ModelInfo{{ID: "saved"}}
		fetch(saved, "saved", 0)
		fetch(saved, "saved", 0)
		time.Sleep(4 * time.Second)
		fetch(saved, "live", 0)
		if listings != 1 {
			t.Fatalf("listings = %d, want 1 shared", listings)
		}
		c.Forget("p")
		fetch(nil, "live", 3*time.Second)
		<-c.Close()
		if _, err := c.RefreshBehind(t.Context(), "p", func() []core.ModelInfo { return saved }, list); err == nil {
			t.Fatal("served rows after Close")
		}
	})
}

func TestRefreshBehindSkipsSavedCatalogOnWarmHit(t *testing.T) {
	var cache RowCache
	cache.Store("p", []core.ModelInfo{{ID: "warm"}}, time.Now())
	rows, err := cache.RefreshBehind(t.Context(), "p", func() []core.ModelInfo { t.Fatal("read saved catalog"); return nil }, nil)
	must.NoErr(t, err)
	if len(rows) != 1 || rows[0].ID != "warm" {
		t.Fatalf("warm rows = %v", rows)
	}
}
