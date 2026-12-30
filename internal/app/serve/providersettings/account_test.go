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
			{Name: "Codex · 5 hour window", UsedPercent: 42, ResetsAt: reset.Unix()},
			{Name: "Weekly usage", UsedPercent: 100, Detail: "$3 of $2"},
		}},
		"openai":  {Limits: []Limit{}},
		"missing": {Limits: []Limit{}},
	} {
		w := webtest.Serve(handler.ServeHTTP, webtest.JSON(http.MethodPost, "/admin/providers", `{"op":"read_account","provider":"`+id+`"}`))
		var got Account
		must.NoErr(t, json.Unmarshal(w.Body.Bytes(), &got))
		if w.Code != http.StatusOK || !reflect.DeepEqual(got, want) || strings.Contains(w.Body.String(), "secret") {
			t.Errorf("%s = %d %s", id, w.Code, w.Body)
		}
	}
}
