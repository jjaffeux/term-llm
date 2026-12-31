package providersettings

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/testutil/must"
)

func BenchmarkProviderSettings(b *testing.B) {
	var file strings.Builder
	file.WriteString("providers:\n  work:\n    type: openai\n    api_key: test\n")
	for i := range 30 {
		fmt.Fprintf(&file, "  local%d:\n    base_url: http://localhost:%d/v1\n    model: local\n", i, 8000+i)
	}
	isolate(b, file.String())
	b.Setenv("PATH", b.TempDir())
	cfg, err := config.Load()
	must.NoErr(b, err)
	h := &Handler{Startup: cfg}
	b.Run("status", func(b *testing.B) {
		for b.Loop() {
			h.status()
		}
	})
	b.Run("lookup", func(b *testing.B) {
		for b.Loop() {
			h.added("work")
		}
	})
}

func TestConfigDiscoveryCanEnableAmbientKey(t *testing.T) {
	_, _, h, _ := keyFixture(t, "provider_discovery: config\n")
	t.Setenv("VENICE_API_KEY", "from-env")
	if has(Added(h.config()), "venice") {
		t.Fatal("provider not offered by chat was listed as added")
	}
	if c := choiceFor(h.config(), "venice"); c.ID != "venice" || !c.Ready {
		t.Fatalf("cannot enable environment key: %+v", c)
	}
	post(t, h, `{"op":"add","type":"venice"}`, http.StatusOK)
	if !h.config().ProviderDeclared("venice") || !has(Added(h.config()), "venice") {
		t.Fatal("provider missing after enabling it")
	}
}
