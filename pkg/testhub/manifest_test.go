package testhub

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
)

func TestPlaywrightChild(t *testing.T) {
	base := []string{"@playwright/mcp@" + PlaywrightMCP.Version, "--headless", "--output-dir", "/lease"}
	npx := append([]string{"-y"}, base...)
	tests := []struct {
		name string
		opts PlaywrightOptions
		cmd  string
		args []string
	}{
		{"snapshots off by default", PlaywrightOptions{OutputDir: "/lease", Command: "/opt/npx"}, "/opt/npx", append(slices.Clone(npx), "--snapshot-mode", "none")},
		{"snapshots on", PlaywrightOptions{OutputDir: "/lease", Snapshots: true, Command: "/opt/npx"}, "/opt/npx", npx},
		{"Bun takes no -y", PlaywrightOptions{OutputDir: "/lease", Snapshots: true, Command: "/opt/bunx"}, "/opt/bunx", base},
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
