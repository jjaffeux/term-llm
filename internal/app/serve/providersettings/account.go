package providersettings

import (
	"cmp"
	"context"
	"strings"
	"sync"
	"time"

	"github.com/term-llm/term-llm/internal/app/clilogin"
	"github.com/term-llm/term-llm/internal/app/providers"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/credentials"
	"github.com/term-llm/term-llm/internal/llm/providerusage"
	"github.com/term-llm/term-llm/internal/oauth"
)

const accountTimeout = 45 * time.Second

type Account struct {
	Name   string  `json:"name,omitempty"`
	Limits []Limit `json:"limits"`
	// SnapshotAt is when the limits were measured, in Unix seconds.
	SnapshotAt int64 `json:"snapshot_at,omitzero"`
}

type Limit struct {
	Name        string  `json:"name"`
	UsedPercent float64 `json:"used_percent"`
	Detail      string  `json:"detail,omitempty"`
	ResetsAt    int64   `json:"resets_at,omitzero"`
	// Group is shared by the windows of one provider limit.
	Group           string `json:"group,omitempty"`
	Label           string `json:"label,omitempty"`
	DurationMinutes int    `json:"duration_minutes,omitzero"`
	// With multiple windows, the provider's flag may not identify which one ran out.
	LimitReached bool `json:"limit_reached,omitzero"`
	GroupReached bool `json:"group_reached,omitzero"`
}

func (h *Handler) account(ctx context.Context, id string) Account {
	account := Account{Limits: []Limit{}}
	cfg := h.config()
	p, ok := addedProvider(cfg, id)
	if !ok || !p.Configured {
		return account
	}
	ctx, cancel := context.WithTimeout(ctx, accountTimeout)
	defer cancel()
	var lookups sync.WaitGroup
	if h.Usage != nil {
		lookups.Go(func() {
			if report, err := h.Usage(ctx, cfg, id); err == nil && report != nil {
				measured := report.ObservedAt
				if measured.IsZero() {
					measured = time.Now()
				}
				account.Limits, account.SnapshotAt = limits(report), measured.Unix()
			}
		})
	}
	lookups.Go(func() { account.Name, _ = accountName(ctx, config.ProviderType(p.Type), cfg.Providers[id]) })
	lookups.Wait()
	return account
}

func limits(report *providerusage.Report) []Limit {
	listed := []Limit{}
	for _, limit := range report.Limits {
		group := cmp.Or(strings.TrimSpace(limit.Name), strings.TrimSpace(limit.ID))
		// An unmeasured window still counts: it may be the exhausted one.
		single := (limit.PrimaryWindow == nil) != (limit.SecondaryWindow == nil)
		for _, window := range []*providerusage.Window{limit.PrimaryWindow, limit.SecondaryWindow} {
			if window == nil || window.PercentUnknown {
				continue
			}
			name := strings.TrimSpace(limit.Name)
			if window.Label == "" || limit.PrimaryWindow != nil && limit.SecondaryWindow != nil {
				name = strings.TrimPrefix(name+" · "+window.Name(), " · ")
			}
			shown := Limit{
				Name:            name,
				UsedPercent:     min(100, max(0, window.UsedPercent)),
				Detail:          window.Detail,
				Group:           group,
				Label:           strings.TrimSpace(window.Label),
				DurationMinutes: max(0, window.DurationMinutes),
				LimitReached:    limit.LimitReached && single,
				GroupReached:    limit.LimitReached && !single,
			}
			if !window.ResetsAt.IsZero() {
				shown.ResetsAt = window.ResetsAt.Unix()
			}
			listed = append(listed, shown)
		}
	}
	return listed
}

func accountName(ctx context.Context, kind config.ProviderType, entry config.ProviderConfig) (string, error) {
	if providers.Proxied(entry) {
		return "", nil
	}
	switch kind {
	case config.ProviderTypeChatGPT:
		creds, err := credentials.GetChatGPTAccount(entry.Account)
		if err != nil {
			return "", err
		}
		return oauth.ChatGPTEmail(creds.AccessToken), nil
	case config.ProviderTypeCopilot:
		creds, err := credentials.GetCopilotAccount(entry.Account)
		if err != nil {
			return "", err
		}
		return oauth.NewCopilotDeviceClient(nil).Username(ctx, creds.AccessToken)
	case config.ProviderTypeGrok:
		creds, err := credentials.GetGrokAccount(entry.Account)
		if err != nil || creds.IsExpired() {
			return "", err
		}
		return oauth.NewGrokOAuthClient(nil).Email(ctx, creds.AccessToken)
	case config.ProviderTypeClaudeBin:
		if len(entry.Env) == 0 {
			return clilogin.ClaudeEmail(ctx)
		}
	}
	return "", nil
}
