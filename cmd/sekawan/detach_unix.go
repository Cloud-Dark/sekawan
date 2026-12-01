//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// detach makes the daemon outlive the shell that started it.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
