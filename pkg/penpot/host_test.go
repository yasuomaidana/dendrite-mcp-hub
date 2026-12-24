package penpot_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpclient"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcphttp"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpserver"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/penpot"
)

const accessToken = "secret-access-token"

// httpHost implements the port the way a host does: every read is an authenticated HTTP request.
type httpHost struct {
	base   string
	client *http.Client
}

func (h httpHost) read(ctx context.Context, name string, at penpot.Link) ([]byte, error) {
	query := url.Values{"file_id": {at.FileID}, "page_id": {at.PageID}, "frame_id": {at.FrameID}, "token": {accessToken}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.base+"/"+name+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	switch {
	case err != nil:
		return nil, err
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("%w: file %s", penpot.ErrNotFound, at.FileID)
	case resp.StatusCode == http.StatusBadGateway:
		return nil, fmt.Errorf("%w: its proxy answered HTTP 502", penpot.ErrUnreachable)
	case resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("%w: HTTP 403", penpot.ErrNeedsSession)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, raw)
	}
	return raw, nil
}

func decode[T any](raw []byte, err error) (T, error) {
	var out T
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

func (h httpHost) Files(ctx context.Context) ([]penpot.File, error) {
	return decode[[]penpot.File](h.read(ctx, "files.json", penpot.Link{FileID: "f1"}))
}

func (h httpHost) Pages(ctx context.Context, fileID string) ([]penpot.Page, error) {
	return decode[[]penpot.Page](h.read(ctx, "pages.json", penpot.Link{FileID: fileID}))
}

func (h httpHost) Tokens(ctx context.Context, fileID string) ([]penpot.Token, error) {
	return decode[[]penpot.Token](h.read(ctx, "tokens.json", penpot.Link{FileID: fileID}))
}

func (h httpHost) Components(ctx context.Context, fileID string) ([]penpot.Component, error) {
	return decode[[]penpot.Component](h.read(ctx, "components.json", penpot.Link{FileID: fileID}))
}

func (h httpHost) Frames(ctx context.Context, fileID, pageID string) ([]penpot.Frame, error) {
	return decode[[]penpot.Frame](h.read(ctx, "frames.json", penpot.Link{FileID: fileID, PageID: pageID}))
}

func (h httpHost) Frame(ctx context.Context, link penpot.Link) (penpot.Frame, error) {
	return decode[penpot.Frame](h.read(ctx, "frame.json", link))
}

func (h httpHost) ExportSVG(ctx context.Context, link penpot.Link) (string, error) {
	raw, err := h.read(ctx, "export.svg", link)
	return string(raw), err
}

// designServer serves testdata/design for the file "f1"; answer may take a request over.
func designServer(t *testing.T, answer func(w http.ResponseWriter, r *http.Request) bool) httpHost {
	t.Helper()
	files := http.FileServer(http.Dir("testdata/design"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answer != nil && answer(w, r) {
			return
		}
		if r.URL.Query().Get("file_id") != "f1" {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return httpHost{base: srv.URL, client: srv.Client()}
}

// connect serves a hub with the penpot tools over HTTP and returns a connected MCP client.
func connect(t *testing.T, port penpot.Port, opts penpot.Options) *mcpclient.Client {
	t.Helper()
	hub := mcpserver.NewServer(mcpserver.ServerConfig{})
	penpot.Register(hub, port, opts)
	srv := httptest.NewServer(mcphttp.Handler(hub, mcphttp.Options{}))
	t.Cleanup(srv.Close)
	c, err := mcpclient.NewClient(mcpclient.NewStreamableHTTPTransport(srv.URL, srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Disconnect() })
	return c
}

type args = map[string]any

// call calls a tool and returns its text; the call must end as a success or a tool error as wanted.
func call(t *testing.T, c *mcpclient.Client, tool string, a args, wantError bool) string {
	t.Helper()
	return callUntil(t, context.Background(), c, tool, a, wantError)
}

// callUntil is call for a tool that may take longer than the client's default limit.
func callUntil(t *testing.T, ctx context.Context, c *mcpclient.Client, tool string, a args, wantError bool) string {
	t.Helper()
	res, err := c.CallTool(ctx, tool, a)
	if wantError && errors.Is(err, mcpclient.ErrExecutionFailed) {
		err = nil // the client reports a tool error both ways
	}
	if err != nil || len(res.Content) != 1 {
		t.Fatalf("%s: %+v, %v", tool, res, err)
	}
	if res.IsError != wantError {
		t.Fatalf("%s: isError = %v: %s", tool, res.IsError, res.Content[0].Text)
	}
	return res.Content[0].Text
}
