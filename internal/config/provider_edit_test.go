package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/term-llm/term-llm/internal/testutil/must"
)

func TestProviderEditsUseActiveYML(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	path := writeTestConfig(t, home, "# keep\ndefault_provider: work\nproviders:\n  work:\n    type: openai\n    model: original\n")
	active := filepath.Join(filepath.Dir(path), "config.yml")
	must.NoErr(t, os.Rename(path, active))
	_, err := EditProvider("work", ProviderEdit{DisplayName: new("Team")})
	must.NoErr(t, err)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("created a shadowing config.yaml")
	}
	data, err := os.ReadFile(active)
	must.NoErr(t, err)
	if text := string(data); !strings.Contains(text, "# keep") || !strings.Contains(text, "display_name: Team") || !strings.Contains(text, "model: original") {
		t.Fatalf("updated config.yml = %s", data)
	}
}

func TestProviderEditsPreserveSharedYAML(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	const content = "providers:\n  original: &shared\n    type: openai\n    model: original\n  copy: *shared\n"
	for _, id := range []string{"original", "copy"} {
		path := writeTestConfig(t, home, content)
		if _, err := EditProvider(id, ProviderEdit{DisplayName: new("Team")}); err == nil {
			t.Errorf("edited shared entry %s", id)
		}
		if _, err := RemoveProvider(id); err == nil {
			t.Errorf("removed shared entry %s", id)
		}
		data, err := os.ReadFile(path)
		must.NoErr(t, err)
		if string(data) != content {
			t.Errorf("modified shared config: %s", data)
		}
	}
}
