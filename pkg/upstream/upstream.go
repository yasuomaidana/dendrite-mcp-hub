package upstream

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpclient"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpserver"
)

// StatusTool is the usual name of the status tool; a host with several proxies on one server names each.
const StatusTool = "upstream_status"

// pingTimeout bounds the liveness check of one upstream when the status is read.
const pingTimeout = 3 * time.Second

// Proxy is the set of entries registered on one hub server.
type Proxy struct {
	server    *mcpserver.Server
	upstreams []*upstream
	cleanup   sync.WaitGroup // transports of failed entries that are still closing
}

// upstream is one entry and its connection. It does not change after Register returns.
type upstream struct {
	Entry
	label   string            // the key in the status: the entry's name, unless that is missing or taken
	client  *mcpclient.Client // nil when the entry is disabled or could not be reached
	tools   []mcpclient.Tool
	skipped []string // tools whose hub name was taken
	err     error    // why client is nil
}

// Register connects to every enabled entry, all at the same time, and adds their tools and the status tool to
// srv. It does not fail: an entry that is invalid, down or silent has no tools and the status says why. A tool
// srv already has is never replaced. ctx bounds the connecting only: Register returns when it ends, and an entry
// that did not answer by then is stopped in the background, which Close waits for. An upstream that was down, or that
// restarts later, is picked up by registering again, not by itself.
func Register(ctx context.Context, srv *mcpserver.Server, statusTool string, entries ...Entry) *Proxy {
	p := &Proxy{server: srv}
	names := map[string]bool{}
	for i, e := range entries {
		p.upstreams = append(p.upstreams, prepare(i+1, e, names[e.Name]))
		names[e.Name] = true
	}
	p.each(func(_ int, u *upstream) {
		if u.err == nil && !u.Disabled {
			p.connect(ctx, u)
		}
	})
	mcpserver.AddTool(srv, statusTool, "Which upstream servers are running, and why the others are not",
		mcpserver.PropsSchema(map[string]interface{}{}),
		func(ctx context.Context, _ map[string]interface{}) (*mcpserver.CallToolResult, error) {
			return mcpserver.JsonResult(p.Status(ctx))
		})
	for _, u := range p.upstreams {
		p.export(u)
	}
	return p
}

// prepare labels the n-th entry and checks it without contacting anything.
func prepare(n int, e Entry, taken bool) *upstream {
	switch {
	case e.Name == "":
		return &upstream{Entry: e, label: fmt.Sprintf("entry %d", n), err: errors.New("the entry has no name")}
	case taken:
		return &upstream{Entry: e, label: fmt.Sprintf("entry %d (%s)", n, e.Name), err: errors.New("another entry has this name")}
	}
	return &upstream{Entry: e, label: e.Name, err: e.check()}
}

// each runs fn for every upstream at the same time and waits for all of them.
func (p *Proxy) each(fn func(i int, u *upstream)) {
	var wg sync.WaitGroup
	for i, u := range p.upstreams {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(i, u)
		}()
	}
	wg.Wait()
}

// connect opens the upstream and lists its tools; on failure it records why and cleans up without waiting.
func (p *Proxy) connect(ctx context.Context, u *upstream) {
	transport, err := u.open()
	if err != nil {
		u.err = err
		return
	}
	hub := p.server.Info()
	client, _ := mcpclient.NewClient(transport, mcpclient.WithClientInfo(hub.Name, hub.Version))
	if _, err = client.Connect(ctx); err == nil {
		u.tools, err = client.ListTools(ctx)
	}
	if err != nil {
		u.err = err
		p.cleanup.Add(1)
		go func() {
			defer p.cleanup.Done()
			_ = transport.Close()
		}()
		return
	}
	u.client = client
}

// export lists the upstream's tools on the hub server under its prefix.
func (p *Proxy) export(u *upstream) {
	for _, t := range u.tools {
		name := u.Name + "_" + t.Name
		if _, taken := p.server.Handler(name); taken {
			u.skipped = append(u.skipped, name)
			continue
		}
		mcpserver.AddTool(p.server, name, t.Description, t.InputSchema, u.forward(t.Name))
	}
}

// forward calls the upstream's tool and returns its answer; a failure is a tool error the agent can read.
func (u *upstream) forward(tool string) mcpserver.ToolHandler {
	return func(ctx context.Context, args map[string]interface{}) (*mcpserver.CallToolResult, error) {
		res, err := u.client.CallTool(ctx, tool, args)
		if err != nil {
			return mcpserver.ErrorResult("%s: %s", tool, u.explain(err)), nil
		}
		out := &mcpserver.CallToolResult{Content: make([]mcpserver.ContentItem, 0, len(res.Content))}
		for _, c := range res.Content {
			out.Content = append(out.Content, mcpserver.ContentItem(c))
		}
		out.IsError = u.FailurePrefix != "" && len(out.Content) > 0 && strings.HasPrefix(out.Content[0].Text, u.FailurePrefix)
		return out, nil
	}
}

// Status is the state of each entry by name: "ok: ...", "disabled", "unavailable: <why>", or "not answering:
// <why>" when a connected upstream is silent, which can also mean it is busy with a call. Connected upstreams
// are pinged, so one that stopped after Register shows up here.
func (p *Proxy) Status(ctx context.Context) map[string]string {
	states := make([]string, len(p.upstreams))
	p.each(func(i int, u *upstream) { states[i] = u.state(ctx) })
	out := make(map[string]string, len(states))
	for i, u := range p.upstreams {
		out[u.label] = states[i]
	}
	return out
}

func (u *upstream) state(ctx context.Context) string {
	if u.err != nil {
		return "unavailable: " + u.explain(u.err)
	}
	if u.Disabled {
		return "disabled"
	}
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	// ErrInvalidResponse is an answer: the server runs, it only does not implement ping.
	if _, err := u.client.Ping(ctx); err != nil && !errors.Is(err, mcpclient.ErrInvalidResponse) {
		if ctx.Err() != nil {
			return "not answering: " + u.explain(err)
		}
		return "unavailable: " + u.explain(err)
	}
	ok := fmt.Sprintf("ok: %d tools", len(u.tools)-len(u.skipped))
	if len(u.skipped) > 0 {
		ok += " (skipped, name taken: " + strings.Join(u.skipped, ", ") + ")"
	}
	return ok
}

// Close disconnects every upstream, stops the child processes, waits until they are gone and returns what failed.
func (p *Proxy) Close() error {
	defer p.cleanup.Wait()
	errs := make([]error, len(p.upstreams))
	p.each(func(i int, u *upstream) {
		if u.client == nil {
			return
		}
		if err := u.client.Disconnect(); err != nil {
			errs[i] = fmt.Errorf("%s: %s", u.label, u.explain(err))
		}
	})
	return errors.Join(errs...)
}
