package penpot_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/penpot"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func fixtureTokens(t *testing.T) []penpot.Token {
	t.Helper()
	var tokens []penpot.Token
	if err := json.Unmarshal([]byte(readFile(t, "testdata/design/tokens.json")), &tokens); err != nil {
		t.Fatal(err)
	}
	return tokens
}

func TestCSSOfTheFixtureFile(t *testing.T) {
	if got, want := penpot.CSS(fixtureTokens(t)), readFile(t, "testdata/tokens.css"); got != want {
		t.Fatalf("CSS differs from testdata/tokens.css:\n%s", got)
	}
}

func TestCSSIsDeterministic(t *testing.T) {
	tokens := fixtureTokens(t)
	want := penpot.CSS(tokens)
	for range 50 {
		if got := penpot.CSS(tokens); got != want {
			t.Fatalf("two runs differ:\n%s\n---\n%s", want, got)
		}
	}
	// Only the order of the sets that share a name matters, not the order in which a set lists its tokens.
	var backwards []penpot.Token
	for _, set := range []string{"light", "dark", "global"} {
		for i := len(tokens) - 1; i >= 0; i-- {
			if tokens[i].Set == set {
				backwards = append(backwards, tokens[i])
			}
		}
	}
	if got := penpot.CSS(backwards); got != want {
		t.Fatalf("the order inside a set changed the output:\n%s", got)
	}
}

func TestCSSCannotBeBrokenOutOf(t *testing.T) {
	for _, hostile := range []string{"red;}", "</style>", "a\nb", `a\`, "/*", "*/"} {
		css := penpot.CSS([]penpot.Token{{Name: hostile + "x", Type: "color", Value: hostile}})
		if !strings.HasPrefix(css, ":root {\n}\n/* skipped: ") || strings.Count(css, "*/") != 1 || strings.Contains(css, "</") {
			t.Errorf("%q gave:\n%s", hostile, css)
		}
	}
}

// A reference adds the token it names first, which may take the very property that the referring token wants.
func TestAPropertyIsNeverDeclaredTwice(t *testing.T) {
	for _, name := range []string{"a$b", "a.b"} { // sorted before and after "a-b"
		css := penpot.CSS([]penpot.Token{
			{Name: name, Type: "dimension", Value: "{a-b}"},
			{Name: "a-b", Type: "dimension", Value: "4px"},
		})
		want := ":root {\n  --a-b: 4px;\n}\n/* skipped: \"" + name + "\": --a-b is already taken by \"a-b\" */\n"
		if css != want {
			t.Errorf("%s gave:\n%s\nwant:\n%s", name, css, want)
		}
	}
	css := penpot.CSS([]penpot.Token{
		{Name: "card", Type: "typography", Fields: map[string]string{"fontSize": "{card-font-size}"}},
		{Name: "card-font-size", Type: "fontSizes", Value: "12"},
	})
	if strings.Count(css, "--card-font-size: ") != 1 || !strings.Contains(css, `skipped: "card": --card-font-size is already taken`) {
		t.Errorf("a field took a property twice:\n%s", css)
	}
}

// The type and field names are the ones a running Penpot exports, not the ones its documentation uses.
func TestPenpotsOwnTypeNamesGetTheirUnits(t *testing.T) {
	css := penpot.CSS([]penpot.Token{
		{Name: "border", Type: "borderWidth", Value: "2"},
		{Name: "title", Type: "typography", Fields: map[string]string{
			"fontFamilies": "Inter, Arial", "fontSizes": "24", "fontWeights": "600", "lineHeights": "{ratio} * 2"}},
		{Name: "card", Type: "shadow", Fields: map[string]string{
			"offsetX": "0", "offsetY": "1", "blur": "2", "spread": "-1", "color": "#00000033", "inset": "false"}},
		{Name: "ratio", Type: "number", Value: "1.2"},
	})
	for _, line := range []string{
		"--border: 2px;", "--title-font-families: Inter, Arial;", "--title-font-sizes: 24px;", "--title-font-weights: 600;",
		"--title-line-heights: calc(var(--ratio) * 2);", "--card-offset-x: 0px;", "--card-offset-y: 1px;", "--card-blur: 2px;",
		"--card-spread: -1px;", "--card-color: #00000033;", "--card-inset: false;",
	} {
		if !strings.Contains(css, "  "+line+"\n") {
			t.Errorf("no %q in:\n%s", line, css)
		}
	}
}
