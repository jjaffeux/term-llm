package modelcatalog

import (
	"slices"
	"time"

	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm/core"
)

type rowEntry struct {
	rows      []core.ModelInfo
	expiresAt time.Time
}

const (
	rowTTL = 15 * time.Minute
	// claudeRowTTL is short because signing in to or updating Claude Code
	// changes its models without telling us, and a listing takes about a second.
	claudeRowTTL = 30 * time.Second
)

// TTL returns how long a provider's listing stays fresh.
func TTL(cfg *config.Config, provider string) time.Duration {
	if isClaudeBin(cfg, provider) {
		return claudeRowTTL
	}
	return rowTTL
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
