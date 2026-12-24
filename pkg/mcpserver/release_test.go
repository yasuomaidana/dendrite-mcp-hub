package mcpserver_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/jetbrains"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpclient"
	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpserver"
)

// versionIn returns what the first group of pattern matches in a file of the repository.
func versionIn(t *testing.T, path, pattern string) string {
	t.Helper()
	text, err := os.ReadFile("../../" + path)
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(pattern).FindSubmatch(text)
	if found == nil {
		t.Fatalf("%s: nothing matches %s", path, pattern)
	}
	return string(found[1])
}

// announced returns the version a client sends to a server when it connects.
func announced(t *testing.T, connect func(mcpclient.Transport) (*mcpclient.Client, error)) string {
	t.Helper()
	var version string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string
			Params struct{ ClientInfo mcpclient.ClientInfo }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.Method == "initialize" {
			version = req.Params.ClientInfo.Version
		}
		w.WriteHeader(http.StatusBadGateway) // the identity has arrived, the rest of the handshake is not needed
	}))
	defer srv.Close()
	c, err := connect(mcpclient.NewHTTPTransport(srv.URL, srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Connect(t.Context()); err == nil {
		t.Error("Connect succeeded on HTTP 502")
	}
	return version
}

// A release changes the version in several places; the newest release in the changelog is the reference.
func TestEveryPlaceNamesTheReleasedVersion(t *testing.T) {
	want := versionIn(t, "CHANGELOG.md", `(?m)^## \[(\d+\.\d+\.\d+)\]`)
	got := map[string]string{
		"mcpserver.DefaultVersion": mcpserver.DefaultVersion,
		"mcpclient identity": announced(t, func(tr mcpclient.Transport) (*mcpclient.Client, error) {
			return mcpclient.NewClient(tr)
		}),
		"jetbrains identity": announced(t, func(tr mcpclient.Transport) (*mcpclient.Client, error) {
			return jetbrains.NewClient(tr)
		}),
		"README.md":            versionIn(t, "README.md", `(?m)^## Status of (\S+)$`),
		"docs/ARCHITECTURE.md": versionIn(t, "docs/ARCHITECTURE.md", "defaulting to `Dendrite MCP Hub` / `([^`]+)`"),
	}
	for place, version := range got {
		if version != want {
			t.Errorf("%s names version %q, the changelog %s", place, version, want)
		}
	}
}
