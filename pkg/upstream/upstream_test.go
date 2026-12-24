package upstream_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcphttp"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpserver"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/upstream"
)

// serveEnv makes this test binary act as a stdio MCP server.
const serveEnv = "UPSTREAM_TEST_SERVE"

func TestMain(m *testing.M) {
	if os.Getenv(serveEnv) != "" {
		_ = external("stdio").ServeStdio(context.Background(), os.Stdin, os.Stdout)
		return
	}
	os.Exit(m.Run())
}

// external is the MCP server both transports expose; `where` answers with the transport it runs on.
func external(where string) *mcpserver.Server {
	s := mcpserver.NewServer(mcpserver.ServerConfig{Name: "external-" + where})
	add := func(name string, answer func(args map[string]interface{}) *mcpserver.CallToolResult) {
		mcpserver.AddTool(s, name, "test tool "+name, mcpserver.ObjectSchema(nil, map[string]interface{}{"who": mcpserver.TypedProp("string", "caller")}),
			func(_ context.Context, args map[string]interface{}) (*mcpserver.CallToolResult, error) {
				return answer(args), nil
			})
	}
	add("where", func(args map[string]interface{}) *mcpserver.CallToolResult {
		return mcpserver.TextResult(where + " answers " + args["who"].(string))
	})
	add("picture", func(map[string]interface{}) *mcpserver.CallToolResult {
		return &mcpserver.CallToolResult{Content: []mcpserver.ContentItem{{Type: "image", Data: "UE5H", MimeType: "image/png"}}}
	})
	add("die", func(map[string]interface{}) *mcpserver.CallToolResult {
		os.Exit(3)
		return nil
	})
	add("sleep", func(map[string]interface{}) *mcpserver.CallToolResult {
		time.Sleep(500 * time.Millisecond)
		return mcpserver.TextResult("awake")
	})
	return s
}

func stdioEntry(t *testing.T, name string) upstream.Entry {
	t.Helper()
	t.Setenv(serveEnv, "1")
	return upstream.Entry{Name: name, Command: os.Args[0]}
}

func httpServer(t *testing.T) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(mcphttp.Handler(external("http"), mcphttp.Options{}))
	t.Cleanup(ts.Close)
	return ts
}

// hub is a server with one tool of its own and the entries behind it.
func hub(t *testing.T, entries ...upstream.Entry) (*mcpserver.Server, *upstream.Proxy) {
	t.Helper()
	srv := mcpserver.NewServer(mcpserver.ServerConfig{Name: "hub"})
	mcpserver.AddTool(srv, "own_where", "the hub's own tool", mcpserver.PropsSchema(nil),
		func(context.Context, map[string]interface{}) (*mcpserver.CallToolResult, error) {
			return mcpserver.TextResult("hub answers"), nil
		})
	p := upstream.Register(context.Background(), srv, upstream.StatusTool, entries...)
	t.Cleanup(func() { _ = p.Close() })
	return srv, p
}

// run calls a tool through the hub's JSON-RPC entry point, as an agent does.
func run(t *testing.T, srv *mcpserver.Server, tool string) *mcpserver.CallToolResult {
	t.Helper()
	req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":{"who":"agent"}}}`
	resp := srv.HandleRequest(context.Background(), []byte(req))
	res, ok := resp.Result.(*mcpserver.CallToolResult)
	if !ok {
		t.Fatalf("%s: response %+v (error %+v)", tool, resp, resp.Error)
	}
	return res
}

// status reads the status tool.
func status(t *testing.T, srv *mcpserver.Server) map[string]string {
	t.Helper()
	out := map[string]string{}
	if err := json.Unmarshal([]byte(run(t, srv, upstream.StatusTool).Content[0].Text), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func wantPrefix(t *testing.T, what, got, prefix string) {
	t.Helper()
	if !strings.HasPrefix(got, prefix) {
		t.Errorf("%s = %q, want it to start with %q", what, got, prefix)
	}
}

// AC-1: one stdio and one HTTP server behind the same hub, a tool called through each.
func TestProxiesAStdioAndAnHTTPServer(t *testing.T) {
	srv, _ := hub(t, stdioEntry(t, "local"), upstream.Entry{Name: "remote", URL: httpServer(t).URL})
	for tool, want := range map[string]string{
		"local_where":  "stdio answers agent",
		"remote_where": "http answers agent",
		"own_where":    "hub answers",
	} {
		if res := run(t, srv, tool); res.IsError || res.Content[0].Text != want {
			t.Errorf("%s = %+v, want %q", tool, res, want)
		}
	}
	if got := status(t, srv); got["local"] != "ok: 4 tools" || got["remote"] != "ok: 4 tools" {
		t.Errorf("status = %v", got)
	}
}

func TestImagesDescriptionsAndSchemasAreReExported(t *testing.T) {
	srv, _ := hub(t, stdioEntry(t, "local"), upstream.Entry{Name: "remote", URL: httpServer(t).URL})
	for _, tool := range []string{"local_picture", "remote_picture"} {
		if got := run(t, srv, tool).Content[0]; got.Type != "image" || got.Data != "UE5H" || got.MimeType != "image/png" {
			t.Errorf("%s = %+v, want the image unchanged", tool, got)
		}
	}
	for _, tool := range srv.ListTools() {
		if tool.Name == "remote_where" && (tool.Description != "test tool where" || tool.InputSchema["properties"] == nil) {
			t.Errorf("the description and the schema must be re-exported: %+v", tool)
		}
	}
}

// AC-2: an upstream that is down from the start.
func TestAnUpstreamThatIsDownLeavesTheHubRunning(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	srv, _ := hub(t,
		upstream.Entry{Name: "refused", URL: down.URL},
		upstream.Entry{Name: "missing", Command: "/no/such/binary"},
		upstream.Entry{Name: "exits", Command: "/bin/sh", Args: []string{"-c", "echo no licence >&2; exit 1"}},
		upstream.Entry{Name: "up", URL: httpServer(t).URL},
	)
	got := status(t, srv)
	for name, reason := range map[string]string{"refused": "connection refused", "missing": "no such file", "exits": "no licence"} {
		wantPrefix(t, name, got[name], "unavailable: ")
		if !strings.Contains(got[name], reason) {
			t.Errorf("status[%s] = %q, want the reason %q", name, got[name], reason)
		}
	}
	if res := run(t, srv, "up_where"); res.Content[0].Text != "http answers agent" {
		t.Errorf("up_where = %+v", res)
	}
}

// AC-2: upstreams that stop after they were registered.
func TestAnUpstreamThatStopsLeavesTheHubRunning(t *testing.T) {
	ts := httpServer(t)
	srv, _ := hub(t, stdioEntry(t, "local"), stdioEntry(t, "steady"), upstream.Entry{Name: "remote", URL: ts.URL})
	if res := run(t, srv, "local_die"); !res.IsError {
		t.Errorf("a call that kills the upstream must be a tool error: %+v", res)
	}
	ts.CloseClientConnections()
	ts.Close()
	if res := run(t, srv, "remote_where"); !res.IsError {
		t.Errorf("a call to a stopped upstream must be a tool error: %+v", res)
	}
	got := status(t, srv)
	wantPrefix(t, "local", got["local"], "unavailable: ")
	wantPrefix(t, "remote", got["remote"], "unavailable: ")
	if !strings.Contains(got["remote"], "connection refused") {
		t.Errorf("remote = %q, want the reason", got["remote"])
	}
	if got["steady"] != "ok: 4 tools" || run(t, srv, "steady_where").IsError || run(t, srv, "own_where").IsError {
		t.Errorf("the rest of the hub must keep working: %v", got)
	}
}

// A stdio server handles one request at a time: while it works it is slow to answer, not down.
func TestABusyUpstreamIsNotReportedAsDown(t *testing.T) {
	srv, p := hub(t, stdioEntry(t, "local"))
	done := make(chan bool)
	go func() {
		handler, _ := srv.Handler("local_sleep")
		res, err := handler(context.Background(), nil)
		done <- err == nil && !res.IsError
	}()
	busy := ""
	for i := 0; i < 40 && !strings.HasPrefix(busy, "not answering: "); i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		busy = p.Status(ctx)["local"]
		cancel()
	}
	wantPrefix(t, "a busy upstream", busy, "not answering: ")
	if !<-done {
		t.Error("the status check must not disturb the running call")
	}
	if got := p.Status(context.Background())["local"]; got != "ok: 4 tools" {
		t.Errorf("after the call: %q", got)
	}
}

// AC-3: a disabled entry opens no connection and starts no process; the same entry enabled does both.
func TestADisabledEntryIsNotContacted(t *testing.T) {
	var contacts atomic.Int32
	ts := httptest.NewUnstartedServer(mcphttp.Handler(external("http"), mcphttp.Options{}))
	ts.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			contacts.Add(1)
		}
	}
	ts.Start()
	t.Cleanup(ts.Close)
	for _, disabled := range []bool{true, false} {
		marker := filepath.Join(t.TempDir(), "started")
		srv, p := hub(t,
			upstream.Entry{Name: "remote", URL: ts.URL, Disabled: disabled},
			upstream.Entry{Name: "local", Command: "/bin/sh", Args: []string{"-c", `: > "$0"`, marker}, Disabled: disabled},
		)
		got := status(t, srv)
		if err := p.Close(); err != nil {
			t.Errorf("Close = %v", err)
		}
		_, err := os.Stat(marker)
		if reached, started := contacts.Load() > 0, err == nil; reached == disabled || started == disabled {
			t.Errorf("disabled=%v: http contacted=%v, process started=%v", disabled, reached, started)
		}
		if _, listed := srv.Handler("remote_where"); listed == disabled {
			t.Errorf("disabled=%v: remote_where listed=%v", disabled, listed)
		}
		if disabled && (got["remote"] != "disabled" || got["local"] != "disabled") {
			t.Errorf("status = %v", got)
		}
	}
}

func TestTheOfficialPenpotServerIsOptIn(t *testing.T) {
	e := upstream.OfficialPenpot()
	if !e.Disabled || e.URL != "http://localhost:4401/mcp" || e.Command != "" {
		t.Fatalf("entry = %+v", e)
	}
	if strings.HasPrefix(e.Name+"_x", "penpot_") {
		t.Errorf("%q collides with the hub's own penpot_* tools", e.Name)
	}
	srv, _ := hub(t, e)
	if got := status(t, srv)[e.Name]; got != "disabled" {
		t.Errorf("status = %q", got)
	}
	e.Disabled, e.URL = false, httpServer(t).URL // a host opts in; the test never contacts port 4401
	srv, _ = hub(t, e)
	if res := run(t, srv, e.Name+"_where"); res.IsError {
		t.Errorf("an enabled entry is proxied: %+v", res)
	}
}

func TestAnInvalidEntryIsReportedAndTheOthersWork(t *testing.T) {
	url := httpServer(t).URL
	srv, p := hub(t,
		upstream.Entry{Name: "good", URL: url},
		upstream.Entry{Name: "good", URL: url},
		upstream.Entry{URL: url},
		upstream.Entry{Name: "neither"},
		upstream.Entry{Name: "both", URL: url, Command: "/bin/sh"},
		upstream.Entry{Name: "scheme", URL: "ftp://127.0.0.1/mcp?token=hunter2"},
		upstream.Entry{Name: "garbled", URL: "http://%zz?token=hunter2"},
	)
	want := map[string]string{
		"good":           "ok: 4 tools",
		"entry 2 (good)": "unavailable: another entry has this name",
		"entry 3":        "unavailable: the entry has no name",
		"neither":        "unavailable: the entry needs either a command or a url",
		"both":           "unavailable: the entry needs either a command or a url",
		"scheme":         "unavailable: the url is not a valid http or https address",
		"garbled":        "unavailable: the url is not a valid http or https address",
	}
	got := p.Status(context.Background())
	if len(got) != len(want) {
		t.Errorf("status = %v", got)
	}
	for name, state := range want {
		if got[name] != state {
			t.Errorf("status[%s] = %q, want %q", name, got[name], state)
		}
	}
	if run(t, srv, "good_where").IsError {
		t.Error("the valid entry must work")
	}
}

func TestAnUpstreamNeverReplacesAToolOfTheHub(t *testing.T) {
	srv, _ := hub(t, upstream.Entry{Name: "own", URL: httpServer(t).URL})
	if res := run(t, srv, "own_where"); res.Content[0].Text != "hub answers" {
		t.Errorf("own_where = %+v, want the hub's own tool", res)
	}
	if got := status(t, srv)["own"]; got != "ok: 3 tools (skipped, name taken: own_where)" {
		t.Errorf("status = %q", got)
	}
}

// The hosted servers take a personal key in the URL: agents read the status and the tool errors.
func TestSecretsInTheURLAreNotShown(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	up := httpServer(t)
	secret := func(base string) string {
		return strings.Replace(base, "http://", "http://user:hunter2@", 1) + "/mcp?userToken=hunter2"
	}
	srv, p := hub(t, upstream.Entry{Name: "down", URL: secret(down.URL)}, upstream.Entry{Name: "stops", URL: secret(up.URL)})
	if got := status(t, srv)["stops"]; got != "ok: 4 tools" {
		t.Fatalf("the credentials must still reach the server: %q", got)
	}
	up.CloseClientConnections()
	up.Close()
	shown := []string{run(t, srv, "stops_where").Content[0].Text}
	for _, state := range status(t, srv) {
		shown = append(shown, state)
	}
	if err := p.Close(); err != nil {
		shown = append(shown, err.Error())
	}
	if !slices.ContainsFunc(shown, func(s string) bool { return strings.Contains(s, strings.TrimPrefix(down.URL, "http://")) }) {
		t.Errorf("the address must stay readable: %q", shown)
	}
	for _, s := range shown {
		if strings.Contains(s, "hunter2") {
			t.Errorf("a secret is shown: %q", s)
		}
	}
}

// Some servers report a failure as an ordinary text: an agent would take it for a result.
func TestAFailureWrittenAsTextIsAToolError(t *testing.T) {
	const failure = "http answers "
	url := httpServer(t).URL
	srv, _ := hub(t, upstream.Entry{Name: "plain", URL: url}, upstream.Entry{Name: "marked", URL: url, FailurePrefix: failure})
	if res := run(t, srv, "plain_where"); res.IsError {
		t.Errorf("without a prefix the answer is passed on: %+v", res)
	}
	if res := run(t, srv, "marked_where"); !res.IsError || res.Content[0].Text != failure+"agent" {
		t.Errorf("marked_where = %+v, want its own text as an error", res)
	}
	if res := run(t, srv, "marked_picture"); res.IsError {
		t.Errorf("another answer is no failure: %+v", res)
	}
	if got := upstream.OfficialPenpot().FailurePrefix; got != "Tool execution failed: " {
		t.Errorf("prefix of the official server = %q", got)
	}
}
