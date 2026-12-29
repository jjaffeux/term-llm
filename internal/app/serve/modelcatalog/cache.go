package modelcatalog

import (
	"slices"
	"time"

	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/providerspec"
)

type rowEntry struct {
	rows      []core.ModelInfo
	expiresAt time.Time
}

const defaultFreshFor = 15 * time.Minute

// FreshFor returns how long a provider's listing is reused.
func FreshFor(cfg *config.Config, provider string) time.Duration {
	if seconds := providerSpec(cfg, provider).ModelListFreshSeconds; seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	return defaultFreshFor
}

func providerSpec(cfg *config.Config, provider string) providerspec.Spec {
	var explicit config.ProviderType
	if cfg != nil {
		explicit = cfg.Providers[provider].Type
	}
	spec, _ := providerspec.ByType(config.InferProviderType(provider, explicit))
	return spec
}

// RowCache holds successful listings. Its owner synchronizes access.
type RowCache map[string]rowEntry

func (c *RowCache) Store(key string, rows []core.ModelInfo, now time.Time, ttl time.Duration) {
	if len(rows) == 0 {
		return
	}
	if *c == nil {
		*c = make(RowCache)
	}
	(*c)[key] = rowEntry{slices.Clone(rows), now.Add(ttl)}
}

// Snapshot borrows immutable rows and reports whether they are fresh. Expired
// successes stay available to stale-on-error consumers.
func (c RowCache) Snapshot(key string, now time.Time) ([]core.ModelInfo, bool) {
	entry := c[key]
	return entry.rows, now.Before(entry.expiresAt)
}
