package clilogin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/term-llm/term-llm/internal/acp"
)

const delegatedMethod = "browser-auth-delegated"

type delegatedStep struct {
	Action    string `json:"action"`
	AttemptID string `json:"attemptId,omitempty"`
}

type delegatedAttempt struct {
	AttemptID string `json:"attemptId"`
	SignInURL string `json:"signInUrl"`
	UserCode  string `json:"userCode"`
}

func delegated(request context.Context, cmd *exec.Cmd) (*Login, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	process, err := startProcess(cmd)
	if err != nil {
		return nil, err
	}
	stop := func() {
		_ = process.Close()
		_ = process.Wait()
	}
	client := acp.NewClient(acp.NewConnection(stdout, stdin, ignoreAgent{}, acp.Options{}))
	attempt, err := requestDelegated(request, client)
	if err != nil {
		stop()
		return nil, err
	}
	return &Login{URL: attempt.SignInURL, Code: attempt.UserCode, Wait: func(ctx context.Context) error {
		defer stop()
		_, err := authenticate(ctx, client, delegatedStep{Action: "complete", AttemptID: attempt.AttemptID})
		return err
	}}, nil
}

func requestDelegated(ctx context.Context, client *acp.Client) (delegatedAttempt, error) {
	if _, err := client.Initialize(ctx, acp.InitializeRequest{
		ProtocolVersion:    acp.ProtocolVersion1,
		ClientCapabilities: acp.ClientCapabilities{Meta: json.RawMessage(`{"` + delegatedMethod + `":true}`)},
	}); err != nil {
		return delegatedAttempt{}, fmt.Errorf("initialize login: %w", err)
	}
	attempt, err := authenticate(ctx, client, delegatedStep{Action: "start"})
	if err != nil {
		return delegatedAttempt{}, err
	}
	if attempt.AttemptID == "" || !strings.HasPrefix(attempt.SignInURL, "https://") {
		return delegatedAttempt{}, errors.New("the login did not return a sign-in link")
	}
	return attempt, nil
}

func authenticate(ctx context.Context, client *acp.Client, step delegatedStep) (delegatedAttempt, error) {
	meta, err := json.Marshal(step)
	if err != nil {
		return delegatedAttempt{}, err
	}
	response, err := client.Authenticate(ctx, acp.AuthenticateRequest{MethodID: delegatedMethod, Meta: meta})
	if err != nil {
		return delegatedAttempt{}, fmt.Errorf("%s login: %w", step.Action, err)
	}
	var result map[string]delegatedAttempt
	if len(response.Meta) > 0 {
		err = json.Unmarshal(response.Meta, &result)
	}
	return result[delegatedMethod], err
}

type ignoreAgent struct{}

func (ignoreAgent) HandleNotification(context.Context, string, json.RawMessage) {}

func (ignoreAgent) HandleRequest(_ context.Context, method string, _ json.RawMessage) (any, *acp.RPCError) {
	return nil, acp.MethodNotFound(method)
}
