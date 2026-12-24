package penpot

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpserver"
)

// Defaults of Options.
const (
	DefaultMaxBytes = 32 << 10
	DefaultTimeout  = 20 * time.Second
)

// Options tunes the tools; the zero value is ready to use.
type Options struct {
	// MaxBytes limits the text of one answer; zero means DefaultMaxBytes.
	MaxBytes int
	// Timeout bounds one read from Penpot; zero means DefaultTimeout.
	Timeout time.Duration
	// Secrets are texts, such as the access token, that are removed from every error.
	Secrets []string
}

// Register adds the penpot_* tools to a server. With a nil port, which is how a host says that it has no
// Penpot, the tools are listed and every call answers that Penpot is not configured.
func Register(srv *mcpserver.Server, port Port, opts Options) {
	opts.MaxBytes = cmp.Or(opts.MaxBytes, DefaultMaxBytes)
	opts.Timeout = cmp.Or(opts.Timeout, DefaultTimeout)
	for _, t := range tools {
		props := map[string]interface{}{}
		for _, name := range append(t.required, t.optional...) {
			props[name] = properties[name]
		}
		schema := mcpserver.PropsSchema(props)
		if len(t.required) > 0 {
			schema = mcpserver.ObjectSchema(t.required, props)
		}
		mcpserver.AddTool(srv, t.name, t.description, schema, t.handler(port, opts))
	}
}

// request is the arguments of a call and the size limit of its answer.
type request struct {
	Link
	Query  string `json:"query"`
	Offset int    `json:"offset"`
	Depth  *int   `json:"depth"`
	limit  int
}

var properties = map[string]interface{}{
	"file_id":  mcpserver.TypedProp("string", "Design file id, from penpot_files or a Penpot link"),
	"page_id":  mcpserver.TypedProp("string", "Page id, from penpot_pages or a Penpot link"),
	"frame_id": mcpserver.TypedProp("string", "Frame (board) id, from penpot_frames or a Penpot link"),
	"query":    mcpserver.TypedProp("string", "Keep only the items whose name contains this text, ignoring case"),
	"offset":   mcpserver.TypedProp("integer", "Continue a list: the next_offset of the previous answer"),
	"depth":    mcpserver.TypedProp("integer", "How many levels of layers to include; default: as many as fit"),
}

type tool struct {
	name, description  string
	required, optional []string
	run                func(ctx context.Context, port Port, r request) (string, error)
}

var tools = []tool{
	{"penpot_files", "List the Penpot design files that can be read", nil, []string{"query", "offset"},
		listed(func(ctx context.Context, port Port, _ request) ([]File, error) { return port.Files(ctx) },
			func(f File) string { return f.Name })},
	{"penpot_pages", "List the pages of a Penpot design file", []string{"file_id"}, []string{"query", "offset"},
		listed(func(ctx context.Context, port Port, r request) ([]Page, error) { return port.Pages(ctx, r.FileID) },
			func(p Page) string { return p.Name })},
	{"penpot_tokens", "List the design tokens of a Penpot file: name, type, value and set", []string{"file_id"}, []string{"query", "offset"},
		listed(func(ctx context.Context, port Port, r request) ([]Token, error) { return port.Tokens(ctx, r.FileID) },
			func(t Token) string { return t.Name })},
	{"penpot_tokens_css", "Render the design tokens of a Penpot file as CSS custom properties", []string{"file_id"}, nil,
		func(ctx context.Context, port Port, r request) (string, error) {
			tokens, err := port.Tokens(ctx, r.FileID)
			return whole(CSS(tokens), err, r, "read the tokens in parts with penpot_tokens")
		}},
	{"penpot_components", "List the library components of a Penpot file with their variant properties", []string{"file_id"}, []string{"query", "offset"},
		listed(func(ctx context.Context, port Port, r request) ([]Component, error) {
			return port.Components(ctx, r.FileID)
		},
			func(c Component) string { return c.Path + "/" + c.Name })},
	{"penpot_frames", "List the frames (boards) of a Penpot file or of one page, without their layers", []string{"file_id"}, []string{"page_id", "query", "offset"},
		listed(func(ctx context.Context, port Port, r request) ([]Frame, error) {
			return port.Frames(ctx, r.FileID, r.PageID)
		},
			func(f Frame) string { return f.Name })},
	{"penpot_frame", "Read the layout specification of one Penpot frame: sizes, layout, applied tokens and layers", []string{"file_id", "page_id", "frame_id"}, []string{"depth"},
		func(ctx context.Context, port Port, r request) (string, error) {
			frame, err := port.Frame(ctx, r.Link)
			if err != nil {
				return "", err
			}
			return outline(frame, r)
		}},
	{"penpot_export_svg", "Export one Penpot frame as SVG", []string{"file_id", "page_id", "frame_id"}, nil,
		func(ctx context.Context, port Port, r request) (string, error) {
			svg, err := port.ExportSVG(ctx, r.Link)
			return whole(svg, err, r, "export a smaller frame inside it")
		}},
}

// listed runs a tool that reads a list; name is the text of an item that the query looks in.
func listed[T any](read func(context.Context, Port, request) ([]T, error), name func(T) string) func(context.Context, Port, request) (string, error) {
	return func(ctx context.Context, port Port, r request) (string, error) {
		items, err := read(ctx, port, r)
		return list(items, err, r, name)
	}
}

// handler checks the arguments, runs the tool with a deadline and turns every failure into a tool error.
func (t tool) handler(port Port, opts Options) mcpserver.ToolHandler {
	return func(ctx context.Context, args map[string]interface{}) (*mcpserver.CallToolResult, error) {
		ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
		text, err := t.answer(ctx, port, args, opts.MaxBytes)
		if err != nil {
			return mcpserver.ErrorResult("%s: %s", t.name, explain(err, opts.Secrets)), nil
		}
		return mcpserver.TextResult(text), nil
	}
}

func (t tool) answer(ctx context.Context, port Port, args map[string]interface{}, limit int) (string, error) {
	if port == nil {
		return "", ErrNotConfigured
	}
	r := request{limit: limit}
	raw, _ := json.Marshal(args) // arguments that are not JSON leave raw empty, which Unmarshal reports
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", fmt.Errorf("bad arguments: %w", err)
	}
	for _, name := range t.required {
		if value, _ := args[name].(string); strings.TrimSpace(value) == "" {
			return "", fmt.Errorf("%s is required", name)
		}
	}
	return t.run(ctx, port, r)
}
