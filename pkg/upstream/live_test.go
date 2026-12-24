//go:build penpotlive

package upstream_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yasuomaidana/dendrite-mcp-hub/internal/proctree"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpserver"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/upstream"
)

// The official package builds itself with pnpm, which it starts through corepack. Node.js 25 and later come without
// corepack, and corepack takes the newest pnpm, whose version 12 refuses this package; 10.31.0 is the version that
// the package's own packages/server/package.json names.
const (
	corepack = "corepack@0.37.0"
	pnpm     = "pnpm@10.31.0"
)

// freePorts are n ports of this machine that nothing listens on.
func freePorts(t *testing.T, n int) []string {
	t.Helper()
	var ports []string
	for range n {
		l, err := net.Listen("tcp", "localhost:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = l.Close() }() // all stay open until all are chosen
		_, port, _ := net.SplitHostPort(l.Addr().String())
		ports = append(ports, port)
	}
	return ports
}

// startOfficialServer runs the pinned package with a home directory of its own, waits until it listens and
// returns its MCP address and a function that stops it with everything it started.
func startOfficialServer(t *testing.T) (address string, stop func()) {
	t.Helper()
	ports, home := freePorts(t, 3), t.TempDir()
	log, err := os.Create(home + "/server.log")
	if err != nil {
		t.Fatal(err)
	}
	launch := fmt.Sprintf("corepack install -g %s && exec penpot-mcp", pnpm)
	cmd := exec.Command("npx", "-y", "-p", corepack, "-p", upstream.OfficialPenpotPackage, "-c", launch)
	cmd.Dir, cmd.Stdout, cmd.Stderr = home, log, log
	// Only what it needs: the Penpot access token of the other live test is not passed on.
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "COREPACK_ENABLE_DOWNLOAD_PROMPT=0", "CI=1",
		"PENPOT_MCP_SERVER_PORT=" + ports[0], "PENPOT_MCP_WEBSOCKET_PORT=" + ports[1], "PENPOT_MCP_REPL_PORT=" + ports[2],
		"WS_URI=http://localhost:" + ports[1]}
	proctree.Isolate(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("npx (Node.js) is needed to start %s: %v", upstream.OfficialPenpotPackage, err)
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	stop = func() { proctree.Kill(cmd, ended); _ = log.Close() }
	t.Cleanup(stop)
	output := func() string {
		raw, _ := os.ReadFile(log.Name())
		return string(raw[max(0, len(raw)-3000):])
	}
	for deadline := time.Now().Add(5 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		if conn, err := net.Dial("tcp", "localhost:"+ports[0]); err == nil {
			_ = conn.Close()
			return "http://localhost:" + ports[0] + "/mcp", stop
		}
		select {
		case <-ended:
			t.Fatalf("the server ended at the start:\n%s", output())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server does not listen after 5 minutes:\n%s", output())
		}
	}
}

// The pinned official server behind the hub. No browser tab is connected to it, which is what an agent finds
// when nobody has Penpot open; drawing on a canvas needs a person and is not tested.
func TestLiveOfficialPenpotServer(t *testing.T) {
	entry := upstream.OfficialPenpot()
	address, stop := startOfficialServer(t)
	entry.URL, entry.Disabled = address, false
	srv, _ := hub(t, entry)
	checkOfficialTools(t, srv, entry.Name)

	if res := callLive(t, srv, entry.Name+"_penpot_api_info", map[string]interface{}{"type": "Board"}); res.IsError || !strings.Contains(res.Content[0].Text, "Board") {
		t.Errorf("penpot_api_info works without a browser: %+v", res)
	}
	res := callLive(t, srv, entry.Name+"_execute_code", map[string]interface{}{"code": "return 1"})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "No Penpot plugin instances are currently connected") {
		t.Errorf("execute_code without a browser tab must be a clear tool error: %+v", res)
	}

	stop()
	if res := callLive(t, srv, entry.Name+"_high_level_overview", nil); !res.IsError {
		t.Errorf("a call to the stopped server must be a tool error: %+v", res)
	}
	wantPrefix(t, "status of the stopped server", status(t, srv)[entry.Name], "unavailable: ")
}

// checkOfficialTools checks the tools that the hub lists for the entry, and the status line.
func checkOfficialTools(t *testing.T, srv *mcpserver.Server, entry string) {
	t.Helper()
	var tools []string
	for _, tool := range srv.ListTools() {
		if name, ok := strings.CutPrefix(tool.Name, entry+"_"); ok {
			tools = append(tools, name)
			if tool.Description == "" || tool.InputSchema["type"] != "object" {
				t.Errorf("%s: description %q, schema %v", name, tool.Description, tool.InputSchema)
			}
		}
	}
	slices.Sort(tools)
	if want := []string{"execute_code", "export_shape", "high_level_overview", "import_image", "penpot_api_info"}; !slices.Equal(tools, want) {
		t.Errorf("tools = %v, want %v", tools, want)
	}
	if got, want := status(t, srv)[entry], fmt.Sprintf("ok: %d tools", len(tools)); got != want {
		t.Errorf("status = %q, want %q", got, want)
	}
}

// callLive calls a proxied tool, which must answer within a few seconds.
func callLive(t *testing.T, srv *mcpserver.Server, tool string, args map[string]interface{}) *mcpserver.CallToolResult {
	t.Helper()
	handler, ok := srv.Handler(tool)
	if !ok {
		t.Fatalf("no tool %s (status %v)", tool, status(t, srv))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := handler(ctx, args)
	if err != nil || ctx.Err() != nil || len(res.Content) == 0 {
		t.Fatalf("%s = %+v, %v (%v)", tool, res, err, ctx.Err())
	}
	return res
}
