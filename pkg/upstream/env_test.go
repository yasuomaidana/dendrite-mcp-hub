//go:build unix

package upstream_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/upstream"
)

// secretEnv stands for an access token of the host.
const secretEnv = "UPSTREAM_TEST_SECRET"

// environmentWith starts a real stdio server through the hub with the given PassEnv and returns the environment
// that its process received.
func environmentWith(t *testing.T, passEnv []string) map[string]string {
	t.Helper()
	t.Setenv(secretEnv, "s3cret")
	t.Setenv("npm_config_registry", "http://127.0.0.1:1/")
	file := filepath.Join(t.TempDir(), "env")
	// The shell writes down what it was given and becomes the server; the mode is an assignment of its own, so that
	// the server also starts when nothing is passed.
	entry := stdioEntry(t, "local")
	entry.Args = []string{"-c", `/usr/bin/env > "$0"; ` + serveEnv + `=1 exec "$1"`, file, entry.Command}
	entry.Command, entry.PassEnv = "/bin/sh", passEnv
	srv, _ := hub(t, entry)
	if res := run(t, srv, "local_where"); res.IsError || res.Content[0].Text != "stdio answers agent" {
		t.Fatalf("the server must work with this environment: %+v", res)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		name, value, _ := strings.Cut(line, "=")
		got[name] = value
	}
	return got
}

// DMCP-47 AC-1: an entry that does not choose keeps getting the whole environment.
func TestAnEntryWithoutPassEnvInheritsEverything(t *testing.T) {
	got := environmentWith(t, nil)
	if got[secretEnv] != "s3cret" || got["HOME"] != os.Getenv("HOME") {
		t.Errorf("secret = %q, HOME = %q, want the host's values", got[secretEnv], got["HOME"])
	}
}

// DMCP-47 AC-2: a variable that is not on the list is not in the environment of the real child.
func TestAChildOnlyGetsTheVariablesOnItsList(t *testing.T) {
	got := environmentWith(t, []string{"home", "UPSTREAM_TEST_NOT_SET"})
	if got["HOME"] != os.Getenv("HOME") {
		t.Errorf("HOME = %q, want it passed whatever the case of the listed name", got["HOME"])
	}
	for _, name := range []string{secretEnv, serveEnv, "npm_config_registry", "UPSTREAM_TEST_NOT_SET"} {
		if value, there := got[name]; there {
			t.Errorf("%s=%q reached the child", name, value)
		}
	}
}

func TestAnEmptyListPassesNothing(t *testing.T) {
	got := environmentWith(t, []string{})
	for _, name := range []string{secretEnv, "HOME"} {
		if value, there := got[name]; there {
			t.Errorf("%s=%q reached the child", name, value)
		}
	}
}

func TestNodeEnvPassesWhatNpxNeedsAndNoSecret(t *testing.T) {
	got := environmentWith(t, upstream.NodeEnv())
	if got["PATH"] != os.Getenv("PATH") || got["HOME"] != os.Getenv("HOME") || got["npm_config_registry"] == "" {
		t.Error("PATH, HOME and the npm registry must reach the child")
	}
	if value, there := got[secretEnv]; there {
		t.Errorf("%s=%q reached the child", secretEnv, value)
	}
}

// DMCP-50 AC-3: Bun gets what npx gets and the two variables that say where Bun keeps its files, but not its token.
func TestBunEnvPassesWhatBunNeedsAndNoToken(t *testing.T) {
	passed := []string{"BUN_INSTALL", "BUN_INSTALL_CACHE_DIR"}
	kept := []string{"BUN_CONFIG_TOKEN", "BUN_CONFIG_REGISTRY", "BUN_OPTIONS", secretEnv}
	for _, name := range append(slices.Clone(passed), kept...) {
		t.Setenv(name, "set")
	}
	got := environmentWith(t, upstream.BunEnv())
	for _, name := range append(passed, "PATH", "HOME", "npm_config_registry") {
		if got[name] == "" {
			t.Errorf("%s must reach the child", name)
		}
	}
	for _, name := range kept {
		if _, there := got[name]; there {
			t.Errorf("%s reached the child", name)
		}
	}
	if want := append(upstream.NodeEnv(), passed...); !slices.Equal(upstream.BunEnv(), want) {
		t.Errorf("BunEnv = %v, want NodeEnv and %v", upstream.BunEnv(), passed)
	}
}

// A caller that extends or changes a list must not change it for the next one.
func TestTheListsAreCopies(t *testing.T) {
	for name, list := range map[string]func() []string{"NodeEnv": upstream.NodeEnv, "BunEnv": upstream.BunEnv} {
		list()[0] = "CHANGED"
		if slices.Contains(list(), "CHANGED") {
			t.Errorf("%s returns shared memory", name)
		}
	}
}

// "nothing" must not turn into "everything" when a host stores its entries as JSON.
func TestPassEnvSurvivesJSON(t *testing.T) {
	for want, list := range map[string][]string{`{"name":"x"}`: nil, `{"name":"x","pass_env":[]}`: {}, `{"name":"x","pass_env":["HOME"]}`: {"HOME"}} {
		raw, err := json.Marshal(upstream.Entry{Name: "x", PassEnv: list})
		if err != nil || string(raw) != want {
			t.Errorf("json = %s, %v, want %s", raw, err, want)
		}
		var back upstream.Entry
		if err := json.Unmarshal(raw, &back); err != nil || (back.PassEnv == nil) != (list == nil) || !slices.Equal(back.PassEnv, list) {
			t.Errorf("%s came back as %#v, %v", raw, back.PassEnv, err)
		}
	}
}

// A host that starts the official server itself, by command, does not hand it its secrets.
func TestTheOfficialPenpotServerGetsTheReducedEnvironment(t *testing.T) {
	if got := upstream.OfficialPenpot().PassEnv; !slices.Equal(got, upstream.NodeEnv()) {
		t.Errorf("PassEnv = %v, want NodeEnv", got)
	}
}

// DMCP-50: a host that knows why an entry cannot work says so, and the program is not started.
func TestAnEntryWithAProblemIsReportedAndNotStarted(t *testing.T) {
	file := filepath.Join(t.TempDir(), "started")
	_, p := hub(t,
		upstream.Entry{Name: "on", Command: "/usr/bin/touch", Args: []string{file}, Problem: "install Bun"},
		upstream.Entry{Name: "off", Problem: "install Bun", Disabled: true},
	)
	if got := p.Status(t.Context()); got["on"] != "unavailable: install Bun" || got["off"] != "disabled" {
		t.Errorf("status = %v", got)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("the program was started")
	}
}
