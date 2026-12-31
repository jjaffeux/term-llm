package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/term-llm/term-llm/internal/filelock"
	"github.com/term-llm/term-llm/internal/userservice"
)

// validateServiceJobs rejects launches that cannot own a local Jobs scheduler.
// It never changes the selected authentication or routing to make them fit.
func validateServiceJobs(kind, mode string, external bool) error {
	switch {
	case kind != "web":
		return fmt.Errorf("--with-jobs is only available for the web service")
	case mode != "bearer":
		return fmt.Errorf("managed Jobs requires bearer authentication, but this service would use %s; choose --auth bearer explicitly (serve arguments after -- replace all saved ones) or use --with-jobs=false", mode)
	case external:
		return fmt.Errorf("--with-jobs runs a local scheduler and conflicts with --jobs-server; remove --jobs-server or use --with-jobs=false")
	}
	return nil
}

// serviceWithJobs applies an explicit choice, else keeps the recorded one.
func serviceWithJobs(opts InstallOptions, old *userservice.Spec) bool {
	if opts.WithJobs != nil {
		return *opts.WithJobs
	}
	return old != nil && old.WithJobs
}

// serviceJobsLine describes the saved launch setting, not scheduler health.
// Hub services have no such setting.
func serviceJobsLine(spec userservice.Spec, label string) string {
	if spec.Kind != "web" {
		return ""
	}
	state := "disabled"
	if spec.WithJobs {
		state = "enabled"
	}
	return fmt.Sprintf("%s: %s (configured; launches serve %s)\n", label, state, strings.Join(spec.Platforms(), " "))
}

// checkJobsBinary refuses to enable Jobs for a retained executable other than
// this one: an older build cannot read the new specification field. An explicit
// --binary is the user's statement that the executable is compatible.
func checkJobsBinary(spec userservice.Spec, opts InstallOptions, old *userservice.Spec) error {
	if !spec.WithJobs || old == nil || old.WithJobs || opts.Binary != "" {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	current, err := os.Stat(self)
	if err != nil {
		return err
	}
	recorded, err := os.Stat(spec.Binary)
	if err != nil {
		return err
	}
	if !os.SameFile(current, recorded) {
		return fmt.Errorf("the service runs %s, which may not support managed Jobs; choose a compatible executable with --binary, for example --binary %q", spec.Binary, self)
	}
	return nil
}

// jobsOwnerPath matches the Jobs manager's lock in the service's recorded
// environment, which may differ from the installer's shell.
func jobsOwnerPath(spec userservice.Spec) string {
	data := spec.Environment["XDG_DATA_HOME"]
	if data == "" {
		data = filepath.Join(spec.Environment["HOME"], ".local", "share")
	}
	return filepath.Join(data, "term-llm", "jobs_v2.db.owner.lock")
}

// checkJobsOwner refuses to enable or move Jobs to a database already in use.
func checkJobsOwner(spec, old userservice.Spec) error {
	if !spec.WithJobs {
		return nil
	}
	path := jobsOwnerPath(spec)
	// The running service may hold its own lock, but --refresh-env can move it.
	if old.WithJobs && path == jobsOwnerPath(old) {
		return nil
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return fmt.Errorf("check jobs database owner: %w", err)
	}
	unlock, err := filelock.TryLock(path)
	if errors.Is(err, filelock.ErrContended) {
		return fmt.Errorf("another process already runs the Jobs scheduler for %s; stop it before using --with-jobs: %w", filepath.Dir(path), err)
	}
	if err != nil {
		return fmt.Errorf("check jobs database owner: %w", err)
	}
	return unlock()
}
