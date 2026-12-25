//go:build unix

package testhub

import (
	"context"
	"os"
	"path/filepath"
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
		{"Playwright", func(c string) Child { return PlaywrightChild(PlaywrightOptions{OutputDir: "/lease", Command: c}) }, false, true},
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
