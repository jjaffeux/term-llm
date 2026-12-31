package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/llm/mockprovider"
	"github.com/term-llm/term-llm/internal/session"
	"github.com/term-llm/term-llm/internal/testutil/must"
	"github.com/term-llm/term-llm/internal/testutil/sessiontest"
	"github.com/term-llm/term-llm/internal/testutil/webtest"
)

func TestSavedProviderKeyReachesChatWithoutRestart(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("OPENAI_API_KEY", "")
	manager := newServeSessionManager(time.Hour, 10, nil)
	defer manager.Close()
	manager.sessions["old-key"] = &serveRuntime{providerKey: "openai"}
	manager.sessions["other"] = &serveRuntime{providerKey: "venice"}
	srv := &serveServer{
		cfgRef:          &config.Config{ProviderDiscovery: config.ProviderDiscoveryConfig},
		store:           sessiontest.New(t),
		sessionMgr:      manager,
		shutdownCh:      make(chan struct{}),
		modelsProviders: map[string]core.Provider{"openai": nil},
	}
	srv.cfg.ui, srv.cfg.basePath = true, "/ui"
	handler := srv.httpHandler().ServeHTTP
	listed := func() bool {
		w := webtest.Serve(handler, httptest.NewRequest(http.MethodGet, "/ui/v1/providers", nil))
		return strings.Contains(w.Body.String(), `"name":"openai"`)
	}
	if listed() {
		t.Fatal("OpenAI offered without a key")
	}
	w := webtest.Serve(handler, webtest.JSON(http.MethodPost, "/ui/admin/providers", `{"op":"add","type":"openai","api_key":"k"}`))
	if w.Code != http.StatusOK || !listed() {
		t.Fatalf("OpenAI not offered after saving its key: %d %s", w.Code, w.Body)
	}
	webtest.Serve(handler, webtest.JSON(http.MethodPost, "/ui/admin/providers", `{"op":"edit","provider":"openai","name":"Work"}`))
	if w := webtest.Serve(handler, httptest.NewRequest(http.MethodGet, "/ui/v1/providers", nil)); !strings.Contains(w.Body.String(), `"display_name":"Work"`) || !listed() {
		t.Fatalf("renamed provider = %s", w.Body)
	}
	if manager.sessions["old-key"] != nil || manager.sessions["other"] == nil {
		t.Fatalf("remaining sessions = %v", manager.sessions)
	}
}

func TestLiveProviderIdentitySurvivesFollowUps(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := &serveServer{cfgRef: &config.Config{DefaultProvider: "openai"}, store: sessiontest.New(t)}
	s.sessionMgr = newServeSessionManager(time.Hour, 10, nil)
	defer s.sessionMgr.Close()
	s.runtimeFactory = func(_ context.Context, req serveRuntimeRequest) (*serveRuntime, error) {
		rt, _ := newCloseTrackingServeRuntime()
		rt.providerKey = req.Provider
		return rt, nil
	}
	must.NoErr(t, s.liveCfg.UpdateProviders(s.cfgRef, func() (config.ApplyChange, error) {
		return config.EditProvider("work", config.ProviderEdit{Type: config.ProviderTypeOpenAI, APIKey: "test"})
	}))
	sess := &session.Session{ID: session.NewID(), ProviderKey: "work", Provider: "OpenAI (model)", Model: "model", Mode: session.ModeChat, Origin: session.OriginWeb}
	must.NoErr(t, s.store.Create(t.Context(), sess))
	get := func() *serveRuntime {
		t.Helper()
		rt, _, err := s.runtimeForRequest(t.Context(), sess.ID)
		must.NoErr(t, err)
		if rt.providerKey != "work" {
			t.Fatalf("routed follow-up to %q instead of work", rt.providerKey)
		}
		return rt
	}
	warm := get()
	if get() != warm {
		t.Fatal("rebuilt unchanged runtime")
	}
	warm.admittedActivity.Add(1)
	s.providerCredentialsChanged("work")
	if current, _ := s.sessionMgr.Get(sess.ID); current != warm {
		t.Fatal("interrupted active runtime")
	}
	warm.admittedActivity.Add(-1)
	if get() == warm {
		t.Fatal("reused runtime after a key change during a run")
	}
	must.NoErr(t, s.liveCfg.UpdateProviders(s.cfgRef, func() (config.ApplyChange, error) { return config.RemoveProvider("work") }))
	if id, _ := s.persistedRuntimeIdentity(t.Context(), sess.ID); id != "work" {
		t.Fatalf("removed alias fell back to %q", id)
	}
}

func TestProviderChangeDuringModelDiscovery(t *testing.T) {
	for _, phase := range []string{"build", "list"} {
		t.Run(phase, func(t *testing.T) {
			s := &serveServer{cfgRef: &config.Config{}, shutdownCh: make(chan struct{})}
			started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			builds := 0
			s.newModelsProvider = func(*config.Config, string, string) (core.Provider, error) {
				builds++
				id := "new"
				if builds == 1 {
					id = "old"
					if phase == "build" {
						close(started)
						<-release
					}
				}
				return &mentionModelsProvider{Provider: mockprovider.NewMockProvider("work"), list: func(context.Context) ([]core.ModelInfo, error) {
					if phase == "list" && id == "old" {
						close(started)
						<-release
					}
					return []core.ModelInfo{{ID: id}}, nil
				}}, nil
			}
			go func() { defer close(done); _, _, _ = s.listModels(t.Context(), "work", false) }()
			<-started
			s.providerCredentialsChanged("work")
			close(release)
			<-done
			rows, _, err := s.listModels(t.Context(), "work", false)
			must.NoErr(t, err)
			if len(rows) != 1 || rows[0].ID != "new" {
				t.Fatalf("old discovery survived invalidation: %+v", rows)
			}
		})
	}
}
