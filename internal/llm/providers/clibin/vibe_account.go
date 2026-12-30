package clibin

import (
	"context"
	"os/exec"
)

func VibeAccountCommand(ctx context.Context) (*exec.Cmd, error) {
	cwd, err := vibeNeutralCWD()
	if err != nil {
		return nil, err
	}
	home, err := vibeRuntimeHome(cwd)
	if err != nil {
		return nil, err
	}
	cmd, err := newCLICommand(ctx, vibeACPBinary, nil, cwd)
	if err != nil {
		return nil, err
	}
	cmd.Env = append((&VibeBinProvider{}).buildVibeCommandEnv("", home), "VIBE_CLI_OIDC_FLOW=device")
	return cmd, nil
}
