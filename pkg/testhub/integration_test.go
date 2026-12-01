//go:build integration

package testhub

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestPlaywrightNavigatesALocalPage runs the pinned @playwright/mcp through npx (go test -tags integration).
// Without npx the hub must report the child as unavailable instead of failing.
func TestPlaywrightNavigatesALocalPage(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "<html><head><title>synapse-test smoke</title></head><body>ok</body></html>")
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
	h := Start(ctx, PlaywrightChild(PlaywrightOptions{OutputDir: dir}))
	t.Cleanup(func() { _ = h.Close() })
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
}
