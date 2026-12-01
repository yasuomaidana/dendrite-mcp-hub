package testhub

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPlaywrightChild(t *testing.T) {
	base := []string{"-y", "@playwright/mcp@" + PlaywrightMCP.Version, "--headless", "--output-dir", "/lease"}
	tests := []struct {
		name string
		opts PlaywrightOptions
		cmd  string
		args []string
	}{
		{"snapshots off by default", PlaywrightOptions{OutputDir: "/lease"}, "npx", append(append([]string{}, base...), "--snapshot-mode", "none")},
		{"snapshots on", PlaywrightOptions{OutputDir: "/lease", Snapshots: true, Command: "/opt/npx"}, "/opt/npx", base},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := PlaywrightChild(tt.opts)
			if c.Prefix != "playwright" || c.Command != tt.cmd || !reflect.DeepEqual(c.Args, tt.args) {
				t.Errorf("child = %+v, want %s %v", c, tt.cmd, tt.args)
			}
		})
	}
}

func TestUpgradeCheck(t *testing.T) {
	newer := func(context.Context, string) (string, error) { return "0.1.0", nil }
	same := func(context.Context, string) (string, error) { return PlaywrightMCP.Version, nil }
	broken := func(context.Context, string) (string, error) { return "", errors.New("offline") }
	tests := []struct {
		name   string
		latest func(context.Context, string) (string, error)
		want   Upgrade
	}{
		{"behind", newer, Upgrade{Pin: PlaywrightMCP, Latest: "0.1.0"}},
		{"current", same, Upgrade{Pin: PlaywrightMCP, Latest: PlaywrightMCP.Version, Current: true}},
		{"lookup fails", broken, Upgrade{Pin: PlaywrightMCP, Error: "offline"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := UpgradeCheck(context.Background(), tt.latest); !reflect.DeepEqual(got, []Upgrade{tt.want}) {
				t.Errorf("UpgradeCheck = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// npmOnPath puts an `npm` script that prints body first on PATH.
func npmOnPath(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "npm"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestLatestVersionAsksNPM(t *testing.T) {
	npmOnPath(t, `[ "$1 $2 $3" = "view @playwright/mcp version" ] && echo 9.9.9`)
	if got := UpgradeCheck(context.Background(), nil); got[0].Latest != "9.9.9" || got[0].Error != "" {
		t.Errorf("UpgradeCheck = %+v, want npm's 9.9.9", got)
	}
	npmOnPath(t, "exit 1")
	if _, err := LatestVersion(context.Background(), "@playwright/mcp"); err == nil || !strings.Contains(err.Error(), "npm view @playwright/mcp") {
		t.Errorf("a failing npm must be reported: %v", err)
	}
}
