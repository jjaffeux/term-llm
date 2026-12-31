package modelcatalog

import (
	"context"
	"time"

	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm"
	"github.com/term-llm/term-llm/internal/llm/core"
)

// StarterIDs lists the models a picker shows until the provider's catalog
// loads. It uses the same normalization and order as Rows, so the first models
// don't change when the catalog arrives.
func StarterIDs(cfg *config.Config, provider string) []string {
	ids := []string{}
	for _, model := range llm.DiscoveryModelCatalog(cfg, provider, llm.LocalDiscoveryModels(cfg, provider)) {
		ids = append(ids, model.ID)
	}
	return ids
}

// RefreshBehind is RefreshShared, except that when key has no fresh rows and
// the caller has saved ones, it returns those at once and lists in the
// background for the next call.
func (c *RowCache) RefreshBehind(ctx context.Context, key string, loadSaved func() []core.ModelInfo, list ListFunc) ([]core.ModelInfo, error) {
	if loadSaved == nil {
		return c.RefreshShared(ctx, key, list)
	}
	if rows, fresh, closed := c.snapshot(key, time.Now()); closed {
		return nil, context.Canceled
	} else if fresh {
		return rows, nil
	}
	saved := loadSaved()
	if len(saved) == 0 {
		return c.RefreshShared(ctx, key, list)
	}
	// Close waits for the listing once it starts; the caller bounds list.
	go func() { _, _ = c.RefreshShared(context.WithoutCancel(ctx), key, list) }()
	return cloneRows(saved), nil
}
