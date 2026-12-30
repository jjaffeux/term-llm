package serve

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm/core"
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
