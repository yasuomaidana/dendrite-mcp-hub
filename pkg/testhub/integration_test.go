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
	// leaving is how long Chrome's helpers may take to end after the client has closed: at once on a quiet machine,
	// but at a load of 130 one was seen for a little more than 20 s.
	leaving = 60 * time.Second
)

// descendant is a process that this test started, directly or not.
type descendant struct {
	program string // the file name of its program, and which one of Chrome's processes it is
	line    string // its arguments and its environment: never print it, it is the developer's own
}

// descendants returns the running processes that this test started, by process id. Known ones are included when
// their parent has ended, which gives them another one.
func descendants(t *testing.T, known map[int]descendant) map[int]descendant {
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
	parents, all := map[int]int{}, map[int]descendant{}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || strings.Contains(line, "<defunct>") {
			continue
		}
		pid, _ := strconv.Atoi(fields[0])
		parents[pid], _ = strconv.Atoi(fields[1])
		program := filepath.Base(fields[2])
		for _, field := range fields {
			if strings.HasPrefix(field, "--type=") {
				program += " " + field
			}
		}
		all[pid] = descendant{program, line}
	}
	out := map[int]descendant{}
	for pid, d := range all {
		root := pid
		for root > 1 && root != os.Getpid() {
			root = parents[root]
		}
		before, was := known[pid]
		if pid != os.Getpid() && pid != ps.Process.Pid && (root == os.Getpid() || was && before.program == d.program) {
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

// checkGone wants every one of these processes to end.
func checkGone(t *testing.T, processes map[int]descendant) {
	t.Helper()
	var left map[int]descendant
	for end := time.Now().Add(leaving); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if left = descendants(t, processes); len(left) == 0 {
			return
		}
	}
	for pid, p := range left {
		t.Errorf("%s (%d) still runs %s after Close", p.program, pid, leaving)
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
			navigate, ok := h.Server().Handler("playwright_browser_navigate")
			if !ok {
				t.Fatalf("no navigate tool: %v (status %v)", h.Tools(), h.Status())
			}
			if _, loaded := h.Server().Handler(visionTool); loaded {
				t.Error("the server has read the .env file of the working directory")
			}
			start := time.Now()
			res, err := navigate(ctx, map[string]interface{}{"url": page.URL})
			took := time.Since(start)
			if err != nil || res.IsError || !strings.Contains(res.Content[0].Text, "synapse-test smoke") {
				t.Fatalf("navigate = %+v, %v (status %v)", res, err, h.Status())
			}
			processes := descendants(t, nil)
			t.Logf("%d tools, first call %s, %d processes", len(h.Tools()), took.Round(time.Millisecond), len(processes))
			if took > firstCall {
				t.Errorf("the first call took %s, want at most %s (DMCP-46)", took, firstCall)
			}
			checkEnvironments(t, processes)
			if err := h.Close(); err != nil {
				t.Error(err)
			}
			checkGone(t, processes)
		})
	}
}
