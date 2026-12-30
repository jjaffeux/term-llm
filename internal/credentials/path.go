package credentials

import (
	"path/filepath"
	"strings"

	"github.com/term-llm/term-llm/internal/config"
)

// Dir selects native OAuth storage: environment override, YAML, then config directory.
func Dir() (string, error) {
	return config.NativeCredentialsDir()
}

func credentialPath(name, account string) (string, error) {
	if err := config.ValidateAccountName(account); err != nil {
		return "", err
	}
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	if account != "" {
		name = strings.TrimSuffix(name, ".json") + "." + account + ".json"
	}
	return filepath.Join(dir, name), nil
}
