package testhub

import (
	"context"
	"sort"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpserver"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/upstream"
)

// ServerName is the endpoint's name in initialize.
const ServerName = "synapse-test"

// StatusTool reports which children are up and why the others are not.
const StatusTool = "testhub_status"

// Child is an upstream MCP server started over stdio; its tools are listed as <Prefix>_<name>.
type Child struct {
	Prefix  string
	Command string
	Args    []string
	// PassEnv names the variables the child gets, as upstream.Entry.PassEnv does: nil passes everything.
	PassEnv []string
	// Problem says why the child cannot start, as upstream.Entry.Problem does.
	Problem string
}

// Hub is the synapse-test endpoint and the children it proxies through pkg/upstream.
type Hub struct {
	server *mcpserver.Server
	proxy  *upstream.Proxy
}

// Start starts every child and registers its tools. A child that cannot start or list its tools does not stop
// the hub: its tools are absent and StatusTool says why.
func Start(ctx context.Context, children ...Child) *Hub {
	entries := make([]upstream.Entry, 0, len(children))
	for _, c := range children {
		entries = append(entries, upstream.Entry{Name: c.Prefix, Command: c.Command, Args: c.Args, PassEnv: c.PassEnv, Problem: c.Problem})
	}
	server := mcpserver.NewServer(mcpserver.ServerConfig{Name: ServerName})
	return &Hub{server: server, proxy: upstream.Register(ctx, server, StatusTool, entries...)}
}

// Status is each child's state by prefix; a running child is pinged, so one that died shows up.
func (h *Hub) Status() map[string]string { return h.proxy.Status(context.Background()) }

// Server is the endpoint to serve (stdio or HTTP).
func (h *Hub) Server() *mcpserver.Server { return h.server }

// Tools names every tool the hub lists, sorted.
func (h *Hub) Tools() []string {
	var names []string
	for _, t := range h.server.ListTools() {
		names = append(names, t.Name)
	}
	sort.Strings(names)
	return names
}

// Close stops every child and returns what failed.
func (h *Hub) Close() error { return h.proxy.Close() }
