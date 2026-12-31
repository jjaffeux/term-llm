package providersettings

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/term-llm/term-llm/internal/app/proxy/deviceflow"
	"github.com/term-llm/term-llm/internal/app/runtime"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/credentials"
	"github.com/term-llm/term-llm/internal/oauth"
	"github.com/term-llm/term-llm/internal/testutil/must"
)

type issuer struct {
	approve chan error
	stopped int
}

func (i *issuer) start(_ context.Context, kind string, _ http.RoundTripper) (deviceflow.Challenge, deviceflow.Poll, error) {
	return deviceflow.Challenge{VerificationURL: "https://issuer.example/device", UserCode: "ABCD-1234"}, func(ctx context.Context) (deviceflow.Credentials, error) {
		select {
		case err := <-i.approve:
			return deviceflow.Credentials{AccessToken: "secret-access", RefreshToken: "secret-refresh", GitHubToken: "secret-github", AccountID: "me", ExpiresAt: time.Now().Add(time.Hour).Unix()}, err
		case <-ctx.Done():
			i.stopped++
			return deviceflow.Credentials{}, ctx.Err()
		}
	}, nil
}

func signInFixture(t *testing.T) (*issuer, *runtime.LiveConfig, *Handler, *[]string) {
	t.Helper()
	isolate(t, "provider_discovery: config\n")
	cfg, err := config.Load()
	must.NoErr(t, err)
	server, live, changed := &issuer{approve: make(chan error)}, &runtime.LiveConfig{}, new([]string)
	handler := &Handler{Live: live, Startup: cfg, Changed: func(name string) { *changed = append(*changed, name) }, start: server.start}
	return server, live, handler, changed
}

func TestSignInSavesTheLoginAndEnablesTheProvider(t *testing.T) {
	for id, token := range map[string]func() (string, error){
		"chatgpt": func() (string, error) { c, err := credentials.GetChatGPTCredentials(); return c.RefreshToken, err },
		"grok":    func() (string, error) { c, err := credentials.GetGrokCredentials(); return c.RefreshToken, err },
		"copilot": func() (string, error) { c, err := credentials.GetCopilotCredentials(); return c.AccessToken, err },
	} {
		t.Run(id, func(t *testing.T) {
			server, live, handler, changed := signInFixture(t)
			synctest.Test(t, func(t *testing.T) {
				server.approve = make(chan error)
				p := find(t, post(t, handler, `{"op":"add","type":"`+id+`"}`, http.StatusOK), id)
				if p.Configured || p.SignInCode != "ABCD-1234" || p.SignInURL != "https://issuer.example/device" {
					t.Fatalf("pending = %+v", p)
				}
				server.approve <- nil
				synctest.Wait()
				p = find(t, post(t, handler, `{"op":"read"}`, http.StatusOK), id)
				if !p.Configured || p.SignInCode != "" || p.Error != "" {
					t.Fatalf("signed in = %+v", p)
				}
			})
			got, err := token()
			must.NoErr(t, err)
			if want := map[bool]string{true: "secret-github", false: "secret-refresh"}[id == "copilot"]; got != want {
				t.Fatalf("saved token = %q, want %q", got, want)
			}
			loaded, err := config.Load()
			must.NoErr(t, err)
			if !loaded.ProviderDeclared(id) || !live.Current(nil).ProviderDeclared(id) || len(*changed) != 1 {
				t.Fatalf("provider not enabled; changed = %v", *changed)
			}
		})
	}
}

func TestASecondAccountHasItsOwnLogin(t *testing.T) {
	for _, id := range []string{"chatgpt", "copilot", "grok"} {
		t.Run(id, func(t *testing.T) {
			server, live, handler, _ := signInFixture(t)
			expires := time.Now().Add(time.Hour).Unix()
			must.NoErr(t, deviceLogins[id].save("", deviceflow.Credentials{AccessToken: "shared", RefreshToken: "shared", GitHubToken: "shared", AccountID: "me", ExpiresAt: expires}))
			must.NoErr(t, handler.update(id, config.ProviderEdit{Enabled: new(true)}))
			synctest.Test(t, func(t *testing.T) {
				server.approve = make(chan error)
				p := find(t, post(t, handler, `{"op":"add","type":"`+id+`","provider":"work"}`, http.StatusOK), "work")
				if p.Configured || p.Type != id || p.SignInCode != "ABCD-1234" {
					t.Fatalf("pending = %+v", p)
				}
				post(t, handler, `{"op":"cancel_sign_in","provider":"work"}`, http.StatusOK)
				synctest.Wait()
				if listed := post(t, handler, `{"op":"read"}`, http.StatusOK); has(listed, "work") || live.Current(nil).ProviderDeclared("work") {
					t.Fatalf("cancelled account was added: %+v", listed)
				}
				post(t, handler, `{"op":"add","type":"`+id+`","provider":"work"}`, http.StatusOK)
				server.approve <- nil
				synctest.Wait()
			})
			if p := find(t, post(t, handler, `{"op":"read"}`, http.StatusOK), "work"); !p.Configured || !p.Removable {
				t.Fatalf("signed in = %+v", p)
			}
			loaded, err := config.Load()
			must.NoErr(t, err)
			if work := loaded.Providers["work"]; string(work.Type) != id || work.Account != "work" {
				t.Fatalf("saved entry = %+v", work)
			}
			listed := post(t, handler, `{"op":"remove","provider":"work"}`, http.StatusOK)
			if has(listed, "work") || !find(t, listed, id).Configured {
				t.Fatalf("after signing out of work = %+v", listed)
			}
			if listed := post(t, handler, `{"op":"remove","provider":"`+id+`"}`, http.StatusOK); has(listed, id) {
				t.Fatalf("after signing out of %s = %+v", id, listed)
			}
			dir, err := credentials.Dir()
			must.NoErr(t, err)
			if left, _ := filepath.Glob(filepath.Join(dir, "*_oauth*.json")); len(left) != 0 {
				t.Fatalf("logins left behind: %v", left)
			}
		})
	}
}

func TestSignInCanFailBeCancelledAndExpire(t *testing.T) {
	isolate(t, "")
	synctest.Test(t, func(t *testing.T) {
		server, done := &issuer{approve: make(chan error)}, make(chan struct{})
		handler := &Handler{Live: &runtime.LiveConfig{}, Startup: &config.Config{}, Shutdown: done, Changed: func(string) { t.Error("reported a change") }, start: server.start}
		begin := func() { post(t, handler, `{"op":"add","type":"grok"}`, http.StatusOK) }
		grok := func() Provider { return find(t, post(t, handler, `{"op":"read"}`, http.StatusOK), "grok") }

		begin()
		server.approve <- oauth.ErrGrokAccessDenied
		synctest.Wait()
		if p := grok(); p.Error != "Grok sign-in was declined; start again" || p.SignInCode != "" {
			t.Fatalf("declined = %+v", p)
		}

		begin()
		begin()
		synctest.Wait()
		if server.stopped != 1 {
			t.Fatal("restarting left the first attempt polling")
		}
		post(t, handler, `{"op":"cancel_sign_in","provider":"grok"}`, http.StatusOK)
		synctest.Wait()
		if listed := post(t, handler, `{"op":"read"}`, http.StatusOK); server.stopped != 2 || has(listed, "grok") {
			t.Fatalf("cancelled = %+v", listed)
		}

		begin()
		time.Sleep(signInLifetime + time.Second)
		synctest.Wait()
		if p := grok(); p.Error != "Grok sign-in expired; start again" {
			t.Fatalf("expired = %+v", p)
		}

		begin()
		close(done)
		synctest.Wait()
		if server.stopped != 4 {
			t.Fatal("shutdown left a sign-in polling")
		}
	})
	if credentials.GrokCredentialsExist() {
		t.Fatal("an unfinished sign-in was saved")
	}
}

func TestSignInReportsAStartFailure(t *testing.T) {
	isolate(t, "")
	handler := &Handler{Live: &runtime.LiveConfig{}, Startup: &config.Config{}, start: func(context.Context, string, http.RoundTripper) (deviceflow.Challenge, deviceflow.Poll, error) {
		return deviceflow.Challenge{}, nil, errors.New("secret reply")
	}}
	post(t, handler, `{"op":"add","type":"chatgpt"}`, http.StatusBadGateway)
}

func TestNamedLoginDoesNotOverwriteOrClearAnotherAlias(t *testing.T) {
	_, _, h, _ := keyFixture(t, "providers:\n  first:\n    type: chatgpt\n    account: work\n  second:\n    type: chatgpt\n    account: work\n")
	must.NoErr(t, deviceLogins["chatgpt"].save("work", deviceflow.Credentials{AccessToken: "old", RefreshToken: "old", ExpiresAt: time.Now().Add(time.Hour).Unix()}))
	h.start = func(context.Context, string, http.RoundTripper) (deviceflow.Challenge, deviceflow.Poll, error) {
		return deviceflow.Challenge{}, nil, errors.New("unexpected sign-in")
	}
	if status, _ := h.add(t.Context(), Request{Type: "chatgpt", Provider: "work"}); status != http.StatusBadRequest {
		t.Errorf("add to occupied account returned %d", status)
	}
	if p, _ := h.added("first"); p.SignOut {
		t.Error("offered to sign out of a shared account")
	}
	post(t, h, `{"op":"remove","provider":"first"}`, http.StatusOK)
	if !credentials.ChatGPTAccountExists("work") {
		t.Fatal("removed the remaining alias's login")
	}
	if p, _ := h.added("second"); !p.SignOut || !p.Configured {
		t.Errorf("remaining alias = %+v", p)
	}
}

func TestCancelSignInDuringStart(t *testing.T) {
	_, _, h, _ := signInFixture(t)
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		polled := false
		h.start = func(ctx context.Context, _ string, _ http.RoundTripper) (deviceflow.Challenge, deviceflow.Poll, error) {
			close(entered)
			<-release
			return deviceflow.Challenge{VerificationURL: "https://issuer.example"}, func(ctx context.Context) (deviceflow.Credentials, error) {
				polled = true
				return deviceflow.Credentials{}, context.Canceled
			}, nil
		}
		go func() { _, _ = h.beginSignIn(t.Context(), "chatgpt", login{kind: "chatgpt"}) }()
		<-entered
		h.cancelSignIn("chatgpt")
		close(release)
		synctest.Wait()
		if polled || has(h.status().Providers, "chatgpt") {
			t.Fatal("cancelled challenge was published or polled")
		}
	})
}
