package penpot_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/penpot"
)

var frameArgs = args{"file_id": "f1", "page_id": "p1", "frame_id": "b1"}

// everyTool names each tool with arguments it accepts and a part of its answer for the fixture design.
var everyTool = []struct {
	name string
	args args
	want string
}{
	{"penpot_components", args{"file_id": "f1"}, `"props":[{"name":"variant","values":["ghost","primary"]}]`},
	{"penpot_export_svg", frameArgs, `<rect width="120" height="40"/>`},
	{"penpot_files", nil, `{"total":2,"items":[{"id":"f1","name":"UI library","project":"Web","team":"Design","revision":7}`},
	{"penpot_frame", frameArgs, `"layout":{"type":"flex","direction":"row","align":"center","column_gap":8,"padding":[8,16,8,16]}`},
	{"penpot_frames", args{"file_id": "f1", "page_id": "p1"}, `"name":"Toolbar"`},
	{"penpot_pages", args{"file_id": "f1"}, `{"id":"p2","name":"Cards & <forms>"}`},
	{"penpot_tokens", args{"file_id": "f1"}, `{"name":"color.base.blue","type":"color","value":"#1d4ed8","set":"global"}`},
	{"penpot_tokens_css", args{"file_id": "f1"}, "  --color-action: var(--color-base-blue);\n"},
}

func TestAClientListsAndCallsEveryTool(t *testing.T) {
	c := connect(t, designServer(t, nil), penpot.Options{})
	listed, err := c.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names, want []string
	for _, tool := range listed {
		names = append(names, tool.Name)
		if tool.Description == "" || tool.InputSchema["type"] != "object" {
			t.Errorf("%s: description %q, schema %v", tool.Name, tool.Description, tool.InputSchema)
		}
	}
	for _, tool := range everyTool {
		want = append(want, tool.name)
		if got := call(t, c, tool.name, tool.args, false); !strings.Contains(got, tool.want) {
			t.Errorf("%s = %s\nwant %s", tool.name, got, tool.want)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, want) {
		t.Errorf("listed %v, want %v", names, want)
	}
}

func TestTokensCSSToolGivesTheGoldenFile(t *testing.T) {
	c := connect(t, designServer(t, nil), penpot.Options{})
	if got := call(t, c, "penpot_tokens_css", args{"file_id": "f1"}, false); got != readFile(t, "testdata/tokens.css") {
		t.Fatalf("css = %s", got)
	}
}

func TestQueryFiltersAList(t *testing.T) {
	c := connect(t, designServer(t, nil), penpot.Options{})
	for query, want := range map[string]string{"FORMS": `"total":1,"items":[{"id":"c1"`, "card": `"total":1,"items":[{"id":"c2"`, "zzz": `{"total":0,"items":[]}`} {
		if got := call(t, c, "penpot_components", args{"file_id": "f1", "query": query}, false); !strings.Contains(got, want) {
			t.Errorf("query %s = %s", query, got)
		}
	}
}

type listPage struct {
	Total      int            `json:"total"`
	NextOffset int            `json:"next_offset"`
	Items      []penpot.Token `json:"items"`
}

func TestAListIsPagedToTheSizeLimit(t *testing.T) {
	const limit = 700
	c := connect(t, designServer(t, nil), penpot.Options{MaxBytes: limit})
	want := fixtureTokens(t)
	var got []penpot.Token
	for offset, calls := 0, 0; calls == 0 || offset > 0; calls++ {
		text := call(t, c, "penpot_tokens", args{"file_id": "f1", "offset": offset}, false)
		var page listPage
		if err := json.Unmarshal([]byte(text), &page); err != nil {
			t.Fatal(err)
		}
		if len(text) > limit || page.Total != len(want) || len(page.Items) == 0 {
			t.Fatalf("offset %d: %d bytes, %+v", offset, len(text), page)
		}
		got, offset = append(got, page.Items...), page.NextOffset
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("the pages hold %d tokens, want %d", len(got), len(want))
	}
	for offset, items := range map[int]int{-3: 5, 9999: 0} {
		var page listPage
		_ = json.Unmarshal([]byte(call(t, c, "penpot_tokens", args{"file_id": "f1", "offset": offset}, false)), &page)
		if (len(page.Items) == 0) != (items == 0) {
			t.Errorf("offset %d gave %d items", offset, len(page.Items))
		}
	}
}

func TestAFrameLosesItsDeepestLayersFirst(t *testing.T) {
	host := designServer(t, nil)
	for name, tc := range map[string]struct {
		opts    penpot.Options
		depth   any
		has     string
		hasNot  string
		omitted string
	}{
		"whole":        {penpot.Options{}, nil, `"text":"Save"`, "omitted_layers", ""},
		"deep enough":  {penpot.Options{}, 9, `"text":"Save"`, "omitted_layers", ""},
		"depth 1":      {penpot.Options{}, 1, `"name":"content"`, `"name":"label"`, `"omitted_layers":2`},
		"depth 0":      {penpot.Options{}, 0, `"name":"Button"`, `"name":"content"`, `"omitted_layers":3`},
		"small limit":  {penpot.Options{MaxBytes: 480}, nil, `"name":"content"`, `"name":"label"`, `"omitted_layers":2`},
		"tight limit":  {penpot.Options{MaxBytes: 330}, nil, `"name":"Button"`, `"name":"content"`, `"omitted_layers":3`},
		"no such size": {penpot.Options{}, -1, `"name":"Button"`, `"name":"content"`, `"omitted_layers":3`},
	} {
		t.Run(name, func(t *testing.T) {
			a := args{"file_id": "f1", "page_id": "p1", "frame_id": "b1"}
			if tc.depth != nil {
				a["depth"] = tc.depth
			}
			got := call(t, connect(t, host, tc.opts), "penpot_frame", a, false)
			if !strings.Contains(got, tc.has) || strings.Contains(got, tc.hasNot) || !strings.Contains(got, tc.omitted) {
				t.Errorf("frame = %s", got)
			}
		})
	}
}

func TestAnAnswerThatCannotFitIsAnError(t *testing.T) {
	c := connect(t, designServer(t, nil), penpot.Options{MaxBytes: 80})
	for _, tool := range everyTool {
		if got := call(t, c, tool.name, tool.args, true); !strings.Contains(got, "limit of 80 bytes") {
			t.Errorf("%s: %s", tool.name, got)
		}
	}
}

func TestBadArgumentsAreNamed(t *testing.T) {
	c := connect(t, designServer(t, nil), penpot.Options{})
	if got := call(t, c, "penpot_tokens", args{"file_id": 5}, true); !strings.Contains(got, "file_id") {
		t.Errorf("wrong type: %s", got)
	}
	if got := call(t, c, "penpot_frame", args{"file_id": "f1", "page_id": ""}, true); !strings.Contains(got, "page_id is required") {
		t.Errorf("missing: %s", got)
	}
}

// checkFailure calls every tool, wants the same clear error from each, and checks that the hub still answers.
func checkFailure(t *testing.T, port penpot.Port, opts penpot.Options, want ...string) {
	t.Helper()
	c := connect(t, port, opts)
	for _, tool := range everyTool {
		got := call(t, c, tool.name, tool.args, true)
		for _, part := range append(want, tool.name) {
			if !strings.Contains(got, part) {
				t.Errorf("%s: %q lacks %q", tool.name, got, part)
			}
		}
		if strings.Contains(got, accessToken) {
			t.Errorf("%s leaks the token: %s", tool.name, got)
		}
	}
	if tools, err := c.ListTools(context.Background()); err != nil || len(tools) != len(everyTool) {
		t.Errorf("the hub stopped answering: %v", err)
	}
}

func TestAnUnconfiguredPenpotIsAToolError(t *testing.T) {
	checkFailure(t, nil, penpot.Options{}, "penpot is not configured", "access token")
}

func TestAnUnreachablePenpotIsAToolError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	host := httpHost{base: srv.URL, client: srv.Client()}
	srv.Close()
	checkFailure(t, host, penpot.Options{Secrets: []string{"", accessToken}}, "penpot is unreachable", "is running")
}

func TestAHostCanReportPenpotAsUnreachable(t *testing.T) {
	host := designServer(t, func(w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(http.StatusBadGateway)
		return true
	})
	checkFailure(t, host, penpot.Options{}, "penpot is unreachable: its proxy answered HTTP 502", "is running")
}

func TestAHostCanSayThatASessionIsNeeded(t *testing.T) {
	host := designServer(t, func(w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(http.StatusForbidden)
		return true
	})
	checkFailure(t, host, penpot.Options{}, "penpot needs a signed-in session for this", "HTTP 403", "Read the frame with penpot_frame")
}

func TestASilentPenpotTimesOut(t *testing.T) {
	host := designServer(t, func(_ http.ResponseWriter, r *http.Request) bool {
		<-r.Context().Done()
		return true
	})
	checkFailure(t, host, penpot.Options{Timeout: 30 * time.Millisecond, Secrets: []string{accessToken}}, "penpot is unreachable")
}

func TestARefusalIsReportedWithoutTheTokenAndCut(t *testing.T) {
	host := designServer(t, func(w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, "bad token %s %s", accessToken, strings.Repeat("é", 5000))
		return true
	})
	checkFailure(t, host, penpot.Options{Secrets: []string{accessToken}}, "HTTP 401: bad token [redacted]", "…")
}

func TestAnUnknownFileSaysWhereToLook(t *testing.T) {
	c := connect(t, designServer(t, nil), penpot.Options{})
	if got := call(t, c, "penpot_pages", args{"file_id": "nope"}, true); !strings.Contains(got, "not found in penpot: file nope") || !strings.Contains(got, "penpot_files") {
		t.Errorf("error = %s", got)
	}
}

// infiniteHost answers with a size that JSON cannot carry.
type infiniteHost struct{ httpHost }

func (infiniteHost) Frame(context.Context, penpot.Link) (penpot.Frame, error) {
	return penpot.Frame{Layer: penpot.Layer{Width: math.Inf(1)}}, nil
}

func (infiniteHost) Frames(context.Context, string, string) ([]penpot.Frame, error) {
	return []penpot.Frame{{Layer: penpot.Layer{Width: math.Inf(1)}}}, nil
}

func TestAnAnswerThatIsNotJSONIsAToolError(t *testing.T) {
	c := connect(t, infiniteHost{}, penpot.Options{})
	for _, tool := range []string{"penpot_frame", "penpot_frames"} {
		if got := call(t, c, tool, frameArgs, true); !strings.Contains(got, "unsupported value") {
			t.Errorf("%s: %s", tool, got)
		}
	}
}
