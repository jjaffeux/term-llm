package serve

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/term-llm/term-llm/internal/app/runtime"
	"github.com/term-llm/term-llm/internal/app/serve/modelcatalog"
	"github.com/term-llm/term-llm/internal/llm"
	"github.com/term-llm/term-llm/internal/llm/core"
)

func (s *serveServer) listModels(ctx context.Context, queryProvider string, fallback bool) ([]core.ModelInfo, string, error) {
	if queryProvider == "" {
		queryProvider = s.cfgRef.DefaultProvider
	}
	if catalog, ok := modelcatalog.ResolveGemini(s.cfgRef, queryProvider); ok {
		if err := llm.ProviderUnavailableError(s.cfgRef, queryProvider); err != nil {
			return nil, "", err
		}
		if s.cfgRef.ProviderProxyUnavailable(queryProvider) {
			return nil, "", errors.New("Gemini proxy route unavailable")
		}
		select {
		case <-s.shutdownCh:
			return nil, "", context.Canceled
		default:
		}
		models := s.listGeminiModels(ctx, catalog)
		if fallback && len(models) == 0 {
			models = llm.LocalDiscoveryModels(s.cfgRef, queryProvider)
		}
		return models, queryProvider, nil
	}
	provider, effectiveName, err := s.getModelsProvider(queryProvider)
	if err != nil {
		return nil, "", err
	}

	// Catalog rows belong to the selected connection. In particular, the
	// global OpenRouter warm cache cannot stand in for a configured instance,
	// even when that instance uses the public API root.
	models := s.refreshModelRows(effectiveName, func() ([]core.ModelInfo, error) {
		lister, ok := provider.(interface {
			ListModels(context.Context) ([]core.ModelInfo, error)
		})
		if !ok {
			return nil, llm.ErrListModelsUnsupported
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		listed, err := lister.ListModels(ctx)
		if err == nil {
			err = ctx.Err()
		}
		return listed, err
	})
	if fallback && len(models) == 0 {
		models = llm.LocalDiscoveryModels(s.cfgRef, effectiveName)
	}
	return models, effectiveName, nil
}

// listGeminiModels returns authoritative local rows or the scope's live rows.
func (s *serveServer) listGeminiModels(ctx context.Context, catalog modelcatalog.Gemini) []core.ModelInfo {
	if catalog.Key == "" {
		return catalog.Local
	}
	return s.refreshModelRows(catalog.RowsKey(), func() ([]core.ModelInfo, error) { return catalog.Refresh(ctx) })
}

// refreshModelRows returns the rows cached under key, listing them again once
// they expire. An expired success is kept as a fallback when that fails.
// Entries are replaced wholesale, never mutated in place.
func (s *serveServer) refreshModelRows(key string, list func() ([]core.ModelInfo, error)) []core.ModelInfo {
	s.modelsMu.Lock()
	rows, fresh := s.modelsCache.Snapshot(key, time.Now())
	s.modelsMu.Unlock()
	if !fresh {
		listed, err := list()
		if err == nil {
			s.setCachedModelsForProvider(key, listed)
			return listed
		}
		if !errors.Is(err, llm.ErrListModelsUnsupported) {
			s.verboseLog("ListModels(%q) failed: %v", key, err)
		}
	}
	return slices.Clone(rows)
}

func (s *serveServer) setCachedModelsForProvider(name string, models []core.ModelInfo) {
	if len(models) == 0 {
		return
	}

	s.modelsMu.Lock()
	defer s.modelsMu.Unlock()

	select {
	case <-s.shutdownCh:
		return
	default:
	}
	s.modelsCache.Store(name, models, time.Now(), modelcatalog.FreshFor(s.cfgRef, name))
}

func (s *serveServer) getModelsProvider(name string) (core.Provider, string, error) {
	s.modelsMu.Lock()
	defer s.modelsMu.Unlock()
	select {
	case <-s.shutdownCh:
		return nil, "", context.Canceled
	default:
	}
	if name == "" {
		name = s.cfgRef.DefaultProvider
	}
	if p := s.modelsProviders[name]; p != nil {
		return p, name, nil
	}

	// Listing is discovery, not inference. A restricted provider can be
	// constructed with a permitted model even if its default is blocked.
	var model string
	if err := llm.CheckProviderModelAllowed(s.cfgRef, name, ""); err != nil {
		if allowed := llm.ProviderAllowedModelIDs(s.cfgRef, name); len(allowed) != 0 {
			model = allowed[0]
		}
	}
	// Provider construction resolves credentials in-place, including env and
	// header maps. Do not mutate the config being read by composer searches.
	cfg := runtime.CloneConfig(s.cfgRef)
	if pc, ok := cfg.Providers[name]; ok {
		pc.Env, pc.Headers = maps.Clone(pc.Env), maps.Clone(pc.Headers)
		cfg.Providers[name] = pc
	}
	p, err := llm.NewProviderByName(cfg, name, model)
	if err != nil {
		return nil, "", err
	}
	if s.modelsProviders == nil {
		s.modelsProviders = make(map[string]core.Provider)
	}
	s.modelsProviders[name] = p
	return p, name, nil
}

func (s *serveServer) cleanModelProviders() {
	s.modelsMu.Lock()
	for _, p := range s.modelsProviders {
		if cleaner, ok := p.(interface{ CleanupMCP() }); ok {
			cleaner.CleanupMCP()
		}
	}
	s.modelsProviders = nil
	s.modelsCache = nil
	s.modelsMu.Unlock()

}
