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
