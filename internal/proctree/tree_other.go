//go:build !unix

package proctree

import "os/exec"

// Isolate does nothing: this system has no process groups.
func Isolate(*exec.Cmd) {}

// signalTree ends only the process itself.
func signalTree(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
