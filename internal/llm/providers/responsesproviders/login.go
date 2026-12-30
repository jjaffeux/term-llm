package responsesproviders

import (
	"errors"
	"fmt"
)

// ErrSignInRequired reports a missing, expired, or rejected login when NoLogin is set.
var ErrSignInRequired = errors.New("sign in required")

func login[C any](noLogin bool, account string, prompt func() (*C, error)) (*C, error) {
	if noLogin {
		return nil, ErrSignInRequired
	}
	if account != "" {
		return nil, fmt.Errorf("account %q is signed out; sign in from Settings → Providers in the web UI: %w", account, ErrSignInRequired)
	}
	return prompt()
}
