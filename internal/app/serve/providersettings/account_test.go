package providersettings

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm/providerusage"
	"github.com/term-llm/term-llm/internal/testutil/must"
	"github.com/term-llm/term-llm/internal/testutil/webtest"
)

func TestEachAccountReportsItsOwnNameAndLimits(t *testing.T) {
	path, _, handler, _ := keyFixture(t, "providers:\n  work:\n    type: chatgpt\n    account: work\n  openai:\n    api_key: secret\n")
	for name, email := range map[string]string{"chatgpt_oauth.json": "me@example.com", "chatgpt_oauth.work.json": "work@example.com"} {
		claims := base64.RawURLEncoding.EncodeToString([]byte(`{"https://api.openai.com/profile":{"email":"` + email + `"}}`))
		creds, err := json.Marshal(map[string]any{"access_token": "h." + claims + ".s", "refresh_token": "r", "expires_at": time.Now().Add(time.Hour).Unix()})
		must.NoErr(t, err)
		must.NoErr(t, os.WriteFile(filepath.Join(filepath.Dir(path), name), creds, 0o600))
	}
	reset := time.Now().Add(time.Hour).Truncate(time.Second)
	handler.Usage = func(_ context.Context, _ *config.Config, id string) (*providerusage.Report, error) {
		if id != "work" {
			return nil, errors.New("secret failure")
		}
		return &providerusage.Report{Limits: []providerusage.Limit{
			{Name: "Codex", PrimaryWindow: &providerusage.Window{UsedPercent: 41.6, DurationMinutes: 300, ResetsAt: reset}, SecondaryWindow: &providerusage.Window{PercentUnknown: true}},
			{Name: "Weekly usage", PrimaryWindow: &providerusage.Window{Label: "1 week window", UsedPercent: 130, Detail: "$3 of $2"}},
		}}, nil
	}
	for id, want := range map[string]Account{
		"chatgpt": {Name: "me@example.com", Limits: []Limit{}},
		"work": {Name: "work@example.com", Limits: []Limit{
			{Name: "Codex · 5 hour window", UsedPercent: 41.6, ResetsAt: reset.Unix(), Group: "Codex", DurationMinutes: 300},
			{Name: "Weekly usage", UsedPercent: 100, Detail: "$3 of $2", Group: "Weekly usage", Label: "1 week window"},
		}},
		"openai":  {Limits: []Limit{}},
		"missing": {Limits: []Limit{}},
	} {
		before := time.Now().Unix()
		w := webtest.Serve(handler.ServeHTTP, webtest.JSON(http.MethodPost, "/admin/providers", `{"op":"read_account","provider":"`+id+`"}`))
		var got Account
		must.NoErr(t, json.Unmarshal(w.Body.Bytes(), &got))
		if id == "work" {
			if got.SnapshotAt < before || got.SnapshotAt > time.Now().Unix() {
				t.Errorf("snapshot_at = %d", got.SnapshotAt)
			}
			got.SnapshotAt = 0
		} else if strings.Contains(w.Body.String(), "snapshot_at") {
			t.Errorf("%s has a snapshot without usage: %s", id, w.Body)
		}
		if w.Code != http.StatusOK || !reflect.DeepEqual(got, want) || strings.Contains(w.Body.String(), "secret") {
			t.Errorf("%s = %d %s", id, w.Code, w.Body)
		}
	}
}

func TestLimitsDescribeTheirWindows(t *testing.T) {
	window := func(used float64) *providerusage.Window {
		return &providerusage.Window{Label: " 1 week window ", UsedPercent: used, DurationMinutes: 10080}
	}
	unknown := &providerusage.Window{PercentUnknown: true}
	shown := func(name, group string, used float64, reached, groupReached bool) Limit {
		return Limit{Name: name, Group: group, Label: "1 week window", UsedPercent: used, DurationMinutes: 10080, LimitReached: reached, GroupReached: groupReached}
	}
	for name, tc := range map[string]struct {
		limit providerusage.Limit
		want  []Limit
	}{
		"single window reached below 100": {
			providerusage.Limit{ID: "weekly", Name: " Weekly ", LimitReached: true, PrimaryWindow: window(99.4)},
			[]Limit{shown("Weekly", "Weekly", 99.4, true, false)},
		},
		"only secondary window reached": {
			providerusage.Limit{Name: "Weekly", LimitReached: true, SecondaryWindow: window(100)},
			[]Limit{shown("Weekly", "Weekly", 100, true, false)},
		},
		"full but not reached": {
			providerusage.Limit{Name: "Weekly", PrimaryWindow: window(100)},
			[]Limit{shown("Weekly", "Weekly", 100, false, false)},
		},
		"reached flag shared by two windows": {
			providerusage.Limit{ID: "codex", LimitReached: true, PrimaryWindow: window(-1), SecondaryWindow: window(100)},
			[]Limit{shown("1 week window", "codex", 0, false, true), shown("1 week window", "codex", 100, false, true)},
		},
		"reached flag may belong to the unmeasured window": {
			providerusage.Limit{Name: "Codex", LimitReached: true, PrimaryWindow: window(12.345), SecondaryWindow: unknown},
			[]Limit{shown("Codex · 1 week window", "Codex", 12.345, false, true)},
		},
		"unmeasured": {
			providerusage.Limit{Name: "Codex", LimitReached: true, PrimaryWindow: unknown},
			[]Limit{},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := limits(&providerusage.Report{Limits: []providerusage.Limit{tc.limit}}); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("limits = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAccountSnapshotKeepsAnEarlierReadingsTime(t *testing.T) {
	_, _, handler, _ := keyFixture(t, "providers:\n  openai:\n    api_key: secret\n")
	observed := time.Now().Add(-2 * time.Hour)
	handler.Usage = func(context.Context, *config.Config, string) (*providerusage.Report, error) {
		return &providerusage.Report{ObservedAt: observed}, nil
	}
	if got := handler.account(t.Context(), "openai"); got.SnapshotAt != observed.Unix() {
		t.Errorf("snapshot_at = %d, want %d", got.SnapshotAt, observed.Unix())
	}
}
