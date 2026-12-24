//go:build unix

package upstream_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpserver"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/upstream"
)

// registerWithin registers the entry with a short context and fails when Register outlives it.
func registerWithin(t *testing.T, e upstream.Entry) (*mcpserver.Server, *upstream.Proxy) {
	t.Helper()
	const patience, slack = 700 * time.Millisecond, 500 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	srv := mcpserver.NewServer(mcpserver.ServerConfig{Name: "hub"})
	start := time.Now()
	p := upstream.Register(ctx, srv, upstream.StatusTool, e)
	if took := time.Since(start); took > patience+slack {
		t.Errorf("Register took %v, the context allowed %v", took, patience)
	}
	got := p.Status(context.Background())[e.Name]
	wantPrefix(t, "status", got, "unavailable: ")
	if !strings.Contains(got, context.DeadlineExceeded.Error()) {
		t.Errorf("status = %q, want the reason", got)
	}
	return srv, p
}

// closeWithin closes the proxy and fails when that takes much longer than the grace a child gets.
func closeWithin(t *testing.T, p *upstream.Proxy) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- p.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Close = %v", err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("Close hangs")
	}
}

// Register must return when its context ends, and the silent child and everything it started must be gone
// after Close. The shell wrapper is what npx is: its own child keeps the pipes open.
func TestAHangingChildIsStopped(t *testing.T) {
	for name, script := range map[string]string{
		"child ignores its stdin": `echo $$ > "$0"; exec sleep 60`,
		"wrapper with a child":    `echo $$ > "$0"; sleep 60 & echo $! >> "$0"; wait`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pidFile := filepath.Join(t.TempDir(), "pids")
			_, p := registerWithin(t, upstream.Entry{Name: "silent", Command: "/bin/sh", Args: []string{"-c", script, pidFile}})
			closeWithin(t, p)
			raw, err := os.ReadFile(pidFile)
			if err != nil || len(strings.Fields(string(raw))) == 0 {
				t.Fatalf("the child did not start: %q, %v", raw, err)
			}
			for _, field := range strings.Fields(string(raw)) {
				pid, _ := strconv.Atoi(field)
				if !gone(pid) {
					t.Errorf("process %d still runs", pid)
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}
		})
	}
}

// gone waits a moment for a killed process to be reaped.
func gone(pid int) bool {
	for range 100 {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func TestAHangingHTTPServerDoesNotHoldTheHub(t *testing.T) {
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(ts.Close)
	t.Cleanup(func() { close(release) })
	_, p := registerWithin(t, upstream.Entry{Name: "silent", URL: ts.URL})
	closeWithin(t, p)
}
