package providersettings

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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

func isolate(t testing.TB, content string) string {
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

func has(listed []Provider, id string) bool {
	return slices.ContainsFunc(listed, func(p Provider) bool { return p.ID == id })
}

func choiceFor(cfg *config.Config, kind string) Choice {
	choices := Choices(cfg)
	if i := slices.IndexFunc(choices, func(c Choice) bool { return c.Type == kind }); i >= 0 {
		return choices[i]
	}
	return Choice{}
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

func keyFixture(t *testing.T, content string) (path string, live *runtime.LiveConfig, handler *Handler, changed *[]string) {
	t.Helper()
	path = isolate(t, content)
	base, err := config.Load()
	must.NoErr(t, err)
	live, changed = &runtime.LiveConfig{}, new([]string)
	return path, live, &Handler{Live: live, Startup: base, Changed: func(name string) { *changed = append(*changed, name) }}, changed
}

func liveKey(t *testing.T, live *runtime.LiveConfig, id string) string {
	t.Helper()
	resolved, err := runtime.CloneConfig(live.Current(nil)).GetResolvedProviderConfig(id)
	must.NoErr(t, err)
	return resolved.ResolvedAPIKey
}

func TestOneProviderCanHaveSeveralKeys(t *testing.T) {
	path, live, handler, changed := keyFixture(t, "# mine\ndefault_provider: chatgpt\nproviders:\n  openai:\n    model: gpt-test\n")
	if listed := post(t, handler, `{"op":"read"}`, http.StatusOK); has(listed, "openai") {
		t.Fatalf("listed before it was added: %+v", listed)
	}
	post(t, handler, `{"op":"add","type":"openai","provider":"openai","api_key":" secret-1 "}`, http.StatusOK)
	if c := choiceFor(live.Current(nil), "openai"); c.ID != "openai-2" {
		t.Fatalf("second OpenAI choice = %+v", c)
	}
	for _, id := range []string{"openai", "gemini", "Work", "a.b"} {
		post(t, handler, `{"op":"add","type":"openai","provider":"`+id+`","api_key":"secret"}`, http.StatusBadRequest)
	}
	listed := post(t, handler, `{"op":"add","type":"openai","provider":"work","api_key":"secret-2"}`, http.StatusOK)
	if p := find(t, listed, "work"); !p.Configured || p.Type != "openai" || !p.Removable {
		t.Fatalf("work = %+v", p)
	}
	post(t, handler, `{"op":"edit","provider":"work","api_key":"secret-3"}`, http.StatusOK)
	if a, b := liveKey(t, live, "openai"), liveKey(t, live, "work"); a != "secret-1" || b != "secret-3" {
		t.Fatalf("live keys = %q %q", a, b)
	}
	loaded, err := config.Load()
	must.NoErr(t, err)
	if work := loaded.Providers["work"]; loaded.Providers["openai"].APIKey != "secret-1" || work.APIKey != "secret-3" || work.Model != "gpt-test" {
		t.Fatalf("loaded providers = %+v", loaded.Providers)
	}

	if listed := post(t, handler, `{"op":"remove","provider":"work"}`, http.StatusOK); has(listed, "work") || !has(listed, "openai") {
		t.Fatalf("after removing work = %+v", listed)
	}
	post(t, handler, `{"op":"remove","provider":"openai"}`, http.StatusOK)
	if len(*changed) != 5 {
		t.Fatalf("changed = %v", *changed)
	}
	data, err := os.ReadFile(path)
	must.NoErr(t, err)
	if text := string(data); strings.Contains(text, "secret") || strings.Contains(text, "work") || !strings.Contains(text, "# mine") || !strings.Contains(text, "gpt-test") {
		t.Fatalf("config after removal = %s", text)
	}
}

func TestTheFirstKeyCanHaveAnyName(t *testing.T) {
	_, live, handler, _ := keyFixture(t, "default_provider: chatgpt\n")
	listed := post(t, handler, `{"op":"add","type":"openai","provider":"work","api_key":"secret"}`, http.StatusOK)
	if p := find(t, listed, "work"); !p.Configured || p.Type != "openai" || has(listed, "openai") {
		t.Fatalf("listed = %+v", listed)
	}
	if c := choiceFor(live.Current(nil), "openai"); c.ID != "openai" || c.Ready {
		t.Fatalf("next choice = %+v", c)
	}
}

func TestRemovingAnEnvironmentKeyDisablesTheProvider(t *testing.T) {
	_, live, handler, _ := keyFixture(t, "default_provider: chatgpt\n")
	t.Setenv("VENICE_API_KEY", "from-env")
	if listed := post(t, handler, `{"op":"remove","provider":"venice"}`, http.StatusOK); has(listed, "venice") {
		t.Fatalf("still listed: %+v", listed)
	}
	if c := choiceFor(live.Current(nil), "venice"); c.ID != "venice" || !c.Ready {
		t.Fatalf("choice = %+v", c)
	}
	if p := find(t, post(t, handler, `{"op":"add","type":"venice"}`, http.StatusOK), "venice"); !p.Configured {
		t.Fatalf("added again = %+v", p)
	}
}

func TestCustomProvidersAreAddedFromJSONAndRemovedWhole(t *testing.T) {
	path, live, handler, changed := keyFixture(t, "# mine\nproviders:\n  other:\n    type: openai_compatible\n    base_url: https://other.example/v1\n")
	add := func(name, source string, want int) []Provider {
		t.Helper()
		body, err := json.Marshal(map[string]string{"op": "add", "type": "custom", "provider": name, "config": source})
		must.NoErr(t, err)
		return post(t, handler, string(body), want)
	}
	source := `{
	"type": "vllm", "url": "https://llm.example/v1/chat/completions", "api_key": "123", "model": "big", "fast_model": "",
	"headers": {"X-Site": "true"},
	"models": [{"id": "big", "reasoning_efforts": ["none", "low"], "default_reasoning_effort": "low"}]
}`
	for name, bad := range map[string]string{
		"a": `{"type": "vllm"`, "b": `[]`, "c": `{"type": "vllm"}`, "d": `{"type": "nope", "base_url": "https://x.example"}`,
		"e": `{"base_url": "https://x.example", "modle": "x"}`, "f": `{"base_url": "https://x.example", "proxy": {"url": "https://p.example"}}`,
		"g": `{"base_url": "https://x.example", "model": "a", "model": "b"}`, "": source, "Bad Name": source, "other": source, "openai": source,
	} {
		add(name, bad, http.StatusBadRequest)
	}
	if len(*changed) != 0 {
		t.Fatalf("a refused provider changed %v", *changed)
	}
	if p := find(t, add("mine", source, http.StatusOK), "mine"); !p.Configured || !p.Removable || !p.APIKey || p.Type != "vllm" {
		t.Fatalf("added = %+v", p)
	}
	if p := find(t, add("local", `{"base_url": "http://localhost:1234/v1"}`, http.StatusOK), "local"); !p.Configured || p.Type != "openai_compatible" {
		t.Fatalf("keyless = %+v", p)
	}
	loaded, err := config.Load()
	must.NoErr(t, err)
	for name, cfg := range map[string]*config.Config{"live": live.Current(nil), "saved": loaded} {
		pc := cfg.Providers["mine"]
		if pc.APIKey != "123" || pc.Model != "big" || pc.URL == "" || pc.Headers["x-site"]+pc.Headers["X-Site"] != "true" || len(pc.ModelConfigs) != 1 || pc.ModelConfigs[0].DefaultReasoningEffort != "low" {
			t.Errorf("%s = %+v", name, pc)
		}
	}
	post(t, handler, `{"op":"remove","provider":"mine"}`, http.StatusOK)
	if listed := post(t, handler, `{"op":"remove","provider":"local"}`, http.StatusOK); has(listed, "mine") || has(listed, "local") || !has(listed, "other") {
		t.Fatalf("after removal = %+v", listed)
	}
	data, err := os.ReadFile(path)
	must.NoErr(t, err)
	if text := string(data); !strings.Contains(text, "# mine") || !strings.Contains(text, "other.example") || strings.Contains(text, "llm.example") {
		t.Fatalf("config = %s", text)
	}
}

func TestTheDefaultProviderIsNotRemovedFromUnderChat(t *testing.T) {
	path, _, handler, _ := keyFixture(t, "default_provider: work\nproviders:\n  work:\n    type: openai\n    api_key: secret\n")
	before, err := os.ReadFile(path)
	must.NoErr(t, err)
	post(t, handler, `{"op":"remove","provider":"work"}`, http.StatusConflict)
	after, err := os.ReadFile(path)
	must.NoErr(t, err)
	if string(before) != string(after) {
		t.Fatalf("config changed: %s", after)
	}
}

func TestUpdateRejectsProvidersWithoutAKey(t *testing.T) {
	path := isolate(t, "")
	t.Setenv("PATH", t.TempDir())
	handler := &Handler{Live: &runtime.LiveConfig{}, Startup: &config.Config{}, Changed: func(string) { t.Fatal("reported a change") }}
	for _, body := range []string{
		`{"op":"edit","provider":"chatgpt","api_key":"secret"}`,
		`{"op":"edit","provider":"nope","api_key":"secret"}`,
		`{"op":"sign_in","provider":"openai"}`,
		`{"op":"sign_in","provider":"cursor-bin"}`,
		`{"op":"remove","provider":"chatgpt"}`,
		`{"op":"remove","provider":"openai"}`,
		`{"op":"add","type":"openai","provider":"openai"}`,
		`{"op":"add","type":"openai","provider":"work"}`,
		`{"op":"add","type":"openai","provider":"Work","api_key":"secret"}`,
		`{"op":"add","type":"cursor-bin"}`,
		`{"op":"add","type":"grok-bin"}`,
		`{"op":"reply_sign_in","provider":"agy-bin","code":" "}`,
		`{"op":"other"}`,
	} {
		post(t, handler, body, http.StatusBadRequest)
	}
	r := webtest.JSON(http.MethodPost, "/admin/providers", `{"op":"edit","provider":"openai","api_key":"secret"}`)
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

func TestReadSplitsAddedProvidersFromChoices(t *testing.T) {
	isolate(t, "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ANTHROPIC_API_KEY", "k")
	off := false
	cfg := &config.Config{Providers: map[string]config.ProviderConfig{
		"gemini": {APIKey: "$(exit 1)"},
		"venice": {Enabled: &off},
	}}
	var ids []string
	for _, p := range Added(cfg) {
		ids = append(ids, p.ID)
	}
	if !slices.Equal(ids, []string{"anthropic", "gemini"}) {
		t.Fatalf("added = %v", ids)
	}
	for kind, want := range map[string]Choice{
		"anthropic":  {ID: "anthropic-2", Type: "anthropic", APIKey: true},
		"openai":     {ID: "openai", Type: "openai", APIKey: true},
		"venice":     {ID: "venice", Type: "venice", APIKey: true},
		"chatgpt":    {ID: "chatgpt", Type: "chatgpt", SignIn: true},
		"claude-bin": {ID: "claude-bin", Type: "claude-bin", SignIn: true, InstallURL: "https://code.claude.com/docs/en/setup"},
		"grok-bin":   {ID: "grok-bin", Type: "grok-bin", SignIn: true, InstallURL: "https://docs.x.ai/build/overview#install"},
		"cursor-bin": {},
	} {
		if got := choiceFor(cfg, kind); got != want {
			t.Errorf("%s = %+v, want %+v", kind, got, want)
		}
	}
}

func TestReadIncludesEveryProviderChatOffers(t *testing.T) {
	isolate(t, "providers:\n  bedrock:\n    region: us-east-1\n  ollama:\n    model: m\n  work:\n    type: claude-bin\n  corp:\n    base_url: https://corp.example/v1\n    api_key: k\n")
	cfg, err := config.Load()
	must.NoErr(t, err)
	listed := Added(cfg)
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
}

func TestCustomProvidersFromTheConfigFileAreEditedAsJSON(t *testing.T) {
	path, live, handler, changed := keyFixture(t, `# top
providers:
  corp_llm:
    type: vllm
    url: https://llm.example/v1/chat/completions # the host
    api_key: secret-key
    model: big
    context_window: 500000
    headers:
      X-Site: secret-site
    models:
      - id: big
        reasoning_efforts: [none, low]
        default_reasoning_effort: low
  referenced:
    type: openai_compatible
    base_url: https://llm.example/v1
    api_key: ${CORP_KEY}
  work:
    type: openai
    api_key: secret-work
`)
	listed := post(t, handler, `{"op":"read"}`, http.StatusOK)
	if corp := find(t, listed, "corp_llm"); !corp.Custom || find(t, listed, "work").Custom {
		t.Fatalf("listed = %+v", listed)
	}
	readConfig := func(id string) string {
		t.Helper()
		body := `{"op":"read_config","provider":"` + id + `"}`
		w := webtest.Serve(handler.ServeHTTP, webtest.JSON(http.MethodPost, "/admin/providers", body))
		var custom CustomConfig
		must.NoErr(t, json.Unmarshal(w.Body.Bytes(), &custom))
		if strings.Contains(w.Body.String(), "secret-work") {
			t.Fatalf("shows another provider's key: %s", w.Body)
		}
		return custom.Config
	}
	want := `{
  "type": "vllm",
  "url": "https://llm.example/v1/chat/completions",
  "api_key": "secret-key",
  "model": "big",
  "context_window": 500000,
  "headers": {
    "X-Site": "secret-site"
  },
  "models": [
    {
      "id": "big",
      "reasoning_efforts": ["none", "low"],
      "default_reasoning_effort": "low"
    }
  ]
}`
	if got := readConfig("corp_llm"); got != want {
		t.Fatalf("config = %s", got)
	}
	if got := readConfig("referenced"); !strings.Contains(got, `"api_key": "${CORP_KEY}"`) {
		t.Fatalf("reference = %s", got)
	}
	post(t, handler, `{"op":"read_config","provider":"work"}`, http.StatusBadRequest)
	edit := func(name, source string, want int) []Provider {
		t.Helper()
		snapshot, err := handler.customConfig("corp_llm")
		must.NoErr(t, err)
		body, err := json.Marshal(map[string]string{"op": "edit", "provider": "corp_llm", "name": name, "config": source, "revision": snapshot.Revision})
		must.NoErr(t, err)
		return post(t, handler, string(body), want)
	}
	post(t, handler, `{"op":"edit","provider":"corp_llm","name":"Corp"}`, http.StatusOK)
	if len(*changed) != 0 {
		t.Fatalf("renaming restarted %v", *changed)
	}
	for _, bad := range []string{
		`{`, strings.Replace(want, "context_window", "context_windw", 1),
		strings.Replace(want, `"url": "https://llm.example/v1/chat/completions",`, "", 1),
	} {
		edit("Corp", bad, http.StatusBadRequest)
	}
	edited := strings.NewReplacer(`"big",`, `"bigger",`, "500000", "600000").Replace(want)
	if p := find(t, edit("Corp 2", edited, http.StatusOK), "corp_llm"); p.DisplayName != "Corp 2" || readConfig("corp_llm") != edited {
		t.Fatalf("edited = %+v", p)
	}
	loaded, err := config.Load()
	must.NoErr(t, err)
	for name, cfg := range map[string]*config.Config{"live": live.Current(nil), "saved": loaded} {
		pc := cfg.Providers["corp_llm"]
		if pc.APIKey != "secret-key" || pc.Model != "bigger" || pc.ContextWindow != 600000 || pc.DisplayName != "Corp 2" || pc.Headers["x-site"]+pc.Headers["X-Site"] != "secret-site" {
			t.Errorf("%s = %+v", name, pc)
		}
	}
	stale, err := handler.customConfig("corp_llm")
	must.NoErr(t, err)
	edit("Corp 2", strings.Replace(edited, `"secret-key"`, `"secret-new"`, 1), http.StatusOK)
	body, err := json.Marshal(Request{Op: "edit", Provider: "corp_llm", Config: stale.Config, Revision: stale.Revision})
	must.NoErr(t, err)
	post(t, handler, string(body), http.StatusConflict)
	if !strings.Contains(readConfig("corp_llm"), "secret-new") {
		t.Fatal("stale update overwrote rotated key on disk")
	}
	if key := liveKey(t, live, "corp_llm"); key != "secret-new" {
		t.Fatalf("live key = %q", key)
	}
	data, err := os.ReadFile(path)
	must.NoErr(t, err)
	if text := string(data); !strings.Contains(text, "# top") || !strings.Contains(text, "# the host") || !strings.Contains(text, "secret-work") {
		t.Fatalf("saved = %s", text)
	}
	post(t, handler, `{"op":"edit","provider":"work","config":"{}"}`, http.StatusBadRequest)
}

func TestRenamingChangesOnlyTheShownName(t *testing.T) {
	path, live, handler, changed := keyFixture(t, "default_provider: work\nproviders:\n  work:\n    type: openai\n    api_key: k\n")
	t.Setenv("VENICE_API_KEY", "from-env")
	rename := func(id, name string, want int) []Provider {
		return post(t, handler, `{"op":"edit","provider":"`+id+`","name":"`+name+`"}`, want)
	}
	if p := find(t, rename("work", " My Work ", http.StatusOK), "work"); p.DisplayName != "My Work" || !p.Configured {
		t.Fatalf("renamed = %+v", p)
	}
	rename("venice", "Home", http.StatusOK)
	for _, name := range []string{"work", "my work", "OpenAI", strings.Repeat("x", 65), `a\nb`} {
		rename("venice", name, http.StatusBadRequest)
	}
	rename("missing", "x", http.StatusBadRequest)
	post(t, handler, `{"op":"add","type":"openai","provider":"home","api_key":"k2"}`, http.StatusBadRequest)
	loaded, err := config.Load()
	must.NoErr(t, err)
	for _, cfg := range []*config.Config{live.Current(nil), loaded} {
		if cfg.DefaultProvider != "work" || cfg.Providers["work"].DisplayName != "My Work" || cfg.Providers["venice"].DisplayName != "Home" {
			t.Fatalf("providers = %+v", cfg.Providers)
		}
	}
	if len(*changed) != 0 {
		t.Fatalf("renaming restarted %v", *changed)
	}
	if p := find(t, rename("work", "", http.StatusOK), "work"); p.DisplayName != "" || !p.Configured {
		t.Fatalf("name cleared = %+v", p)
	}
	loaded, err = config.Load()
	must.NoErr(t, err)
	if name := loaded.Providers["work"].DisplayName; name != "" {
		t.Fatalf("saved name = %q", name)
	}
	post(t, handler, `{"op":"remove","provider":"venice"}`, http.StatusOK)
	data, err := os.ReadFile(path)
	must.NoErr(t, err)
	if strings.Contains(string(data), "display_name") {
		t.Fatalf("names left behind: %s", data)
	}
}
