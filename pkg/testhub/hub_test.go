package testhub

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpserver"
)

// childEnv selects what this test binary does when the hub starts it as an upstream MCP server.
const childEnv = "TESTHUB_CHILD"

// TestChildServer is the child process body, not a test: it returns at once unless childEnv is set.
func TestChildServer(_ *testing.T) {
	switch os.Getenv(childEnv) {
	case "":
		return
	case "serve":
		s := mcpserver.NewServer(mcpserver.ServerConfig{Name: "upstream"})
		mcpserver.AddTool(s, "browser_navigate", "Open a URL", mcpserver.PropsSchema(map[string]interface{}{"url": mcpserver.TypedProp("string", "URL")}),
			func(_ context.Context, args map[string]interface{}) (*mcpserver.CallToolResult, error) {
				return mcpserver.TextResult("navigated to " + args["url"].(string)), nil
			})
		mcpserver.AddTool(s, "browser_fail", "Always fails", mcpserver.PropsSchema(map[string]interface{}{}),
			func(context.Context, map[string]interface{}) (*mcpserver.CallToolResult, error) {
				return mcpserver.ErrorResult("no page"), nil
			})
		mcpserver.AddTool(s, "browser_crash", "Kills the server", mcpserver.PropsSchema(map[string]interface{}{}),
			func(context.Context, map[string]interface{}) (*mcpserver.CallToolResult, error) {
				os.Exit(3)
				return nil, nil
			})
		_ = s.ServeStdio(context.Background(), os.Stdin, os.Stdout)
	}
	os.Exit(0) // "exit" and the end of "serve": the process ends
}

// child runs this test binary in mode under prefix.
func child(t *testing.T, prefix, mode string) Child {
	t.Helper()
	t.Setenv(childEnv, mode)
	return Child{Prefix: prefix, Command: os.Args[0], Args: []string{"-test.run=^TestChildServer$"}}
}

func call(t *testing.T, h *Hub, tool string, args map[string]interface{}) *mcpserver.CallToolResult {
	t.Helper()
	handler, ok := h.Server().Handler(tool)
	if !ok {
		t.Fatalf("hub lists no %s; it has %v", tool, h.Tools())
	}
	res, err := handler(context.Background(), args)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestHubProxiesAChildUnderItsPrefix(t *testing.T) {
	h := Start(context.Background(), child(t, "playwright", "serve"))
	t.Cleanup(func() { _ = h.Close() })
	want := []string{"playwright_browser_crash", "playwright_browser_fail", "playwright_browser_navigate", StatusTool}
	if got := h.Tools(); !reflect.DeepEqual(got, want) {
		t.Fatalf("tools = %v, want %v", got, want)
	}
	if res := call(t, h, "playwright_browser_navigate", map[string]interface{}{"url": "http://127.0.0.1/x"}); res.IsError || res.Content[0].Text != "navigated to http://127.0.0.1/x" {
		t.Errorf("navigate = %+v", res)
	}
	if res := call(t, h, "playwright_browser_fail", nil); !res.IsError || !strings.HasSuffix(res.Content[0].Text, ": no page") {
		t.Errorf("an upstream error must come back as a tool error with its message: %+v", res)
	}
	if h.Server().Info().Name != ServerName {
		t.Errorf("server name = %q", h.Server().Info().Name)
	}
}

func TestHubReportsAChildThatDiesDuringACall(t *testing.T) {
	h := Start(context.Background(), child(t, "playwright", "serve"))
	res := call(t, h, "playwright_browser_crash", nil)
	if !res.IsError || !strings.HasPrefix(res.Content[0].Text, "browser_crash: ") {
		t.Errorf("a dead child must give a tool error: %+v", res)
	}
	_ = h.Close()
}

func TestHubKeepsGoingWithoutAChild(t *testing.T) {
	h := Start(context.Background(),
		Child{Prefix: "missing", Command: "/no/such/binary"},
		child(t, "silent", "exit"),
	)
	t.Cleanup(func() { _ = h.Close() })
	if got := h.Tools(); !reflect.DeepEqual(got, []string{StatusTool}) {
		t.Errorf("tools = %v, want only %s", got, StatusTool)
	}
	var status map[string]string
	if err := json.Unmarshal([]byte(call(t, h, StatusTool, nil).Content[0].Text), &status); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"missing", "silent"} {
		if !strings.HasPrefix(status[prefix], "unavailable: ") {
			t.Errorf("status[%s] = %q, want unavailable", prefix, status[prefix])
		}
	}
	if !reflect.DeepEqual(h.Status(), status) {
		t.Errorf("Status() = %v, the tool said %v", h.Status(), status)
	}
}

func TestHubStatusCountsTools(t *testing.T) {
	h := Start(context.Background(), child(t, "playwright", "serve"))
	t.Cleanup(func() { _ = h.Close() })
	if got := h.Status()["playwright"]; got != "ok: 3 tools" {
		t.Errorf("status = %q", got)
	}
}

func TestCloseWithNoChildren(t *testing.T) {
	if err := Start(context.Background()).Close(); err != nil {
		t.Errorf("Close = %v", err)
	}
}
