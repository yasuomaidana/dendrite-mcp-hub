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
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	// firstCall bounds the first browser call. It takes 1 to 3 s on a quiet machine and took under 8 s at a load of
	// 290; before DMCP-46 the server held it back for 60 s.
	firstCall = 30 * time.Second
	// leaving is how long the processes may take to end after the client has closed.
	leaving = 30 * time.Second
)

// descendant is a process that this test started, directly or not.
type descendant struct {
	parent  int
	program string // the file name of its program, and which one of Chrome's processes it is
	line    string // its arguments and its environment: never print it, it is the developer's own
}

// parse reads one line of ps: process id, parent, command. A process that has ended is not ok.
func parse(line string) (pid int, d descendant, ok bool) {
	fields := strings.Fields(line)
	if len(fields) < 3 || strings.Contains(line, "<defunct>") {
		return 0, d, false
	}
	pid, _ = strconv.Atoi(fields[0])
	parent, _ := strconv.Atoi(fields[1])
	program := filepath.Base(fields[2])
	for _, field := range fields {
		if strings.HasPrefix(field, "--type=") {
			program += " " + field
		}
	}
	return pid, descendant{parent, program, line}, true
}

// running returns every process of this machine by process id, without the ps that lists them.
func running(t *testing.T) map[int]descendant {
	t.Helper()
	args := []string{"axeww", "-o", "pid=,ppid=,command="}
	if runtime.GOOS == "darwin" {
		args = []string{"-axwwE", "-o", "pid=,ppid=,command="}
	}
	ps := exec.Command("ps", args...)
	raw, err := ps.Output()
	if err != nil {
		t.Fatal(err)
	}
	all := map[int]descendant{}
	for _, line := range strings.Split(string(raw), "\n") {
		if pid, d, ok := parse(line); ok && pid != ps.Process.Pid {
			all[pid] = d
		}
	}
	return all
}

// descendants returns the running processes that this test started, by process id.
func descendants(t *testing.T) map[int]descendant {
	t.Helper()
	all, out := running(t), map[int]descendant{}
	for pid, d := range all {
		ancestor := d.parent
		for ancestor > 1 && ancestor != os.Getpid() {
			ancestor = all[ancestor].parent
		}
		if ancestor == os.Getpid() {
			out[pid] = d
		}
	}
	return out
}

// checkEnvironments wants the environment of the Playwright server to be readable, and no secret of the host in it or
// in that of any other process that the launcher started.
func checkEnvironments(t *testing.T, processes map[int]descendant) {
	t.Helper()
	server := false
	for _, p := range processes {
		words := strings.ReplaceAll(p.line, " ", "\n")
		server = server || strings.Contains(p.line, "playwright-mcp") && strings.Contains(words, "\nHOME=")
		if found := secretsIn(words); len(found) > 0 {
			t.Errorf("%s has the host's secrets %v (DMCP-47)", p.program, found)
		}
	}
	if !server {
		t.Errorf("the environment of the Playwright server was not found in %d processes", len(processes))
	}
}

// remaining names the processes that still run, also one whose parent has ended before it: Chrome's helpers apart
// from the launcher, the server and Chrome itself.
func remaining(t *testing.T, processes map[int]descendant) (programs, helpers []string) {
	t.Helper()
	now := running(t)
	for pid, p := range processes {
		if now[pid].program != p.program {
			continue
		}
		name := fmt.Sprintf("%s (%d)", p.program, pid)
		if strings.Contains(p.program, "--type=") {
			helpers = append(helpers, name)
		} else {
			programs = append(programs, name)
		}
	}
	return programs, helpers
}

// checkGone wants the launcher, the server and Chrome to end. A helper of Chrome is only logged: at a load above 100
// its network process can stay behind, idle, when Chrome ends, with bunx as with npx, and also with release 0.3.1.
func checkGone(t *testing.T, processes map[int]descendant) {
	t.Helper()
	programs, helpers := remaining(t, processes)
	for end := time.Now().Add(leaving); len(programs)+len(helpers) > 0 && time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		programs, helpers = remaining(t, processes)
	}
	if len(programs) > 0 {
		t.Errorf("still running %s after Close: %s", leaving, strings.Join(programs, ", "))
	}
	if len(helpers) > 0 {
		t.Logf("Chrome left helpers behind, end them by hand: %s", strings.Join(helpers, ", "))
	}
}

// onlyBun is a PATH with Bun and without Node.js, as on the machine of a person who only uses Bun.
func onlyBun(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"bun", "bunx"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("this test needs Bun: %v", err)
		}
		if err := os.Symlink(path, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// capsEnv is a setting of the Playwright server: with the value "vision" it also lists visionTool. That shows whether
// the server has read a variable, also one that a runtime adds after the start, which ps does not show.
const (
	capsEnv    = "PLAYWRIGHT_MCP_CAPS"
	visionTool = "playwright_browser_mouse_click_xy"
)

// startPlaywright starts the pinned server with a launcher, and passes it the variables in extra too. The host holds
// secrets, and the working directory has a .env file, which Bun loads into some of the programs it runs.
func startPlaywright(ctx context.Context, t *testing.T, launcher Launcher, extra ...string) *Hub {
	t.Helper()
	for _, name := range hostSecrets {
		t.Setenv(name, dummySecret)
	}
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte(capsEnv+"=vision\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	leases := &Leases{Root: t.TempDir()}
	dir, release, err := leases.Acquire(t.Name())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	child := PlaywrightChild(PlaywrightOptions{OutputDir: dir, Launcher: launcher})
	child.PassEnv = append(child.PassEnv, extra...)
	h := Start(ctx, child)
	t.Cleanup(func() { _ = h.Close() })
	return h
}

// A variable that does reach the server is seen, so the check for the .env file is not blind.
func TestAPassedSettingReachesPlaywright(t *testing.T) {
	t.Setenv(capsEnv, "vision")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	h := startPlaywright(ctx, t, LauncherBun, capsEnv)
	if _, ok := h.Server().Handler(visionTool); !ok {
		t.Errorf("no %s in %v (status %v)", visionTool, h.Tools(), h.Status())
	}
}

// checkFirstCall opens a page with the first call of a server and wants an answer in time.
func checkFirstCall(ctx context.Context, t *testing.T, h *Hub, url string) {
	t.Helper()
	navigate, ok := h.Server().Handler("playwright_browser_navigate")
	if !ok {
		t.Fatalf("no navigate tool: %v (status %v)", h.Tools(), h.Status())
	}
	if _, loaded := h.Server().Handler(visionTool); loaded {
		t.Error("the server has read the .env file of the working directory")
	}
	start := time.Now()
	res, err := navigate(ctx, map[string]interface{}{"url": url})
	took := time.Since(start)
	if err != nil || res.IsError || !strings.Contains(res.Content[0].Text, "synapse-test smoke") {
		t.Fatalf("navigate = %+v, %v (status %v)", res, err, h.Status())
	}
	t.Logf("%d tools, first call %s", len(h.Tools()), took.Round(time.Millisecond))
	if took > firstCall {
		t.Errorf("the first call took %s, want at most %s (DMCP-46)", took, firstCall)
	}
}

// TestPlaywrightNavigatesALocalPage runs the pinned @playwright/mcp with each launcher (go test -tags integration):
// list the tools, open a page, end. It needs Chrome, Bun and Node.js, and fails when one is missing.
func TestPlaywrightNavigatesALocalPage(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "<html><head><title>synapse-test smoke</title></head><body>ok</body></html>")
	}))
	t.Cleanup(page.Close)
	for _, tt := range []struct {
		name     string
		launcher Launcher
		path     func(*testing.T) string
	}{
		{"bun", LauncherBun, nil},
		{"npx", LauncherNpx, nil},
		{"nothing set, Bun without Node.js", LauncherAuto, onlyBun},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// ps is looked up on the PATH of the test, so the reduced one is only there for the start.
			full := os.Getenv("PATH")
			if tt.path != nil {
				t.Setenv("PATH", tt.path(t))
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			h := startPlaywright(ctx, t, tt.launcher)
			t.Setenv("PATH", full)
			checkFirstCall(ctx, t, h, page.URL)
			processes := descendants(t)
			checkEnvironments(t, processes)
			if err := h.Close(); err != nil {
				t.Error(err)
			}
			checkGone(t, processes)
		})
	}
}
