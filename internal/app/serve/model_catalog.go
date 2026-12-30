package serve

import (
	"context"
	"errors"
	"maps"
	"time"

	"github.com/term-llm/term-llm/internal/app/runtime"
	"github.com/term-llm/term-llm/internal/app/serve/modelcatalog"
	"github.com/term-llm/term-llm/internal/llm"
	"github.com/term-llm/term-llm/internal/llm/core"
)

func (s *serveServer) listModels(ctx context.Context, queryProvider string, fallback bool) ([]core.ModelInfo, string, error) {
	cfg := s.currentConfig()
	if queryProvider == "" {
		queryProvider = cfg.DefaultProvider
	}
	if catalog, ok := modelcatalog.ResolveGemini(cfg, queryProvider); ok {
		if err := llm.ProviderUnavailableError(cfg, queryProvider); err != nil {
			return nil, "", err
		}
		if cfg.ProviderProxyUnavailable(queryProvider) {
			return nil, "", errors.New("Gemini proxy route unavailable")
		}
		if s.isShuttingDown() {
			return nil, "", context.Canceled
		}
		models := s.listGeminiModels(ctx, queryProvider, catalog)
		if fallback && len(models) == 0 {
			models = llm.LocalDiscoveryModels(cfg, queryProvider)
		}
		return models, queryProvider, nil
	}
	provider, effectiveName, err := s.getModelsProvider(ctx, queryProvider)
	if errors.Is(err, llm.ErrSignInRequired) {
		if !fallback {
			return nil, queryProvider, nil
		}
		return llm.LocalDiscoveryModels(cfg, queryProvider), queryProvider, nil
	}
	if err != nil {
		return nil, "", err
	}

	// Catalog rows belong to the selected connection. In particular, the
	// global OpenRouter warm cache cannot stand in for a configured instance,
	// even when that instance uses the public API root.
	listCtx, stop := s.contextWithShutdown(ctx)
	defer stop()
	var saved []core.ModelInfo
	if fallback {
		saved = llm.SavedSlowCatalog(cfg, effectiveName)
	}
	models, err := s.modelsCache.RefreshBehind(listCtx, effectiveName, saved, func(ctx context.Context) ([]core.ModelInfo, bool, error) {
		ctx, stop := s.contextWithShutdown(ctx)
		defer stop()
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		listed, current, err := modelcatalog.List(ctx, provider)
		if s.isShuttingDown() {
			return nil, false, context.Canceled
		}
		return listed, current, err
	})
	s.logListingError(effectiveName, err)
	if fallback && len(models) == 0 {
		models = llm.LocalDiscoveryModels(cfg, effectiveName)
	}
	return models, effectiveName, nil
}

// listGeminiModels returns authoritative local rows or the scope's live rows.
func (s *serveServer) listGeminiModels(ctx context.Context, name string, catalog modelcatalog.Gemini) []core.ModelInfo {
	if catalog.Key == "" {
		return catalog.Local
	}
	models, err := s.modelsCache.Refresh(ctx, catalog.RowsKey(), func(ctx context.Context) ([]core.ModelInfo, bool, error) {
		rows, err := catalog.Refresh(ctx)
		if s.isShuttingDown() {
			return nil, false, context.Canceled
		}
		return rows, true, err
	})
	s.logListingError(name, err)
	return models
}

func (s *serveServer) logListingError(name string, err error) {
	if err != nil && !errors.Is(err, llm.ErrListModelsUnsupported) {
		s.verboseLog("ListModels(%q) failed: %v", name, err)
	}
}

func (s *serveServer) isShuttingDown() bool {
	select {
	case <-s.shutdownCh:
		return true
	default:
		return false
	}
}

func (s *serveServer) cachedModelsProvider(name string) (core.Provider, error) {
	s.modelsMu.Lock()
	defer s.modelsMu.Unlock()
	if s.isShuttingDown() {
		return nil, context.Canceled
	}
	return s.modelsProviders[name], nil
}

func (s *serveServer) getModelsProvider(ctx context.Context, name string) (core.Provider, string, error) {
	if name == "" {
		name = s.currentConfig().DefaultProvider
	}
	p, err := s.modelsProviderFlight.Get(ctx, name, s.shutdownCh,
		func() (core.Provider, error) { return s.cachedModelsProvider(name) },
		func() (core.Provider, error) { return s.buildModelsProvider(name) },
		func(p core.Provider) (core.Provider, bool, error) { return s.keepModelsProvider(name, p) },
	)
	if err != nil {
		return nil, "", err
	}
	return p, name, nil
}

func (s *serveServer) buildModelsProvider(name string) (core.Provider, error) {
	// Listing is discovery, not inference. A restricted provider can be
	// constructed with a permitted model even if its default is blocked.
	cfg := s.currentConfig()
	var model string
	if err := llm.CheckProviderModelAllowed(cfg, name, ""); err != nil {
		if allowed := llm.ProviderAllowedModelIDs(cfg, name); len(allowed) != 0 {
			model = allowed[0]
		}
	}
	// Provider construction resolves credentials in-place, including env and
	// header maps. Do not mutate the config being read by composer searches.
	cfg = runtime.CloneConfig(cfg)
	if pc, ok := cfg.Providers[name]; ok {
		pc.Env, pc.Headers = maps.Clone(pc.Env), maps.Clone(pc.Headers)
		cfg.Providers[name] = pc
	}
	build := s.newModelsProvider
	if build == nil {
		build = llm.NewProviderWithoutLogin
	}
	return build(cfg, name, model)
}

func (s *serveServer) keepModelsProvider(name string, p core.Provider) (core.Provider, bool, error) {
	s.modelsMu.Lock()
	defer s.modelsMu.Unlock()
	if s.isShuttingDown() {
		return nil, false, context.Canceled
	}
	if kept := s.modelsProviders[name]; kept != nil {
		return kept, false, nil
	}
	if s.modelsProviders == nil {
		s.modelsProviders = make(map[string]core.Provider)
	}
	s.modelsProviders[name] = p
	return p, true, nil
}

func (s *serveServer) providerCredentialsChanged(name string) {
	s.providerCreds.Forget(name)
	s.modelsMu.Lock()
	provider := s.modelsProviders[name]
	delete(s.modelsProviders, name)
	s.modelsMu.Unlock()
	modelcatalog.CleanupProvider(provider)
	s.modelsCache.Forget(name)
	if s.sessionMgr != nil && s.store != nil {
		s.sessionMgr.evictIdle(func(rt *serveRuntime) bool { return rt.providerKey == name })
	}
}

func (s *serveServer) closeModelCatalog(ctx context.Context) error {
	cacheDone, flightDone := s.modelsCache.Close(), s.modelsProviderFlight.Close()
	return s.mentionSearch.CloseAndDrain(ctx, func() {
		<-cacheDone
		<-flightDone
		s.cleanModelProviders()
	})
}

func (s *serveServer) cleanModelProviders() {
	s.modelsMu.Lock()
	providers := s.modelsProviders
	s.modelsProviders = nil
	s.modelsMu.Unlock()
	for _, p := range providers {
		modelcatalog.CleanupProvider(p)
	}
}
