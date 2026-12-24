//go:build penpotlive

package penpot_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/penpot"
)

// liveHost is the Penpot named by the environment. The tag asks for a live run, so a missing value is a failure.
func liveHost(t *testing.T) rpcHost {
	t.Helper()
	env := map[string]string{}
	for _, name := range []string{"PENPOT_BACKEND_URL", "PENPOT_EXPORTER_URL", "PENPOT_ACCESS_TOKEN"} {
		env[name] = strings.TrimRight(strings.TrimSpace(os.Getenv(name)), "/")
		if env[name] == "" {
			t.Fatalf("%s is not set: the live test needs a running Penpot and an access token, see the README", name)
		}
	}
	return rpcHost{backend: env["PENPOT_BACKEND_URL"], exporter: env["PENPOT_EXPORTER_URL"], token: env["PENPOT_ACCESS_TOKEN"],
		client: &http.Client{Timeout: time.Minute}}
}

func (h rpcHost) secrets() []string { return []string{h.token} }

func TestLiveScratchDesigns(t *testing.T) {
	host := liveHost(t)
	makeHubFile(t, host)
	for _, limit := range limits {
		c := connect(t, host, penpot.Options{MaxBytes: limit, Secrets: host.secrets()})
		checkScratch(t, c, limit)
		checkHubFile(t, c, limit)
	}
	checkRefusals(t, host, host.token)
}

func TestLiveWrongTokenIsAClearError(t *testing.T) {
	host := liveHost(t)
	file := scratchFile(t, connect(t, host, penpot.Options{Secrets: host.secrets()}), penpot.DefaultMaxBytes, scratchName).ID
	host.token = "wrong-" + rand.Text()
	for name, opts := range map[string]penpot.Options{"as given": {}, "with secrets": {Secrets: host.secrets()}} {
		c := connect(t, host, opts)
		for _, tool := range everyTool {
			if tool.name == "penpot_export_svg" { // TestLiveExportNeedsASession
				continue
			}
			got := call(t, c, tool.name, args{"file_id": file, "page_id": unknownFile, "frame_id": unknownFile}, true)
			if !strings.Contains(got, "penpot refused the access token (HTTP 401 authentication-required)") || strings.Contains(got, host.token) {
				t.Errorf("%s, %s: %s", name, tool.name, got)
			}
		}
	}
}

func TestLiveUnreachablePenpot(t *testing.T) {
	host := liveHost(t)
	host.backend = "http://127.0.0.1:1"
	got := call(t, connect(t, host, penpot.Options{Secrets: host.secrets()}), "penpot_files", nil, true)
	if !strings.Contains(got, "penpot is unreachable") || !strings.Contains(got, "connection refused") || strings.Contains(got, host.token) {
		t.Errorf("error = %s", got)
	}
}

// Penpot's exporter cannot work with an access token: its renderers read the design as the caller, one with the
// token as a session cookie and one with it as a bearer token, and the backend knows neither. This test proves
// both halves, and fails when a newer Penpot changes that.
func TestLiveExportNeedsASession(t *testing.T) {
	host := liveHost(t)
	ctx := context.Background()
	for _, as := range []struct {
		header, value string
		anonymous     bool
	}{
		{"Authorization", "Token " + host.token, false},
		{"Authorization", "Bearer " + host.token, true},
		{"Cookie", "auth-token=" + host.token, true},
	} {
		scheme := as.header + " " + strings.TrimSuffix(as.value, host.token)
		if got, err := host.anonymous(ctx, as.header, as.value); err != nil || got != as.anonymous {
			t.Errorf("%s…: anonymous = %v, %v; want %v", scheme, got, err, as.anonymous)
		}
	}
	c := connect(t, host, penpot.Options{Secrets: host.secrets()})
	file := scratchFile(t, c, penpot.DefaultMaxBytes, scratchName).ID
	link := board(t, items[penpot.Frame](t, c, penpot.DefaultMaxBytes, "penpot_frames", args{"file_id": file}), "Checkout", 400).Link
	for renderer, wasm := range map[string]bool{"browser": false, "wasm": true} {
		t.Run(renderer, func(t *testing.T) {
			host.wasm = wasm
			c := connect(t, host, penpot.Options{Secrets: host.secrets(), Timeout: time.Minute})
			ctx, cancel := context.WithTimeout(ctx, 2*time.Minute) // the browser waits 10 s for a page it may not read
			defer cancel()
			got := callUntil(t, ctx, c, "penpot_export_svg", args{"file_id": link.FileID, "page_id": link.PageID, "frame_id": link.FrameID}, true)
			t.Log(got)
			if !strings.Contains(got, penpot.ErrNeedsSession.Error()) || strings.Contains(got, host.token) {
				t.Errorf("export = %s", got)
			}
		})
	}
}

// uuid is a random id in the form Penpot takes.
func uuid() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // it never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type object = map[string]any

// shapeAt is a Penpot shape with its geometry.
func shapeAt(id, name, kind, parent string, x, y, w, h float64, more object) object {
	corner := func(x, y float64) object { return object{"x": x, "y": y} }
	unit := object{"a": 1, "b": 0, "c": 0, "d": 1, "e": 0, "f": 0}
	s := object{"id": id, "name": name, "type": kind, "x": x, "y": y, "width": w, "height": h, "rotation": 0,
		"selrect": object{"x": x, "y": y, "width": w, "height": h, "x1": x, "y1": y, "x2": x + w, "y2": y + h},
		"points":  []object{corner(x, y), corner(x+w, y), corner(x+w, y+h), corner(x, y+h)}, "transform": unit, "transformInverse": unit,
		"parentId": parent, "frameId": parent, "fills": []object{{"fillColor": "#3366FF", "fillOpacity": 1}}, "strokes": []object{}}
	for key, value := range more {
		s[key] = value
	}
	return s
}

// hubDesign is the change set that draws the design checkHubFile expects.
func hubDesign(page string) []object {
	add := func(s object) object {
		return object{"type": "add-obj", "id": s["id"], "pageId": page, "parentId": s["parentId"], "frameId": s["frameId"], "obj": s}
	}
	row, light, dark := uuid(), uuid(), uuid()
	set := func(id, name string) object {
		return object{"type": "set-token-set", "id": id, "attrs": object{"id": id, "name": name}}
	}
	token := func(set, name, kind string, value any) object {
		id := uuid()
		return object{"type": "set-token", "setId": set, "tokenId": id,
			"attrs": object{"id": id, "name": name, "type": kind, "value": value, "description": ""}}
	}
	return []object{
		add(shapeAt(row, "Row", "frame", anonymousID, 100.5, -40, 320, 64, object{"shapes": []string{}, "layout": "flex",
			"layoutFlexDir": "row", "layoutWrapType": "nowrap", "layoutAlignItems": "center", "layoutJustifyContent": "space-between",
			"layoutGap": object{"rowGap": 4, "columnGap": 12}, "layoutGapType": "multiple",
			"layoutPadding": object{"p1": 8, "p2": 16, "p3": 8, "p4": 16}, "layoutPaddingType": "multiple"})),
		add(shapeAt(uuid(), "dot", "rect", row, 116.5, -24, 32, 32, nil)),
		set(light, "light"), set(dark, "dark"),
		token(light, "color.bg", "color", "#FFFFFF"), token(dark, "color.bg", "color", "#000000"),
		token(light, "a$b", "dimension", "{a-b}"), token(light, "a-b", "dimension", "4px"),
		token(light, "border.thin", "borderWidth", "2"),
		token(light, "text.title", "typography",
			object{"fontFamily": []string{"Inter", "Arial"}, "fontSize": "24", "fontWeight": "600", "lineHeight": "1.2"}),
		token(light, "shadow.card", "shadow",
			[]object{{"offsetX": "0", "offsetY": "1", "blur": "2", "spread": "0", "color": "#00000033", "inset": false}}),
	}
}

// makeHubFile makes the design next to the shared scratch file when it is not there yet. It writes nothing else.
func makeHubFile(t *testing.T, h rpcHost) {
	t.Helper()
	ctx, project, found := context.Background(), "", false
	err := h.projects(ctx, func(_, p named) error {
		if p.Name != scratchName {
			return nil
		}
		project = p.ID
		var files []named
		err := h.command(ctx, "get-project-files", map[string]string{"projectId": p.ID}, &files)
		found = slices.ContainsFunc(files, func(f named) bool { return f.Name == hubName })
		return err
	})
	if err != nil || project == "" {
		t.Fatalf("the project %q with the file %q must exist: %v", scratchName, scratchName, err)
	}
	if found {
		return
	}
	if err := h.drawHubFile(ctx, project); err != nil {
		t.Fatalf("making %s failed, delete it in Penpot before the next run: %v", hubName, err)
	}
}

func (h rpcHost) drawHubFile(ctx context.Context, project string) error {
	var file struct {
		ID         string
		Revn, Vern int
		Features   []string
		Data       struct{ Pages []string }
	}
	if err := h.command(ctx, "create-file", map[string]string{"projectId": project, "name": hubName}, &file); err != nil {
		return err
	}
	if err := h.command(ctx, "get-file", map[string]string{"id": file.ID}, &file); err != nil {
		return err
	}
	if len(file.Data.Pages) != 1 {
		return fmt.Errorf("a new file has the pages %v, want one", file.Data.Pages)
	}
	return h.command(ctx, "update-file", object{"id": file.ID, "sessionId": uuid(), "revn": file.Revn, "vern": file.Vern,
		"features": file.Features, "changes": hubDesign(file.Data.Pages[0])}, new(json.RawMessage))
}
