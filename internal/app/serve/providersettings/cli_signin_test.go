//go:build !windows && !js

package providersettings

import (
	"net/http"
	"os"
	"path/filepath"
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
	read := func() Provider { return find(t, post(t, handler, `{"op":"read"}`, http.StatusOK), "grok-bin") }
	must.NoErr(t, os.WriteFile(filepath.Join(home, ".grok", "auth.json"), []byte("{}"), 0o600))
	if p := read(); p.InstallURL == "" || p.SignIn || p.Configured {
		t.Fatalf("missing = %+v", p)
	}
	install(t, home, "grok", "")
	if p := read(); p.InstallURL != "" || !p.SignIn || !p.Configured {
		t.Fatalf("installed = %+v", p)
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
			p := find(t, post(t, handler, `{"op":"sign_in","provider":"`+test.id+`"}`, http.StatusOK), test.id)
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
	post(t, handler, `{"op":"sign_in","provider":"vibe-bin"}`, http.StatusOK)
	must.NoErr(t, os.WriteFile(filepath.Join(home, "approved"), nil, 0o600))
	if p := waitForSignIn(t, handler, "vibe-bin"); p.Error == "" {
		t.Fatalf("refused = %+v", p)
	}
}

func TestSignInReportsACommandThatCannotFinish(t *testing.T) {
	handler, home := cliFixture(t)
	begin := func(want int) { post(t, handler, `{"op":"sign_in","provider":"grok-bin"}`, want) }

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
	if p := waitForSignIn(t, handler, "grok-bin"); p.Configured || p.Error != "" {
		t.Fatalf("cancelled = %+v", p)
	}
}
