//go:build !windows

package procgroup

import "os/exec"

type Job struct{}

func NewJob(_ *exec.Cmd) *Job { return &Job{} }

func (*Job) Attach(_ *exec.Cmd) error { return nil }

func (*Job) Close() {}
