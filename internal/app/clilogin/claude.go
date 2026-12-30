package clilogin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
	"github.com/term-llm/term-llm/internal/config"
)

const pasteDelay = 300 * time.Millisecond

var (
	cursorMove       = regexp.MustCompile(`\x1b\[[0-9;]*[A-HJKf]`)
	claudeToken      = regexp.MustCompile(`(sk-ant-[A-Za-z0-9_-]{20,})\s`)
	claudeLoginError = regexp.MustCompile(`OAuth\s+error`)
)

func claude(ctx context.Context, unset string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "CLAUDECODE" || name == unset
	})
	return cmd
}

func claudeSetupToken(ctx context.Context) (*exec.Cmd, error) {
	return claude(ctx, config.ClaudeTokenEnv, "setup-token"), nil
}

func claudeLogout(ctx context.Context) (*exec.Cmd, error) {
	return claude(ctx, config.ClaudeTokenEnv, "auth", "logout"), nil
}

func ClaudeEmail(ctx context.Context) (string, error) {
	output, err := claude(ctx, "ANTHROPIC_API_KEY", "auth", "status", "--json").Output()
	if err != nil {
		return "", err
	}
	var status struct {
		Email string `json:"email"`
	}
	err = json.Unmarshal(output, &status)
	return status.Email, err
}

func issuedToken(request context.Context, cmd *exec.Cmd) (*Login, error) {
	home, err := os.MkdirTemp("", "term-llm-claude-login-")
	if err != nil {
		return nil, err
	}
	cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+home, "BROWSER=true", "TERM=xterm-256color")
	terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 50, Cols: 1000})
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(home))
	}
	linked, done := make(chan string, 1), make(chan struct{})
	var token string
	var failure error
	go func() {
		defer close(done)
		token, failure = readToken(terminal, linked)
		_ = cmd.Process.Kill()
		_ = terminal.Close()
		_ = cmd.Wait()
		_ = os.RemoveAll(home)
	}()
	select {
	case url := <-linked:
		return &Login{
			URL: url,
			Reply: func(code string) error {
				if _, err := terminal.WriteString(code); err != nil {
					return err
				}
				time.Sleep(pasteDelay)
				_, err := terminal.WriteString("\r")
				return err
			},
			Wait: func(context.Context) (string, error) {
				<-done
				return token, failure
			},
		}, nil
	case <-done:
		return nil, errors.Join(errors.New("claude setup-token ended without a sign-in link"), failure)
	case <-request.Done():
		_ = cmd.Process.Kill()
		<-done
		return nil, request.Err()
	}
}

func readToken(terminal *os.File, linked chan<- string) (string, error) {
	var seen []byte
	chunk := make([]byte, 4<<10)
	for {
		n, err := terminal.Read(chunk)
		seen = append(seen, chunk[:n]...)
		if len(seen) > maxOutputBytes {
			seen = slices.Clone(seen[len(seen)-maxOutputBytes/2:])
		}
		text := ansi.Strip(cursorMove.ReplaceAllString(string(seen), "\n"))
		if err != nil {
			text += "\n"
		}
		if match := claudeToken.FindStringSubmatch(text); match != nil {
			return match[1], nil
		}
		if claudeLoginError.MatchString(text) {
			return "", errors.New("claude rejected the sign-in")
		}
		if match := linkPattern.FindStringSubmatch(text); match != nil && linked != nil {
			linked <- match[1]
			linked = nil
		}
		if err != nil {
			return "", errors.New("claude setup-token ended without a token")
		}
	}
}
