//go:build !linux && !windows && !darwin

package firewall

import (
	"context"
	"runtime"
)

func (c *Controller) osDetectBackend() (Backend, error) {
	return "", ErrUnsupportedOS
}

func (c *Controller) osProbePlatform() probePlatform {
	return probePlatform{
		PrivilegeNeeded: PrivilegeNone,
		How:             []string{"ssg does not manage the firewall on " + runtime.GOOS + " — use the platform's own tooling"},
		InstallFix:      "",
	}
}

func (c *Controller) osStatus(ctx context.Context) (StatusResult, error) {
	return StatusResult{}, ErrUnsupportedOS
}

func (c *Controller) osEnable(ctx context.Context) (Result, error) {
	return Result{}, ErrUnsupportedOS
}

func (c *Controller) osDisable(ctx context.Context) (Result, error) {
	return Result{}, ErrUnsupportedOS
}

func (c *Controller) osApply(ctx context.Context, r Rule, d Decision) (Result, error) {
	return Result{}, ErrUnsupportedOS
}

func (c *Controller) osDelete(ctx context.Context, r Rule) (Result, error) {
	return Result{}, ErrUnsupportedOS
}
