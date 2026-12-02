//go:build !windows

package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

func tryAttachParentConsole() {
	// Unix/macOS terminals inherit stdin/stdout/stderr directly.
}

func revealFileInFileManager(targetPath string) error {
	abs, err := filepath.Abs(targetPath)
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		return exec.Command("open", "-R", abs).Start()
	}
	return exec.Command("xdg-open", filepath.Dir(abs)).Start()
}
