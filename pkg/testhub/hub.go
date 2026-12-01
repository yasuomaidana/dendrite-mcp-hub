package testhub

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpclient"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpserver"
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
}

// Hub is the synapse-test endpoint and the children it proxies.
type Hub struct {
	server  *mcpserver.Server
	clients []*mcpclient.Client
	status  map[string]string
}

// Start starts every child and registers its tools. A child that cannot start or list its tools does not stop
// the hub: its tools are absent and StatusTool says why.
func Start(ctx context.Context, children ...Child) *Hub {
	h := &Hub{server: mcpserver.NewServer(mcpserver.ServerConfig{Name: ServerName}), status: map[string]string{}}
	for _, c := range children {
		n, err := h.attach(ctx, c)
		if err != nil {
			h.status[c.Prefix] = "unavailable: " + err.Error()
			continue
		}
		h.status[c.Prefix] = fmt.Sprintf("ok: %d tools", n)
	}
	mcpserver.AddTool(h.server, StatusTool, "Which upstream test servers are running, and why the others are not",
		mcpserver.PropsSchema(map[string]interface{}{}), h.statusTool)
	return h
}

// attach starts one child, connects and registers its tools; it returns how many.
func (h *Hub) attach(ctx context.Context, c Child) (int, error) {
	transport, err := mcpclient.NewStdioTransport(c.Command, c.Args...)
	if err != nil {
		return 0, err
	}
	client, _ := mcpclient.NewClient(transport, mcpclient.WithClientInfo(ServerName, mcpserver.DefaultVersion))
	tools, err := connect(ctx, client)
	if err != nil {
		_ = client.Disconnect()
		_ = transport.Close()
		return 0, err
	}
	h.clients = append(h.clients, client)
	for _, t := range tools {
		h.server.RegisterTool(mcpserver.Tool{Name: c.Prefix + "_" + t.Name, Description: t.Description, InputSchema: t.InputSchema},
			forward(client, t.Name))
	}
	return len(tools), nil
}

func connect(ctx context.Context, client *mcpclient.Client) ([]mcpclient.Tool, error) {
	if _, err := client.Connect(ctx); err != nil {
		return nil, err
	}
	return client.ListTools(ctx)
}

// forward calls name on the child and returns its answer unchanged.
func forward(client *mcpclient.Client, name string) mcpserver.ToolHandler {
	return func(ctx context.Context, args map[string]interface{}) (*mcpserver.CallToolResult, error) {
		res, err := client.CallTool(ctx, name, args)
		if err != nil {
			return mcpserver.ErrorResult("%s: %v", name, err), nil
		}
		out := &mcpserver.CallToolResult{IsError: res.IsError}
		for _, c := range res.Content {
			out.Content = append(out.Content, mcpserver.ContentItem{Type: c.Type, Text: c.Text, Data: c.Data, MimeType: c.MimeType})
		}
		return out, nil
	}
}

func (h *Hub) statusTool(context.Context, map[string]interface{}) (*mcpserver.CallToolResult, error) {
	return mcpserver.JsonResult(h.Status())
}

// Status is each child's state by prefix.
func (h *Hub) Status() map[string]string {
	out := make(map[string]string, len(h.status))
	for k, v := range h.status {
		out[k] = v
	}
	return out
}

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
func (h *Hub) Close() error {
	errs := make([]error, 0, len(h.clients))
	for _, c := range h.clients {
		errs = append(errs, c.Disconnect())
	}
	return errors.Join(errs...)
}
