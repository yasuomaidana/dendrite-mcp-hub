// Package proctree stops a child process together with everything it started. A wrapper such as npx or sh does
// not pass a kill on, and its own children would keep running and keep its pipes open.
package proctree

import (
	"os/exec"
	"time"
)

// again is how long Kill waits before it repeats the signal.
const again = 20 * time.Millisecond

// Kill ends the tree of a started cmd that Isolate prepared, and returns when ended is closed. It repeats the
// signal until then, because one that arrives while the child forks misses the new process.
func Kill(cmd *exec.Cmd, ended <-chan struct{}) {
	for {
		signalTree(cmd)
		select {
		case <-ended:
			return
		case <-time.After(again):
		}
	}
}
