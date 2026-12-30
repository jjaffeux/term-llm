//go:build !windows && !js

package providersettings

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/term-llm/term-llm/internal/app/runtime"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/testutil/must"
)

const waitForApproval = `while [ ! -e "$HOME/approved" ]; do sleep 0.02; done
`

const vibeDeviceLogin = `[ "$VIBE_CLI_OIDC_FLOW" = device ] || exit 9
expect() { read -r line; case "$line" in *"$1"*) ;; *) exit 9 ;; esac; }
expect '"_meta":{"browser-auth-delegated":true}'
echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}'
expect '"_meta":{"action":"start"}'
echo '{"jsonrpc":"2.0","id":2,"result":{"_meta":{"browser-auth-delegated":{"attemptId":"a1","signInUrl":"https://auth.mistral.ai/device?user_code=WXYZ-1234","userCode":"WXYZ-1234"}}}}'
expect '"_meta":{"action":"complete","attemptId":"a1"}'
`

func cliFixture(t *testing.T) (handler *Handler, home string) {
	t.Helper()
	isolate(t, "")
	home = os.Getenv("HOME")
	t.Setenv("PATH", filepath.Join(home, "bin")+":/usr/bin:/bin")
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("GROK_AUTH_PATH", "")
	must.NoErr(t, os.MkdirAll(filepath.Join(home, "bin"), 0o700))
	must.NoErr(t, os.MkdirAll(filepath.Join(home, ".grok"), 0o700))
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	return &Handler{Live: &runtime.LiveConfig{}, Startup: &config.Config{}, Shutdown: done, Changed: func(string) {}}, home
}

func install(t *testing.T, home, name, script string) {
	t.Helper()
	must.NoErr(t, os.WriteFile(filepath.Join(home, "bin", name), []byte("#!/bin/sh\n"+script), 0o700))
}

func signInOp(handler *Handler, id string) string {
	if has(Added(handler.config()), id) {
		return `{"op":"sign_in","provider":"` + id + `"}`
	}
	return `{"op":"add","type":"` + id + `"}`
}

func waitForSignIn(t *testing.T, handler *Handler, id string) Provider {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if p := find(t, post(t, handler, `{"op":"read"}`, http.StatusOK), id); p.SignInURL == "" {
			return p
		}
	}
	t.Fatalf("%s sign-in never finished", id)
	return Provider{}
}

func TestInstallingACommandReplacesTheInstallLinkWithSignIn(t *testing.T) {
	handler, home := cliFixture(t)
	must.NoErr(t, os.WriteFile(filepath.Join(home, ".grok", "auth.json"), []byte("{}"), 0o600))
	if c := choiceFor(handler.config(), "grok-bin"); c.InstallURL == "" || has(Added(handler.config()), "grok-bin") {
		t.Fatalf("missing = %+v", c)
	}
	install(t, home, "grok", "")
	if p := find(t, Added(handler.config()), "grok-bin"); !p.SignIn || !p.Configured {
		t.Fatalf("installed = %+v", p)
	}
	must.NoErr(t, os.Remove(filepath.Join(home, ".grok", "auth.json")))
	if c := choiceFor(handler.config(), "grok-bin"); c.InstallURL != "" || !c.SignIn || c.ID != "grok-bin" {
		t.Fatalf("signed out = %+v", c)
	}
}

func TestSignInRunsTheCommandsOwnLogin(t *testing.T) {
	for _, test := range []struct {
		id, command, script, url, code, reply string
	}{
		{
			id: "grok-bin", command: "grok", url: "https://cursor.com/api/auth/login?uuid=AB12-CD34-x",
			script: `[ "$*" = "login --device-auth" ] || exit 9
printf 'Open this URL in a browser to sign in:\n\n  https://cursor.com/api/auth/login?uuid=AB12-CD34-x\n\n'
` + waitForApproval + `echo '{}' > "$HOME/.grok/auth.json"`,
		},
		{
			id: "grok-bin", command: "grok", url: "https://accounts.x.ai/device", code: "WXYZ-1234",
			script: `printf '\033[1mhttps://accounts.x.ai/device\033[0m\n'; printf 'Code: WXYZ-1234\n'
` + waitForApproval + `echo '{}' > "$HOME/.grok/auth.json"`,
		},
		{
			id: "agy-bin", command: "agy", url: "https://accounts.google.com/o/oauth2/auth?state=x", reply: "4/code",
			script: `[ "$1 $2" = "acp --login" ] || exit 9
printf '  https://accounts.google.com/o/oauth2/auth?state=x\n\nThen paste the authorization code:\n'
read -r pasted; [ "$pasted" = 4/code ]`,
		},
		{
			id: "vibe-bin", command: "vibe-acp", url: "https://auth.mistral.ai/device?user_code=WXYZ-1234", code: "WXYZ-1234",
			script: vibeDeviceLogin + waitForApproval + `echo '{"jsonrpc":"2.0","id":3,"result":{"_meta":{"browser-auth-delegated":{"status":"completed"}}}}'
sleep 30`,
		},
	} {
		t.Run(test.command+test.code, func(t *testing.T) {
			handler, home := cliFixture(t)
			install(t, home, test.command, test.script)
			p := find(t, post(t, handler, signInOp(handler, test.id), http.StatusOK), test.id)
			if p.SignInURL != test.url || p.SignInCode != test.code || p.SignInReply != (test.reply != "") {
				t.Fatalf("pending = %+v", p)
			}
			if test.reply != "" {
				post(t, handler, `{"op":"reply_sign_in","provider":"`+test.id+`","code":" `+test.reply+` "}`, http.StatusOK)
			} else {
				post(t, handler, `{"op":"reply_sign_in","provider":"`+test.id+`","code":"x"}`, http.StatusConflict)
				must.NoErr(t, os.WriteFile(filepath.Join(home, "approved"), nil, 0o600))
			}
			if p := waitForSignIn(t, handler, test.id); !p.Configured || p.Error != "" {
				t.Fatalf("signed in = %+v", p)
			}
		})
	}
}

func TestVibeSignInReportsARefusal(t *testing.T) {
	handler, home := cliFixture(t)
	install(t, home, "vibe-acp", vibeDeviceLogin+waitForApproval+`echo '{"jsonrpc":"2.0","id":3,"error":{"code":-32600,"message":"denied"}}'
sleep 30`)
	post(t, handler, signInOp(handler, "vibe-bin"), http.StatusOK)
	must.NoErr(t, os.WriteFile(filepath.Join(home, "approved"), nil, 0o600))
	if p := waitForSignIn(t, handler, "vibe-bin"); p.Error == "" {
		t.Fatalf("refused = %+v", p)
	}
}

func TestSignInReportsACommandThatCannotFinish(t *testing.T) {
	handler, home := cliFixture(t)
	begin := func(want int) { post(t, handler, signInOp(handler, "grok-bin"), want) }

	install(t, home, "grok", "exit 1")
	begin(http.StatusBadGateway)

	install(t, home, "grok", "echo 'https://accounts.x.ai/login'\nexit 0")
	begin(http.StatusOK)
	if p := waitForSignIn(t, handler, "grok-bin"); p.Error != "Signed in, but grok-bin cannot use this login" {
		t.Fatalf("unusable login = %+v", p)
	}

	install(t, home, "grok", "echo 'https://accounts.x.ai/login'\n"+`echo $$ > "$HOME/pid"`+"\n"+waitForApproval)
	begin(http.StatusOK)
	post(t, handler, `{"op":"cancel_sign_in","provider":"grok-bin"}`, http.StatusOK)
	if listed := post(t, handler, `{"op":"read"}`, http.StatusOK); has(listed, "grok-bin") {
		t.Fatalf("cancelled = %+v", listed)
	}
}

func TestSignOutRunsTheCommandsOwnLogout(t *testing.T) {
	for _, test := range []struct{ id, command, logout string }{
		{"grok-bin", "grok", `[ "$*" = logout ] && rm "$HOME/.grok/auth.json"`},
		{"claude-bin", "claude", `[ "$*" = "auth logout" ]`},
		{"agy-bin", "agy", `if [ "$1" = acp ]; then echo 'https://accounts.google.com/auth'; exit 0; fi
[ "$*" = logout ]`},
		{"vibe-bin", "vibe-acp", `read -r line; echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}'
read -r line; case "$line" in *'"method":"logout"'*) ;; *) exit 9 ;; esac
echo '{"jsonrpc":"2.0","id":2,"result":{}}'
sleep 30`},
	} {
		t.Run(test.id, func(t *testing.T) {
			handler, home := cliFixture(t)
			must.NoErr(t, os.WriteFile(filepath.Join(home, ".grok", "auth.json"), []byte("{}"), 0o600))
			install(t, home, test.command, "exit 1")
			if p := find(t, Added(handler.config()), test.id); !p.SignOut || p.SharedLogin != test.command {
				t.Fatalf("before = %+v", p)
			}
			post(t, handler, `{"op":"remove","provider":"`+test.id+`"}`, http.StatusBadGateway)
			if p := find(t, post(t, handler, `{"op":"read"}`, http.StatusOK), test.id); !p.Configured || !p.Removable {
				t.Fatalf("after a failed logout = %+v", p)
			}
			install(t, home, test.command, test.logout)
			post(t, handler, `{"op":"remove","provider":"`+test.id+`"}`, http.StatusOK)
			if c := choiceFor(handler.config(), test.id); has(Added(handler.config()), test.id) || !c.SignIn || c.InstallURL != "" {
				t.Fatalf("signed out = %+v", c)
			}
			if test.id == "agy-bin" {
				post(t, handler, signInOp(handler, "agy-bin"), http.StatusOK)
				if p := waitForSignIn(t, handler, "agy-bin"); !p.Configured || !p.Removable {
					t.Fatalf("signed in again = %+v", p)
				}
			}
		})
	}
}

const claudeSetupToken = `[ "$1" = setup-token ] && [ -t 0 ] && [ "$BROWSER" = true ] && [ -z "$CLAUDE_CODE_OAUTH_TOKEN" ] && [ -d "$CLAUDE_CONFIG_DIR" ] || exit 9
echo "$CLAUDE_CONFIG_DIR" > "$HOME/used"
printf '\033[?25lOpening\033[12Gbrowser\r\n\033]8;id=1;https://claude.ai/oauth/authorize?x\007\033[38;5;248mhttps://claude.ai/oauth/authorize?x\033[39m\033]8;;\007\r\n >\033[4G'
read -r pasted
if [ "$pasted" != good#code ]; then printf '\033[4GOAuth\033[10Gerror: rejected\r\n'; sleep 30; fi
printf 'Your\033[7Gtoken:\r\n\r\n\033[33msk-ant-oat01-secret_%s-abcdefghij\033[39m\r\nStore\033[8Git\r\n' "$(cat "$HOME/account")"
sleep 30
`

func TestClaudeAccountsSignInWithTheirOwnToken(t *testing.T) {
	handler, home := cliFixture(t)
	t.Setenv(config.ClaudeTokenEnv, "inherited")
	account := func(name string) {
		must.NoErr(t, os.WriteFile(filepath.Join(home, "account"), []byte(name), 0o600))
	}
	signIn := func(body, id, code string) Provider {
		t.Helper()
		p := find(t, post(t, handler, body, http.StatusOK), id)
		if p.SignInURL != "https://claude.ai/oauth/authorize?x" || !p.SignInReply {
			t.Fatalf("pending = %+v", p)
		}
		post(t, handler, `{"op":"reply_sign_in","provider":"`+id+`","code":"`+code+`"}`, http.StatusOK)
		return waitForSignIn(t, handler, id)
	}
	install(t, home, "claude", claudeSetupToken)
	account("work")
	add := `{"op":"add","type":"claude-bin","provider":"work"}`
	if p := signIn(add, "work", "bad#code"); p.Configured || p.Error == "" {
		t.Fatalf("rejected = %+v", p)
	}
	if p := signIn(add, "work", "good#code"); !p.Configured || p.Error != "" || !p.SignOut || p.SharedLogin != "" || !p.Removable {
		t.Fatalf("signed in = %+v", p)
	}
	account("main")
	signIn(`{"op":"sign_in","provider":"claude-bin"}`, "claude-bin", "good#code")
	loaded, err := config.Load()
	must.NoErr(t, err)
	for name, cfg := range map[string]*config.Config{"live": handler.config(), "saved": loaded} {
		for id, want := range map[string]string{"work": "sk-ant-oat01-secret_work-abcdefghij", "claude-bin": "sk-ant-oat01-secret_main-abcdefghij"} {
			if got := cfg.Providers[id].Env[config.ClaudeTokenEnv]; got != want {
				t.Errorf("%s token for %s = %q", name, id, got)
			}
		}
	}
	used, err := os.ReadFile(filepath.Join(home, "used"))
	must.NoErr(t, err)
	if _, err := os.Stat(strings.TrimSpace(string(used))); !os.IsNotExist(err) {
		t.Errorf("sign-in folder left behind: %v", err)
	}
	if listed := post(t, handler, `{"op":"remove","provider":"work"}`, http.StatusOK); has(listed, "work") || !has(listed, "claude-bin") {
		t.Fatalf("after removal = %+v", listed)
	}
	if listed := post(t, handler, `{"op":"remove","provider":"claude-bin"}`, http.StatusOK); has(listed, "claude-bin") {
		t.Fatalf("after removing both = %+v", listed)
	}
	path, err := config.GetConfigPath()
	must.NoErr(t, err)
	data, err := os.ReadFile(path)
	must.NoErr(t, err)
	if strings.Contains(string(data), "secret") {
		t.Fatalf("token left behind: %s", data)
	}
	if c := choiceFor(handler.config(), "claude-bin"); c.Ready || !c.SignIn || c.ID != "claude-bin" {
		t.Fatalf("choice = %+v", c)
	}
}

func TestANamedCommandLoginReplacesTheBuiltInEntry(t *testing.T) {
	handler, home := cliFixture(t)
	install(t, home, "grok", `case "$*" in logout) rm "$HOME/.grok/auth.json"; exit ;; esac
echo 'https://accounts.x.ai/login'
`+waitForApproval+`echo '{}' > "$HOME/.grok/auth.json"`)
	post(t, handler, `{"op":"add","type":"grok-bin","provider":"work"}`, http.StatusOK)
	must.NoErr(t, os.WriteFile(filepath.Join(home, "approved"), nil, 0o600))
	if p := waitForSignIn(t, handler, "work"); !p.Configured || p.Type != "grok-bin" || !p.SignOut {
		t.Fatalf("signed in = %+v", p)
	}
	if has(Added(handler.config()), "grok-bin") || choiceFor(handler.config(), "grok-bin").ID != "" {
		t.Fatal("grok-bin is listed or offered beside its named entry")
	}
	if listed := post(t, handler, `{"op":"remove","provider":"work"}`, http.StatusOK); has(listed, "work") || has(listed, "grok-bin") {
		t.Fatalf("after signing out = %+v", listed)
	}
	if c := choiceFor(handler.config(), "grok-bin"); c.ID != "grok-bin" || !c.SignIn || c.Ready {
		t.Fatalf("choice = %+v", c)
	}
}
