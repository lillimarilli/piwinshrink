//go:build !windows

package compress

import "os/exec"

func configureHiddenCmd(cmd *exec.Cmd) {}
