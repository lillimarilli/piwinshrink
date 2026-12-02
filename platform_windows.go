//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

const attachParentProcess = ^uintptr(0)

func tryAttachParentConsole() {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	procAttach := kernel32.NewProc("AttachConsole")
	r1, _, _ := procAttach.Call(attachParentProcess)
	if r1 != 0 {
		if out, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stdout = out
			os.Stderr = out
		}
		if in, err := os.OpenFile("CONIN$", os.O_RDONLY, 0); err == nil {
			os.Stdin = in
		}
	}
}

func revealFileInFileManager(targetPath string) error {
	abs, err := filepath.Abs(targetPath)
	if err != nil {
		return err
	}
	return exec.Command("explorer.exe", "/select,", abs).Start()
}
