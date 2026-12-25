//go:build integration && unix

package testhub

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// preload runs in every Node.js process of the server and writes down its script and the names, not the values, of its
// environment variables. NODE_OPTIONS, which loads it, is on the list of variables that are passed.
const preload = `require("fs").writeFileSync(__dirname + "/" + process.pid + ".env",
	[process.argv[1], ...Object.keys(process.env)].join("=\n") + "=\n")`

// startPlaywright starts the pinned server while the host holds secrets. processes is what preload recorded of each
// Node.js process. Without npx on this machine there is none.
func startPlaywright(ctx context.Context, t *testing.T, dir string) (h *Hub, processes func() []string) {
	t.Helper()
	for _, name := range hostSecrets {
		t.Setenv(name, dummySecret)
	}
	records := t.TempDir()
	script := filepath.Join(records, "preload.cjs")
	if err := os.WriteFile(script, []byte(preload), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NODE_OPTIONS", "--require="+script)
	h = Start(ctx, PlaywrightChild(PlaywrightOptions{OutputDir: dir}))
	t.Cleanup(func() { _ = h.Close() })
	return h, func() []string {
		files, _ := filepath.Glob(filepath.Join(records, "*.env"))
		var out []string
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, string(raw))
		}
		return out
	}
}

// checkProcesses wants npx and the server that npx started, both without the host's secrets.
func checkProcesses(t *testing.T, processes []string) {
	t.Helper()
	server := false
	for _, p := range processes {
		script, _, _ := strings.Cut(p, "=\n")
		t.Logf("%s: %d variables", filepath.Base(script), strings.Count(p, "=\n")-1)
		server = server || strings.Contains(filepath.Base(script), "playwright-mcp")
		if found := secretsIn(p); len(found) > 0 {
			t.Errorf("%s has the host's secrets %v (DMCP-47)", script, found)
		}
	}
	if !server || len(processes) < 2 {
		t.Errorf("npx and the Playwright server must both be recorded, got %d processes", len(processes))
	}
}

// TestPlaywrightNavigatesALocalPage runs the pinned @playwright/mcp through npx (go test -tags integration).
// Without npx the hub must report the child as unavailable instead of failing.
func TestPlaywrightNavigatesALocalPage(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "<html><head><title>synapse-test smoke</title></head><body>ok</body></html>")
	}))
	t.Cleanup(page.Close)
	leases := &Leases{Root: t.TempDir()}
	dir, release, err := leases.Acquire(t.Name())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	h, processes := startPlaywright(ctx, t, dir)
	if _, err := exec.LookPath("npx"); err != nil {
		if !strings.HasPrefix(h.Status()["playwright"], "unavailable: ") {
			t.Fatalf("without npx the child must be unavailable: %v", h.Status())
		}
		return
	}
	navigate, ok := h.Server().Handler("playwright_browser_navigate")
	if !ok {
		t.Fatalf("no navigate tool: %v (status %v)", h.Tools(), h.Status())
	}
	// The first launch of a headless browser can take longer than the transport's default call timeout.
	res, err := navigate(ctx, map[string]interface{}{"url": page.URL})
	if err != nil || res.IsError || !strings.Contains(res.Content[0].Text, "synapse-test smoke") {
		t.Fatalf("navigate = %+v, %v (status %v)", res, err, h.Status())
	}
	checkProcesses(t, processes())
}
