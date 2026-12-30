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
	challengeTimeout = 90 * time.Second
	settleTime       = 250 * time.Millisecond
	maxOutputBytes   = 64 << 10
)

var (
	linkPattern = regexp.MustCompile(`(https://[^\s"'<>]+)\s`)
	codePattern = regexp.MustCompile(`\b[A-Z0-9]{4}-[A-Z0-9]{4}\b`)
)

type Login struct {
	URL   string
	Code  string
	Reply func(code string) error
	Wait  func(context.Context) error
}

type flow struct {
	command func(context.Context) (*exec.Cmd, error)
	start   func(request context.Context, cmd *exec.Cmd) (*Login, error)
}

var flows = map[string]flow{
	"grok-bin": {grokLoginCommand, printed},
	"agy-bin":  {agyacp.LoginCommand, printedWithReply},
	"vibe-bin": {clibin.VibeLoginCommand, delegated},
}

func grokLoginCommand(ctx context.Context) (*exec.Cmd, error) {
	return exec.CommandContext(ctx, "grok", "login", "--device-auth"), nil
}

func Supports(provider string) bool {
	_, ok := flows[provider]
	return ok
}

func Start(ctx, request context.Context, provider string) (*Login, error) {
	flow, ok := flows[provider]
	if !ok {
		return nil, fmt.Errorf("%s has no command-line login", provider)
	}
	cmd, err := flow.command(ctx)
	if err != nil {
		return nil, err
	}
	request, cancel := context.WithTimeout(request, challengeTimeout)
	defer cancel()
	return flow.start(request, cmd)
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
	login := &Login{Wait: func(context.Context) error {
		<-done
		return exit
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
