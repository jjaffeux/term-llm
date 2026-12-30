package providersettings

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/term-llm/term-llm/internal/app/providers"
	"github.com/term-llm/term-llm/internal/app/runtime"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/linkeddevices"
	"github.com/term-llm/term-llm/internal/llm"
	"github.com/term-llm/term-llm/internal/testutil/must"
	"github.com/term-llm/term-llm/internal/testutil/webtest"
)

func isolate(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	for _, spec := range config.BuiltinProviders() {
		if spec.APIKeyEnv != "" {
			t.Setenv(spec.APIKeyEnv, "")
		}
	}
	path := filepath.Join(dir, "term-llm", "config.yaml")
	must.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must.NoErr(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func find(t *testing.T, listed []Provider, id string) Provider {
	t.Helper()
	for _, p := range listed {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("provider %q missing from %+v", id, listed)
	return Provider{}
}

func post(t *testing.T, handler http.Handler, body string, want int) []Provider {
	t.Helper()
	w := webtest.Serve(handler.ServeHTTP, webtest.JSON(http.MethodPost, "/admin/providers", body))
	if w.Code != want {
		t.Fatalf("%s: status %d %s, want %d", body, w.Code, w.Body, want)
	}
	if strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("response exposes the API key: %s", w.Body)
	}
	var status Status
	if want == http.StatusOK {
		must.NoErr(t, json.Unmarshal(w.Body.Bytes(), &status))
	}
	return status.Providers
}

func TestSavedKeysApplyImmediatelyAndPersist(t *testing.T) {
	path := isolate(t, "# mine\nproviders:\n  openai:\n    model: gpt-test\n  my.asr:\n    type: openai_compatible\n    base_url: https://asr.example/v1\n")
	base, err := config.Load()
	must.NoErr(t, err)
	must.NoErr(t, base.ResolveProviderCredentials("openai"))
	live := &runtime.LiveConfig{}
	var changed []string
	handler := &Handler{Live: live, Startup: base, Changed: func(name string) { changed = append(changed, name) }}

	if p := find(t, post(t, handler, `{"op":"read"}`, http.StatusOK), "openai"); p.Configured || !p.APIKey {
		t.Fatalf("initial OpenAI = %+v", p)
	}
	for _, id := range []string{"openai", "venice", "my.asr"} {
		for _, key := range []string{"secret-1-", "secret-2-"} {
			if p := find(t, post(t, handler, `{"op":"update","provider":"`+id+`","api_key":" `+key+id+` "}`, http.StatusOK), id); !p.Configured {
				t.Fatalf("%s after save = %+v", id, p)
			}
			resolved, err := runtime.CloneConfig(live.Current(base)).GetResolvedProviderConfig(id)
			must.NoErr(t, err)
			if resolved.ResolvedAPIKey != key+id {
				t.Fatalf("%s live key = %q", id, resolved.ResolvedAPIKey)
			}
		}
	}
	if len(changed) != 6 {
		t.Fatalf("changed = %v", changed)
	}

	data, err := os.ReadFile(path)
	must.NoErr(t, err)
	if text := string(data); !strings.Contains(text, "# mine") || !strings.Contains(text, "gpt-test") {
		t.Fatalf("saved config = %s", text)
	}
	loaded, err := config.Load()
	must.NoErr(t, err)
	if loaded.Providers["openai"].APIKey != "secret-2-openai" || loaded.Providers["my.asr"].APIKey != "secret-2-my.asr" {
		t.Fatalf("loaded providers = %+v", loaded.Providers)
	}
	if base.Providers["openai"].APIKey != "" {
		t.Fatal("startup config was mutated")
	}
}

func TestUpdateRejectsProvidersWithoutAKey(t *testing.T) {
	path := isolate(t, "")
	t.Setenv("PATH", t.TempDir())
	handler := &Handler{Live: &runtime.LiveConfig{}, Startup: &config.Config{}, Changed: func(string) { t.Fatal("reported a change") }}
	for _, body := range []string{
		`{"op":"update","provider":"openai","api_key":" "}`,
		`{"op":"update","provider":"chatgpt","api_key":"secret"}`,
		`{"op":"update","provider":"nope","api_key":"secret"}`,
		`{"op":"sign_in","provider":"openai"}`,
		`{"op":"sign_in","provider":"cursor-bin"}`,
		`{"op":"reply_sign_in","provider":"agy-bin","code":" "}`,
		`{"op":"other"}`,
	} {
		post(t, handler, body, http.StatusBadRequest)
	}
	r := webtest.JSON(http.MethodPost, "/admin/providers", `{"op":"update","provider":"openai","api_key":"secret"}`)
	r = linkeddevices.WithDevicePrincipal(r, linkeddevices.DevicePrincipal{DeviceID: "phone", Scope: linkeddevices.ScopeWebV1})
	if w := webtest.Serve(handler.ServeHTTP, r); w.Code != http.StatusForbidden {
		t.Fatalf("linked device status = %d", w.Code)
	}
	data, err := os.ReadFile(path)
	must.NoErr(t, err)
	if len(data) != 0 {
		t.Fatalf("config written: %s", data)
	}
}

func TestRead(t *testing.T) {
	isolate(t, "")
	t.Setenv("PATH", t.TempDir())
	off := false
	t.Setenv("ANTHROPIC_API_KEY", "k")
	listed := Read(&config.Config{Providers: map[string]config.ProviderConfig{
		"gemini": {APIKey: "$(exit 1)"},
		"venice": {Enabled: &off},
	}})
	for id, want := range map[string]Provider{
		"anthropic":  {ID: "anthropic", APIKey: true, Configured: true},
		"gemini":     {ID: "gemini", APIKey: true, Configured: true},
		"openai":     {ID: "openai", APIKey: true},
		"claude-bin": {ID: "claude-bin", InstallURL: "https://code.claude.com/docs/en/setup"},
		"grok-bin":   {ID: "grok-bin", InstallURL: "https://docs.x.ai/build/overview#install"},
		"chatgpt":    {ID: "chatgpt", SignIn: true},
	} {
		if got := find(t, listed, id); got != want {
			t.Errorf("%s = %+v, want %+v", id, got, want)
		}
	}
	for _, p := range listed {
		if p.ID == "venice" || p.ID == "cursor-bin" {
			t.Fatalf("%s listed", p.ID)
		}
	}
	if listed[0].ID != "anthropic" || listed[1].ID != "gemini" || listed[2].Configured {
		t.Fatalf("configured providers are not first: %+v", listed)
	}
}

func TestReadIncludesEveryProviderChatOffers(t *testing.T) {
	isolate(t, "providers:\n  bedrock:\n    region: us-east-1\n  ollama:\n    model: m\n  work:\n    type: claude-bin\n  corp:\n    base_url: https://corp.example/v1\n    api_key: k\n")
	cfg, err := config.Load()
	must.NoErr(t, err)
	listed := Read(cfg)
	signedIn := func(name string) bool { return llm.ProviderHasLocalCredentials(name) }
	for _, info := range providers.BuildListWith(cfg, signedIn) {
		if info.Configured && !info.RequiresKey {
			if p := find(t, listed, info.Name); !p.Configured || p.APIKey {
				t.Errorf("%s = %+v", info.Name, p)
			}
		}
	}
	if p := find(t, listed, "corp"); !p.Configured || !p.APIKey {
		t.Errorf("corp = %+v", p)
	}
	for _, id := range []string{"agy-bin", "claude-bin", "grok-bin", "vibe-bin"} {
		if p := find(t, listed, id); p.APIKey || p.Configured == (p.InstallURL != "") && !p.SignIn {
			t.Errorf("%s = %+v", id, p)
		}
	}
}
