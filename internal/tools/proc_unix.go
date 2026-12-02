//go:build !windows

package tools

import "os/exec"

func configureHiddenProcess(cmd *exec.Cmd) {}
