package penpot_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpclient"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/penpot"
)

// Two designs in a real Penpot, and what the tools must say about them. The offline test below replays what
// Penpot answered for them (testdata/rpc); live_test.go (tag penpotlive) asks the running Penpot.
const (
	scratchName = "dendrite-scratch"     // shared with other tickets: only read
	hubName     = "dendrite-scratch-hub" // made by live_test.go
	unknownFile = "00000000-0000-4000-8000-000000000001"
)

// items reads a whole list, part after part, and checks the size of each part.
func items[T any](t *testing.T, c *mcpclient.Client, limit int, tool string, a args) []T {
	t.Helper()
	var out []T
	for offset, more := 0, true; more; {
		a["offset"] = offset
		raw := call(t, c, tool, a, false)
		var page struct {
			Total      int `json:"total"`
			NextOffset int `json:"next_offset"`
			Items      []T `json:"items"`
		}
		if err := json.Unmarshal([]byte(raw), &page); err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		out = append(out, page.Items...)
		offset, more = page.NextOffset, page.NextOffset > offset
		if len(raw) > limit || !more && len(out) != page.Total {
			t.Fatalf("%s: a part of %d bytes (limit %d), %d of %d items", tool, len(raw), limit, len(out), page.Total)
		}
	}
	return out
}

// find returns the only item that matches.
func find[T any](t *testing.T, what string, list []T, match func(T) bool) T {
	t.Helper()
	i := slices.IndexFunc(list, match)
	if i < 0 || slices.IndexFunc(list[i+1:], match) >= 0 {
		t.Fatalf("%s: want exactly one in %+v", what, list)
	}
	return list[i]
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %+v\nwant %+v", what, got, want)
	}
}

// scratchFile finds a scratch design by its name. The query keeps every other design out of the answer.
func scratchFile(t *testing.T, c *mcpclient.Client, limit int, name string) penpot.File {
	t.Helper()
	files := items[penpot.File](t, c, limit, "penpot_files", args{"query": name})
	f := find(t, name, files, func(f penpot.File) bool { return f.Name == name })
	if f.ID == "" || f.Project != scratchName || f.Team == "" || f.Revision == 0 {
		t.Errorf("%s = %+v", name, f)
	}
	return f
}

func board(t *testing.T, frames []penpot.Frame, name string, width float64) penpot.Frame {
	t.Helper()
	return find(t, name, frames, func(f penpot.Frame) bool { return f.Name == name && f.Width == width })
}

// readFrame reads one frame through penpot_frame.
func readFrame(t *testing.T, c *mcpclient.Client, link penpot.Link) penpot.Frame {
	t.Helper()
	var f penpot.Frame
	raw := call(t, c, "penpot_frame", args{"file_id": link.FileID, "page_id": link.PageID, "frame_id": link.FrameID}, false)
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		t.Fatal(err)
	}
	same(t, "link of "+f.Name, f.Link, link)
	return f
}

// checkScratch checks the shared design: tokens with an override and aliases, variants, and a nested board.
func checkScratch(t *testing.T, c *mcpclient.Client, limit int) {
	file := scratchFile(t, c, limit, scratchName).ID
	pages := items[penpot.Page](t, c, limit, "penpot_pages", args{"file_id": file})
	if len(pages) != 1 || pages[0].Name != "Page 1" {
		t.Fatalf("pages = %+v", pages)
	}
	same(t, "tokens", items[penpot.Token](t, c, limit, "penpot_tokens", args{"file_id": file}), []penpot.Token{
		{Name: "color.on-primary", Type: "color", Value: "{color.white}", Resolved: "#FFFFFF", Set: "brand"},
		{Name: "color.primary", Type: "color", Value: "#3366FF", Set: "brand", Description: "Main action"}, // theme/dark is off
		{Name: "color.white", Type: "color", Value: "#FFFFFF", Set: "brand"},
		{Name: "font.body", Type: "fontFamilies", Value: "Inter, Arial", Set: "brand"},
		{Name: "font.body2", Type: "fontFamilies", Value: "Inter, Arial", Set: "brand"},
		{Name: "radius.md", Type: "borderRadius", Value: "8", Set: "brand"},
		{Name: "space.sm", Type: "spacing", Value: "{radius.md} * 2", Resolved: "8 * 2", Set: "brand"},
	})
	same(t, "css", call(t, c, "penpot_tokens_css", args{"file_id": file}, false), `:root {
  --color-on-primary: var(--color-white);
  --color-primary: #3366FF;
  --color-white: #FFFFFF;
  --font-body2: Inter, Arial;
  --font-body: Inter, Arial;
  --radius-md: 8px;
  --space-sm: calc(var(--radius-md) * 2);
}
`)

	checkBoards(t, c, limit, file, pages[0].ID)
}

// checkBoards checks the boards of the shared design, its component with two variants, and an instance of it.
func checkBoards(t *testing.T, c *mcpclient.Client, limit int, file, page string) {
	t.Helper()
	frames := items[penpot.Frame](t, c, limit, "penpot_frames", args{"file_id": file, "page_id": page})
	var sizes []string
	for _, f := range frames {
		sizes = append(sizes, fmt.Sprintf("%s %gx%g", f.Name, f.Width, f.Height))
	}
	same(t, "boards", sizes, []string{"Button 300x200", "Button 120x40", "Button 120x40", "Checkout 400x300", "Button 120x40"})

	components := items[penpot.Component](t, c, limit, "penpot_components", args{"file_id": file})
	if len(components) != 1 || components[0].Name != "Button" || components[0].Link == nil || len(components[0].Variants) != 2 {
		t.Fatalf("components = %+v", components)
	}
	button := components[0]
	same(t, "link of the variant container", *button.Link, board(t, frames, "Button", 300).Link)
	same(t, "props", button.Props, []penpot.Prop{{Name: "variant", Values: []string{"ghost", "primary"}}})
	primary := find(t, "primary", button.Variants, func(v penpot.Variant) bool { return v.Values["variant"] == "primary" })

	main := readFrame(t, c, penpot.Link{FileID: file, PageID: page, FrameID: primary.FrameID})
	same(t, "tokens of the primary button", main.Tokens,
		map[string]string{"fill": "color.primary", "r1": "radius.md", "r2": "radius.md", "r3": "radius.md", "r4": "radius.md"})
	for i := range main.Layers {
		main.Layers[i].ID = ""
	}
	same(t, "layers of the primary button", main.Layers, []penpot.Layer{
		{Name: "icon", Type: "rect", X: 10, Y: 10, Width: 16, Height: 16, Tokens: map[string]string{"fill": "color.on-primary"}},
		{Name: "label", Type: "text", X: 30, Y: 10, Width: 60, Height: 16, Text: "Save"},
	})

	checkout := readFrame(t, c, board(t, frames, "Checkout", 400).Link)
	if len(checkout.Layers) != 1 {
		t.Fatalf("checkout = %+v", checkout)
	}
	nested := checkout.Layers[0]
	nested.ID = ""
	same(t, "nested board", nested, penpot.Layer{Name: "Button", Type: "frame", X: 20, Y: 20, Width: 120, Height: 40,
		ComponentID: primary.ID, Tokens: map[string]string{"fill": "color.primary", "p1": "space.sm"}})
}

// checkHubFile checks the design with what the shared one lacks: composite tokens, token names that share a CSS
// property, sets that are all inactive, a flex layout and a position with a fraction.
func checkHubFile(t *testing.T, c *mcpclient.Client, limit int) {
	file := scratchFile(t, c, limit, hubName).ID
	tokens := items[penpot.Token](t, c, limit, "penpot_tokens", args{"file_id": file, "query": "color.bg"})
	same(t, "color.bg in two inactive sets", tokens, []penpot.Token{
		{Name: "color.bg", Type: "color", Value: "#FFFFFF", Set: "light"}, {Name: "color.bg", Type: "color", Value: "#000000", Set: "dark"}})
	same(t, "css", call(t, c, "penpot_tokens_css", args{"file_id": file}, false), `:root {
  --a-b: 4px;
  --border-thin: 2px;
  --color-bg: #FFFFFF;
  --shadow-card-blur: 2px;
  --shadow-card-color: #00000033;
  --shadow-card-inset: false;
  --shadow-card-offset-x: 0px;
  --shadow-card-offset-y: 1px;
  --shadow-card-spread: 0px;
  --text-title-font-families: Inter, Arial;
  --text-title-font-sizes: 24px;
  --text-title-font-weights: 600;
  --text-title-line-heights: 1.2;
}
/* several definitions: "color.bg" is in the sets "light", "dark"; the first one is used */
/* skipped: "a$b": --a-b is already taken by "a-b" */
`)
	row := readFrame(t, c, board(t, items[penpot.Frame](t, c, limit, "penpot_frames", args{"file_id": file}), "Row", 320).Link)
	same(t, "layout", row.Layout, &penpot.Layout{Type: "flex", Direction: "row", Align: "center", Justify: "space-between",
		RowGap: 4, ColumnGap: 12, Padding: []float64{8, 16, 8, 16}})
	if len(row.Layers) != 1 || row.X != 100.5 || row.Y != -40 || row.Height != 64 || row.Layers[0].X != 16 || row.Layers[0].Y != 16 {
		t.Errorf("row = %+v", row)
	}
	if got := items[penpot.Component](t, c, limit, "penpot_components", args{"file_id": file}); len(got) != 0 {
		t.Errorf("components = %+v, want none", got)
	}
}

// checkRefusals checks ids that Penpot does not know, and answers that are too large.
func checkRefusals(t *testing.T, port penpot.Port, secret string) {
	c := connect(t, port, penpot.Options{Secrets: []string{secret}})
	file := scratchFile(t, c, penpot.DefaultMaxBytes, scratchName).ID
	nowhere := args{"file_id": file, "page_id": unknownFile, "frame_id": unknownFile}
	if got := call(t, c, "penpot_frame", nowhere, true); !strings.Contains(got, "not found in penpot: frame "+unknownFile) {
		t.Errorf("unknown frame: %s", got)
	}
	for _, tool := range []string{"penpot_pages", "penpot_tokens", "penpot_tokens_css", "penpot_components", "penpot_frames", "penpot_frame"} {
		got := call(t, c, tool, args{"file_id": unknownFile, "page_id": unknownFile, "frame_id": unknownFile}, true)
		if !strings.Contains(got, "not found in penpot") || !strings.Contains(got, unknownFile) || strings.Contains(got, secret) {
			t.Errorf("%s for an unknown file: %s", tool, got)
		}
	}
	small := connect(t, port, penpot.Options{MaxBytes: 150, Secrets: []string{secret}})
	if got := call(t, small, "penpot_tokens_css", args{"file_id": file}, true); !strings.Contains(got, "over the limit of 150 bytes") {
		t.Errorf("css over the limit: %s", got)
	}
}

// limits are the sizes the designs are read with: the default, and one that splits every list and cuts frames.
var limits = []int{penpot.DefaultMaxBytes, 700}

const replayToken = "replayed-access-token"

// replay is a server that gives the answers a real Penpot 2.18.3 gave (testdata/rpc).
func replay(t *testing.T) rpcHost {
	t.Helper()
	answers := http.FileServer(http.Dir("testdata/rpc"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Token "+replayToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"type":"authentication","code":"authentication-required"}`)
			return
		}
		name := path.Base(r.URL.Path)
		if name == "get-file" {
			var params struct{ ID string }
			_ = json.NewDecoder(r.Body).Decode(&params)
			name += "-" + params.ID
		}
		answers.ServeHTTP(w, &http.Request{Method: http.MethodGet, Header: http.Header{}, URL: r.URL.JoinPath("/../../../../" + name + ".json")})
	}))
	t.Cleanup(srv.Close)
	return rpcHost{backend: srv.URL, token: replayToken, client: srv.Client()}
}

func TestTheToolsReadRecordedPenpotDesigns(t *testing.T) {
	host := replay(t)
	for _, limit := range limits {
		c := connect(t, host, penpot.Options{MaxBytes: limit})
		checkScratch(t, c, limit)
		checkHubFile(t, c, limit)
	}
	checkRefusals(t, host, host.token)
	host.token = "refused-access-token"
	c := connect(t, host, penpot.Options{})
	if got := call(t, c, "penpot_files", nil, true); !strings.Contains(got, "refused the access token") || strings.Contains(got, host.token) {
		t.Errorf("wrong token: %s", got)
	}
}
