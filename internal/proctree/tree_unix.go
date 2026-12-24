//go:build unix

package proctree

import (
	"os/exec"
	"syscall"
)

// Isolate makes cmd the leader of a new process group. Call it before Start.
func Isolate(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// signalTree kills the process group; one that has already ended is no error.
func signalTree(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
