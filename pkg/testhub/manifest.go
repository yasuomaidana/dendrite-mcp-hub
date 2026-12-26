// Package testhub builds the synapse-test MCP endpoint: it starts pinned upstream MCP servers (today the
// Playwright one) as stdio children, lists their tools under a prefix and forwards calls to them. It holds no
// test logic and makes no LLM call. k6 is not proxied: grafana/mcp-k6 is AGPL-3.0 and needs a custom k6
// build, so load tests run through the plain k6 CLI in Dendrite instead (DMCP-41 decision).
package testhub

import (
	"context"
	"slices"
)

// Pin is an upstream package at the version the hub runs.
type Pin struct {
	Package string `json:"package"`
	Version string `json:"version"`
}

// PlaywrightMCP is the pinned Playwright MCP server (Apache-2.0); see docs/specs research brief of DEN-952.
var PlaywrightMCP = Pin{Package: "@playwright/mcp", Version: "0.0.86"}

// Pins lists every upstream the hub runs.
var Pins = []Pin{PlaywrightMCP}

// PlaywrightOptions shape the Playwright child.
type PlaywrightOptions struct {
	// OutputDir receives traces and screenshots: the lease directory of the working copy.
	OutputDir string
	// Snapshots keeps accessibility snapshots in responses; off by default because they cost tokens.
	Snapshots bool
	// Launcher starts the server; the zero value is LauncherAuto. ParseLauncher reads it from a user's setting.
	Launcher Launcher
	// Command replaces the launcher's program, for example with the path of an npx or bunx that is not on the PATH.
	// It gets the arguments of Launcher; without one, those of bunx when that is its file name, otherwise npx's.
	Command string
}

// PlaywrightChild is the child that runs the pinned @playwright/mcp headless. A launcher that is unknown or not
// installed is the child's Problem. The child gets the variables its launcher needs (upstream.BunEnv or
// upstream.NodeEnv) and those that say where Playwright's browsers are, not the rest of the host's environment;
// append to PassEnv for more, such as a PLAYWRIGHT_MCP_* setting.
func PlaywrightChild(o PlaywrightOptions) Child {
	c := Child{Prefix: "playwright"}
	m, err := o.Launcher.choose(manager.runs)
	if o.Command != "" {
		m, err = o.Launcher.forCommand(o.Command)
	}
	if err != nil {
		c.Problem = err.Error()
	}
	if m.run == nil {
		return c // no command either, so that nothing starts when a host does not look at Problem
	}
	c.Command = m.run[0]
	if o.Command != "" {
		c.Command = o.Command
	}
	c.Args = append(slices.Clone(m.run[1:]), PlaywrightMCP.Package+"@"+PlaywrightMCP.Version, "--headless", "--output-dir", o.OutputDir)
	if !o.Snapshots {
		c.Args = append(c.Args, "--snapshot-mode", "none")
	}
	c.PassEnv = append(m.env(), "PLAYWRIGHT_BROWSERS_PATH", "PLAYWRIGHT_DOWNLOAD_HOST")
	return c
}

// Upgrade compares one pin with the latest published version.
type Upgrade struct {
	Pin
	Latest  string `json:"latest"`
	Current bool   `json:"current"`
	Error   string `json:"error,omitempty"`
}

// LatestVersion is LauncherAuto.LatestVersion: it asks Bun when it is installed, otherwise npm.
func LatestVersion(ctx context.Context, pkg string) (string, error) {
	return LauncherAuto.LatestVersion(ctx, pkg)
}

// UpgradeCheck compares every pin with latest (LatestVersion when nil). For a user who chose a launcher, pass that
// launcher's LatestVersion.
func UpgradeCheck(ctx context.Context, latest func(context.Context, string) (string, error)) []Upgrade {
	if latest == nil {
		latest = LatestVersion
	}
	out := make([]Upgrade, 0, len(Pins))
	for _, p := range Pins {
		u := Upgrade{Pin: p}
		if v, err := latest(ctx, p.Package); err != nil {
			u.Error = err.Error()
		} else {
			u.Latest, u.Current = v, v == p.Version
		}
		out = append(out, u)
	}
	return out
}
