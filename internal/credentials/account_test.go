package credentials

import (
	"context"
	"testing"
	"time"

	"github.com/term-llm/term-llm/internal/oauth"
	"github.com/term-llm/term-llm/internal/testutil/must"
)

type accountGrokClient struct{}

func (accountGrokClient) RefreshToken(context.Context, string) (*oauth.GrokTokenResponse, error) {
	return &oauth.GrokTokenResponse{AccessToken: "refreshed", RefreshToken: "rotated", ExpiresIn: 3600}, nil
}

func (accountGrokClient) UserInfo(context.Context, string) (string, error) { return "work-user", nil }

func TestAccountsKeepSeparateLogins(t *testing.T) {
	t.Setenv("TERM_LLM_CREDENTIALS_DIR", t.TempDir())
	future, past := time.Now().Add(time.Hour).Unix(), time.Now().Add(-time.Hour).Unix()

	must.NoErr(t, SaveChatGPTCredentials(&ChatGPTCredentials{AccessToken: "shared", RefreshToken: "r", ExpiresAt: future}))
	must.NoErr(t, SaveChatGPTCredentials(&ChatGPTCredentials{Account: "work", AccessToken: "work", RefreshToken: "r", ExpiresAt: past}))
	must.NoErr(t, SaveGrokCredentials(&GrokCredentials{AccessToken: "shared", RefreshToken: "r", ExpiresAt: future, AccountID: "me"}))
	must.NoErr(t, SaveGrokCredentials(&GrokCredentials{Account: "work", AccessToken: "work", RefreshToken: "r", ExpiresAt: past, AccountID: "work-user"}))
	must.NoErr(t, SaveCopilotCredentials(&CopilotCredentials{AccessToken: "shared"}))
	must.NoErr(t, SaveCopilotCredentials(&CopilotCredentials{Account: "work", AccessToken: "work"}))

	refresh := refreshChatGPTToken
	t.Cleanup(func() { refreshChatGPTToken = refresh })
	refreshChatGPTToken = func(string) (*oauth.ChatGPTTokenResponse, error) {
		return &oauth.ChatGPTTokenResponse{AccessToken: "refreshed", RefreshToken: "rotated", ExpiresIn: 3600}, nil
	}
	chatGPT, err := GetChatGPTAccount("work")
	must.NoErr(t, err)
	must.NoErr(t, RefreshChatGPTCredentials(chatGPT))
	grok, err := GetGrokAccount("work")
	must.NoErr(t, err)
	must.NoErr(t, RefreshGrokCredentialsWithClient(context.Background(), grok, false, accountGrokClient{}))
	if chatGPT.Account != "work" || grok.Account != "work" {
		t.Fatalf("refresh lost the account: %q %q", chatGPT.Account, grok.Account)
	}

	tokens := func(account string) [3]string {
		c, err := GetChatGPTAccount(account)
		must.NoErr(t, err)
		g, err := GetGrokAccount(account)
		must.NoErr(t, err)
		p, err := GetCopilotAccount(account)
		must.NoErr(t, err)
		return [3]string{c.AccessToken, g.AccessToken, p.AccessToken}
	}
	if got := tokens("work"); got != [3]string{"refreshed", "refreshed", "work"} {
		t.Fatalf("work tokens = %v", got)
	}
	must.NoErr(t, ClearChatGPTAccount("work"))
	must.NoErr(t, ClearGrokAccount("work"))
	must.NoErr(t, ClearCopilotAccount("work"))
	if ChatGPTAccountExists("work") || GrokAccountExists("work") || CopilotAccountExists("work") {
		t.Fatal("a cleared account still exists")
	}
	if got := tokens(""); got != [3]string{"shared", "shared", "shared"} {
		t.Fatalf("shared tokens = %v", got)
	}
	if _, err := GetChatGPTAccount("../work"); err == nil {
		t.Fatal("accepted an account name that leaves the credentials directory")
	}
}
