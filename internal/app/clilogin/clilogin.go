package clilogin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/term-llm/term-llm/internal/llm/providers/agyacp"
	"github.com/term-llm/term-llm/internal/llm/providers/clibin"
	"github.com/term-llm/term-llm/internal/procutil"
)

const (
	commandTimeout = 90 * time.Second
	settleTime     = 250 * time.Millisecond
	maxOutputBytes = 64 << 10
)

var (
	linkPattern = regexp.MustCompile(`(https://[^\s"'<>]+)\s`)
	codePattern = regexp.MustCompile(`\b[A-Z0-9]{4}-[A-Z0-9]{4}\b`)
)

type Login struct {
	URL   string
	Code  string
	Reply func(code string) error
	Wait  func(context.Context) (token string, err error)
}

type command func(context.Context) (*exec.Cmd, error)

type flow struct {
	login  command
	start  func(request context.Context, cmd *exec.Cmd) (*Login, error)
	logout command
	finish func(ctx context.Context, cmd *exec.Cmd) error
}

var flows = map[string]flow{
	"claude-bin": {claudeSetupToken, issuedToken, claudeLogout, run},
	"grok-bin":   {grok("login", "--device-auth"), printed, grok("logout"), run},
	"agy-bin":    {agyacp.LoginCommand, printedWithReply, agyacp.LogoutCommand, run},
	"vibe-bin":   {clibin.VibeAccountCommand, delegated, clibin.VibeAccountCommand, delegatedLogout},
}

func grok(args ...string) command {
	return func(ctx context.Context) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, "grok", args...), nil
	}
}

func Supports(provider string) bool {
	_, ok := flows[provider]
	return ok
}

func SupportsLogout(provider string) bool {
	return flows[provider].logout != nil
}

func Start(ctx, request context.Context, provider string) (*Login, error) {
	flow, ok := flows[provider]
	if !ok {
		return nil, fmt.Errorf("%s has no command-line login", provider)
	}
	cmd, err := flow.login(ctx)
	if err != nil {
		return nil, err
	}
	request, cancel := context.WithTimeout(request, commandTimeout)
	defer cancel()
	return flow.start(request, cmd)
}

func Logout(ctx context.Context, provider string) error {
	flow, ok := flows[provider]
	if !ok || flow.logout == nil {
		return fmt.Errorf("%s has no command-line logout", provider)
	}
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	cmd, err := flow.logout(ctx)
	if err != nil {
		return err
	}
	return flow.finish(ctx, cmd)
}

func run(_ context.Context, cmd *exec.Cmd) error {
	process, err := startProcess(cmd)
	if err != nil {
		return err
	}
	return errors.Join(process.Wait(), process.Close())
}

func startProcess(cmd *exec.Cmd) (*procutil.Command, error) {
	process, err := procutil.PrepareCommandProcessGroup(cmd)
	if err != nil {
		return nil, err
	}
	if err := process.Start(); err != nil {
		return nil, errors.Join(err, process.Close())
	}
	return process, nil
}

func printed(request context.Context, cmd *exec.Cmd) (*Login, error) {
	output := &output{linked: make(chan struct{})}
	cmd.Stdout, cmd.Stderr, cmd.WaitDelay = output, output, 2*time.Second
	process, err := startProcess(cmd)
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	var exit error
	go func() {
		exit = errors.Join(process.Wait(), process.Close())
		close(done)
	}()
	login := &Login{Wait: func(context.Context) (string, error) {
		<-done
		return "", exit
	}}
	select {
	case <-output.linked:
		time.Sleep(settleTime)
		login.URL, login.Code = output.challenge()
		return login, nil
	case <-done:
		return login, exit
	case <-request.Done():
		return nil, errors.Join(request.Err(), process.Close())
	}
}

func printedWithReply(request context.Context, cmd *exec.Cmd) (*Login, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	login, err := printed(request, cmd)
	if err != nil {
		return nil, err
	}
	login.Reply = func(code string) error {
		_, err := io.WriteString(stdin, code+"\n")
		return err
	}
	return login, nil
}

type output struct {
	linked chan struct{}

	mu   sync.Mutex
	text bytes.Buffer
	link string
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.text.Len() > maxOutputBytes {
		return len(p), nil
	}
	o.text.Write(p)
	if o.link != "" {
		return len(p), nil
	}
	if match := linkPattern.FindStringSubmatch(ansi.Strip(o.text.String())); match != nil {
		o.link = match[1]
		close(o.linked)
	}
	return len(p), nil
}

func (o *output) challenge() (link, code string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.link, codePattern.FindString(linkPattern.ReplaceAllString(ansi.Strip(o.text.String()), " "))
}
