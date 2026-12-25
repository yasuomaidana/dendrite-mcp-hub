package mcpclient_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpclient"
)

// asked is what askingServer sends before it answers a tool call: a notification, which gets no reply, and
// three requests, which each get one.
var asked = []string{
	`{"jsonrpc":"2.0","method":"notifications/message","params":{"data":"hi"}}`,
	`{"jsonrpc":"2.0","id":0,"method":"ping"}`,
	`{"jsonrpc":"2.0","id":"s-1","method":"roots/list"}`,
	`{"jsonrpc":"2.0","id":41,"method":"sampling/createMessage","params":{}}`,
}

// replies are the client's answers to asked, sorted.
var replies = []string{
	`{"jsonrpc":"2.0","id":"s-1","error":{"code":-32601,"message":"method not found: roots/list"}}`,
	`{"jsonrpc":"2.0","id":0,"result":{}}`,
	`{"jsonrpc":"2.0","id":41,"error":{"code":-32601,"message":"method not found: sampling/createMessage"}}`,
}

// askingServer is an MCP server that answers a tool call only after the client answered its own requests.
type askingServer struct {
	capabilities chan string // what initialize announced
	answers      chan string // the client's replies, as received
}

func newAskingServer() *askingServer {
	return &askingServer{capabilities: make(chan string, 1), answers: make(chan string, 16)}
}

// handle processes one message of the client and writes what the server says to it.
func (a *askingServer) handle(line []byte, send func(string)) {
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Capabilities json.RawMessage `json:"capabilities"`
		} `json:"params"`
	}
	_ = json.Unmarshal(line, &msg)
	switch msg.Method {
	case "":
		a.answers <- string(line)
	case "initialize":
		a.capabilities <- string(msg.Params.Capabilities)
		send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":%s}`, msg.ID, initOK))
	case "tools/call":
		for _, request := range asked {
			send(request)
		}
		var content []map[string]string
		for _, text := range []string{<-a.capabilities, <-a.answers, <-a.answers, <-a.answers} {
			content = append(content, map[string]string{"type": "text", "text": text})
		}
		result, _ := json.Marshal(map[string]interface{}{"content": content})
		send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":%s}`, msg.ID, result))
	}
}

// helperAsking runs askingServer on stdio.
func helperAsking() {
	srv := newAskingServer()
	for sc := requests(); sc.Scan(); {
		go srv.handle([]byte(sc.Text()), func(line string) { fmt.Println(line) })
	}
}

// flooded is how many pings helperFlood sends: their answers do not fit in a pipe's buffer.
const flooded = 5000

// helperFlood sends its pings without reading stdin, then answers the call, and answers the second
// call once it has read that and every reply.
func helperFlood() {
	sc := requests()
	sc.Scan()
	sendPings(os.Stdout, flooded, "%s\n")
	fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{}}`)
	for i := 0; i < flooded+1; i++ {
		sc.Scan()
	}
	fmt.Println(`{"jsonrpc":"2.0","id":2,"result":{}}`)
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// helperDeaf sends its pings, answers the first call and never reads again, not even the end of stdin.
func helperDeaf() {
	requests().Scan()
	sendPings(os.Stdout, flooded, "%s\n")
	fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{}}`)
	time.Sleep(time.Hour)
}

// sendPings writes n ping requests, each in the given frame.
func sendPings(w io.Writer, n int, frame string) {
	for i := 0; i < n; i++ {
		_, _ = fmt.Fprintf(w, frame, fmt.Sprintf(`{"jsonrpc":"2.0","id":"flood-%d","method":"ping"}`, i))
	}
}

// pingingHTTP is a streamable HTTP server that sends n pings on the stream of a call and answers the call once it
// has every reply. onReply runs for each reply before it is accepted.
func pingingHTTP(t *testing.T, n int, onReply func(*http.Request)) (*mcpclient.StreamableHTTPTransport, *httptest.Server) {
	t.Helper()
	accepted := make(chan struct{}, n)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"method"`) {
			onReply(r)
			w.WriteHeader(http.StatusAccepted)
			accepted <- struct{}{}
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sendPings(w, n, "data: %s\n\n")
		w.(http.Flusher).Flush()
		for i := 0; i < n; i++ {
			select {
			case <-accepted:
			case <-r.Context().Done():
				return
			}
		}
		_, _ = fmt.Fprint(w, "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}\n\n")
	}))
	return mcpclient.NewStreamableHTTPTransport(ts.URL, nil), ts
}

// askingHTTP runs askingServer over streamable HTTP: a request opens an SSE stream, anything else gets a 202.
func askingHTTP(t *testing.T) *mcpclient.StreamableHTTPTransport {
	t.Helper()
	srv := newAskingServer()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"method"`) || !strings.Contains(string(body), `"id"`) {
			w.WriteHeader(http.StatusAccepted)
		} else {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		srv.handle(body, func(line string) {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", line)
			w.(http.Flusher).Flush()
		})
	}))
	t.Cleanup(ts.Close)
	t.Cleanup(func() { close(srv.answers) }) // runs before ts.Close, which waits for a call still held up
	return mcpclient.NewStreamableHTTPTransport(ts.URL, ts.Client())
}

// The regression of DMCP-46: a server that asks its client something used to wait for an answer that never came.
func TestServerRequestsAreAnsweredDuringACall(t *testing.T) {
	transports := map[string]func(*testing.T) mcpclient.Transport{
		"stdio":           func(t *testing.T) mcpclient.Transport { return startHelper(t, "asking") },
		"streamable http": func(t *testing.T) mcpclient.Transport { return askingHTTP(t) },
	}
	for name, open := range transports {
		t.Run(name, func(t *testing.T) {
			client, err := mcpclient.NewClient(open(t))
			requireOK(t, err)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err = client.Connect(ctx)
			requireOK(t, err)
			res, err := client.CallTool(ctx, "any", nil)
			requireOK(t, err)
			var got []string
			for _, item := range res.Content {
				got = append(got, item.Text)
			}
			expect(t, got[0] == `{}`, "announced capabilities = %s, want none", got[0])
			sort.Strings(got[1:])
			expect(t, equalJSON(t, got[1:], replies), "replies = %v, want %v", got[1:], replies)
			requireOK(t, client.Disconnect())
		})
	}
}

// equalJSON compares two lists of JSON documents, whatever the order of their members.
func equalJSON(t *testing.T, got, want []string) bool {
	t.Helper()
	return canonical(t, got) == canonical(t, want)
}

func canonical(t *testing.T, docs []string) string {
	t.Helper()
	var out []string
	for _, doc := range docs {
		var v interface{}
		requireOK(t, json.Unmarshal([]byte(doc), &v))
		text, err := json.Marshal(v)
		requireOK(t, err)
		out = append(out, string(text))
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

// Answering must not stop the reader: this server reads nothing until the client has read all its requests.
func TestStdioAnswersDoNotBlockTheReader(t *testing.T) {
	tr := startHelper(t, "flood")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := tr.Send(ctx, rpc(1, "x"))
	requireOK(t, err)
	_, err = tr.Send(ctx, rpc(2, "x"))
	requireOK(t, err)
}

// maxAnswers is how many replies the client may write at once over HTTP, where each one can take a connection.
const maxAnswers = 8

// One connection for each reply runs out of sockets when a server asks a lot: replies got lost and held up the call.
func TestStreamableBoundsConcurrentAnswers(t *testing.T) {
	var now, peak atomic.Int64
	tr, ts := pingingHTTP(t, 400, func(*http.Request) {
		n := now.Add(1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(2 * time.Millisecond) // long enough for replies to overlap
		now.Add(-1)
	})
	t.Cleanup(ts.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := tr.Send(ctx, rpc(1, "x"))
	requireOK(t, err)
	expect(t, peak.Load() > 1 && peak.Load() <= maxAnswers, "replies at once = %d, want 2 to %d", peak.Load(), maxAnswers)
	requireOK(t, tr.Close())
}

func TestStreamableCloseEndsAnswersBeingWritten(t *testing.T) {
	const pings = 3 * maxAnswers // some replies are being written, the others wait for their turn
	writing := make(chan struct{}, pings)
	tr, ts := pingingHTTP(t, pings, func(r *http.Request) {
		writing <- struct{}{}
		<-r.Context().Done() // the server never accepts a reply: only the client ends the write
	})
	call := make(chan error, 1)
	go func() {
		_, err := tr.Send(context.Background(), rpc(1, "x"))
		call <- err
	}()
	within(t, 10*time.Second, "the first replies", func() {
		for i := 0; i < maxAnswers; i++ {
			<-writing
		}
	})
	within(t, 10*time.Second, "Close", func() { _ = tr.Close() })
	within(t, 10*time.Second, "the waiting call", func() {
		err := <-call
		expect(t, errors.Is(err, mcpclient.ErrTransportClosed), "waiting call: %v", err)
	})
	within(t, 10*time.Second, "the server", ts.Close) // it waits for every reply still being written
}

func TestStdioCloseEndsAnswersBeingWritten(t *testing.T) {
	before := runtime.NumGoroutine()
	tr := startHelper(t, "deaf")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := tr.Send(ctx, rpc(1, "x"))
	requireOK(t, err)
	expect(t, runtime.NumGoroutine() > before+100, "no reply is waiting for the pipe: %d goroutines", runtime.NumGoroutine())
	within(t, 10*time.Second, "Close", func() { requireOK(t, tr.Close()) })
	within(t, 10*time.Second, "the blocked replies", func() {
		for runtime.NumGoroutine() > before+10 {
			time.Sleep(5 * time.Millisecond)
		}
	})
	_, err = tr.Send(ctx, rpc(2, "x"))
	requireErr(t, err)
}
