package proctree_test

import (
	"io"
	"os/exec"
	"testing"
	"time"

	"github.com/yasuomaidana/dendrite-mcp-hub/internal/proctree"
)

// The shell says "up" just before it forks, so in some rounds the first signal misses its child. The pipe ends
// only when every process that holds it is gone, the grandchild included.
func TestKillEndsTheWholeTree(t *testing.T) {
	for range 8 {
		cmd := exec.Command("/bin/sh", "-c", "echo up; sleep 60 & wait")
		proctree.Isolate(cmd)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(out, make([]byte, len("up\n"))); err != nil {
			t.Fatal(err)
		}
		ended, killed := make(chan struct{}), make(chan struct{})
		go func() { _, _ = io.Copy(io.Discard, out); close(ended) }()
		go func() { proctree.Kill(cmd, ended); close(killed) }()
		select {
		case <-killed:
		case <-time.After(10 * time.Second):
			t.Fatal("a process of the tree still runs")
		}
		if err := cmd.Wait(); err == nil {
			t.Fatal("the child was killed: Wait must say so")
		}
	}
}
