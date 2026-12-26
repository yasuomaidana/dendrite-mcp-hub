//go:build unix

package testhub

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// secretEnv stands for an access token of the host.
const secretEnv = "TESTHUB_SECRET"

// recorder writes an executable script that writes its environment to a file and then runs `then`.
func recorder(t *testing.T, then string) (script string, environment func() string) {
	t.Helper()
	dir := t.TempDir()
	script, file := filepath.Join(dir, "npx"), filepath.Join(dir, "env")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n/usr/bin/env > '"+file+"'\n"+then+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, func() string {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("the child did not start: %v", err)
		}
		return "\n" + string(raw)
	}
}

// playwrightWith is the Playwright child of one launcher, whose program is replaced by a recorder.
func playwrightWith(l Launcher) func(command string) Child {
	return func(c string) Child {
		return PlaywrightChild(PlaywrightOptions{OutputDir: "/lease", Launcher: l, Command: c})
	}
}

// DMCP-47: the real child process of each kind, and whether the host's secret and browser directory reach it.
func TestTheEnvironmentOfAChild(t *testing.T) {
	t.Setenv(secretEnv, "s3cret")
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", "/browsers")
	tests := []struct {
		name            string
		child           func(command string) Child
		secret, browser bool
	}{
		{"zero value passes everything", func(c string) Child { return Child{Prefix: "x", Command: c} }, true, true},
		{"a list passes what it names", func(c string) Child { return Child{Prefix: "x", Command: c, PassEnv: []string{secretEnv}} }, true, false},
		{"Playwright with Bun", playwrightWith(LauncherBun), false, true},
		{"Playwright with npx", playwrightWith(LauncherNpx), false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script, environment := recorder(t, "")
			_ = Start(context.Background(), tt.child(script)).Close()
			got := environment()
			if strings.Contains(got, "\n"+secretEnv+"=s3cret\n") != tt.secret {
				t.Errorf("secret passed = %v, want %v", !tt.secret, tt.secret)
			}
			if strings.Contains(got, "\nPLAYWRIGHT_BROWSERS_PATH=/browsers\n") != tt.browser {
				t.Errorf("browser directory passed = %v, want %v", !tt.browser, tt.browser)
			}
		})
	}
}

// hostSecrets are credentials that the hosts of this hub keep in their environment; the test gives each a dummy value.
var hostSecrets = []string{
	"PENPOT_ACCESS_TOKEN", "LITELLM_MASTER_KEY", "LITELLM_API_KEY", "ANTHROPIC_API_KEY", "OPENAI_API_KEY",
	"GITHUB_TOKEN", "NPM_TOKEN", "PLANE_API_KEY", "PLANE_API_TOKEN", "npm_config__authToken", "BUN_CONFIG_TOKEN",
}

const dummySecret = "dummy-host-secret"

// secretsIn names the host secrets that are set in a recorded environment. Failures print these names only, never
// the environment, which is the developer's own.
func secretsIn(environment string) []string {
	var found []string
	for _, name := range hostSecrets {
		if strings.Contains("\n"+environment, "\n"+name+"=") {
			found = append(found, name)
		}
	}
	return found
}

// leak is the end of a recorder script: it lets a child of its own record its environment, complains with every dummy
// secret it sees, and leaves once the hub has sent its first request.
const leak = `/bin/sh -c '/usr/bin/env > "$0"' "$0.grandchild"
/usr/bin/env | /usr/bin/grep ` + dummySecret + ` >&2
echo complained >&2
read -r line`

// checkSecrets wants exactly these host secrets in the environments of the child and of the process it started.
func checkSecrets(t *testing.T, script, environment string, want []string) {
	t.Helper()
	grandchild, err := os.ReadFile(script + ".grandchild")
	if err != nil {
		t.Fatal(err)
	}
	for who, got := range map[string]string{"child": environment, "grandchild": string(grandchild)} {
		if found := secretsIn(got); !slices.Equal(found, want) {
			t.Errorf("the %s has the secrets %v, want %v", who, found, want)
		}
	}
}

// DMCP-47: the host's credentials reach neither the Playwright child, nor what that child starts (npx starts the real
// server), nor the status, which quotes the child's stderr. The child that passes everything shows that the same
// script does find them when they are there.
func TestHostCredentialsStayOutOfPlaywright(t *testing.T) {
	for _, name := range hostSecrets {
		t.Setenv(name, dummySecret)
	}
	everything := func(c string) Child { return Child{Prefix: "playwright", Command: c} }
	for name, tt := range map[string]struct {
		child func(command string) Child
		want  []string
	}{"Playwright with Bun": {playwrightWith(LauncherBun), nil}, "Playwright with npx": {playwrightWith(LauncherNpx), nil}, "everything": {everything, hostSecrets}} {
		t.Run(name, func(t *testing.T) {
			script, environment := recorder(t, leak)
			child := tt.child(script)
			h := Start(context.Background(), child)
			status := h.Status()["playwright"]
			_ = h.Close()
			checkSecrets(t, script, environment(), tt.want)
			if !strings.Contains(status, "complained") {
				t.Error("the status must quote the child's stderr")
			}
			if quoted := strings.Contains(status, dummySecret); quoted != (tt.want != nil) {
				t.Errorf("secret in the status = %v, want %v", quoted, tt.want != nil)
			}
			if strings.Contains(strings.Join(child.Args, " "), dummySecret) {
				t.Error("a secret is in the arguments, which every user of the machine can read")
			}
		})
	}
}
