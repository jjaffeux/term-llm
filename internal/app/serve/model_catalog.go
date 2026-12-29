package serve

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/term-llm/term-llm/internal/app/runtime"
	"github.com/term-llm/term-llm/internal/app/serve/modelcatalog"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm"
	"github.com/term-llm/term-llm/internal/llm/core"
)

var errModelsNeedSignIn = errors.New("sign in to list this provider's models")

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
	if errors.Is(err, errModelsNeedSignIn) {
		if !fallback {
			return nil, queryProvider, nil
		}
		return llm.LocalDiscoveryModels(s.cfgRef, queryProvider), queryProvider, nil
	}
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
		// Concurrent requests share one listing, which outlives a request that
		// gives up on it.
		listing := s.modelsRefresh.DoChan(effectiveName, func() (any, error) {
			ctx, stop := s.contextWithShutdown(context.WithoutCancel(ctx))
			defer stop()
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			listed, err := lister.ListModels(ctx)
			if err == nil {
				err = ctx.Err()
			}
			return listed, err
		})
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case result := <-listing:
			listed, _ := result.Val.([]core.ModelInfo)
			return listed, result.Err
		}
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

// refreshModelRows falls back to an expired success during an outage. Entries
// are replaced wholesale, never mutated in place.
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

// modelsNeedSignIn keeps a model listing from starting an interactive login.
func (s *serveServer) modelsNeedSignIn(name string) bool {
	pc := s.cfgRef.Providers[name]
	kind := config.InferProviderType(name, pc.Type)
	switch kind {
	case config.ProviderTypeChatGPT, config.ProviderTypeGrok, config.ProviderTypeCopilot:
		return llm.ProviderUnavailableError(s.cfgRef, name) == nil &&
			!llm.UsesDelegatedModelCatalog(s.cfgRef, name) &&
			!llm.ProviderHasLocalCredentials(string(kind))
	}
	return false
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
	if s.modelsNeedSignIn(name) {
		return nil, "", errModelsNeedSignIn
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
