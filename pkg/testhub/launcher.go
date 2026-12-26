package testhub

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/upstream"
)

// Launcher is the package manager that downloads and starts a server published on npm. The user chooses it.
type Launcher string

const (
	// LauncherAuto is no choice: Bun when it is installed, otherwise npx.
	LauncherAuto Launcher = ""
	// LauncherBun starts servers with bunx, and never with npx.
	LauncherBun Launcher = "bun"
	// LauncherNpx starts servers with npx, and never with bunx.
	LauncherNpx Launcher = "npx"
)

// ParseLauncher reads a user's setting: "bun" or "npx" in any case, or nothing for LauncherAuto.
func ParseLauncher(setting string) (Launcher, error) {
	l := Launcher(strings.ToLower(strings.TrimSpace(setting)))
	switch l {
	case LauncherAuto, LauncherBun, LauncherNpx:
		return l, nil
	}
	return "", fmt.Errorf(`the launcher %q is unknown: set it to "bun" or "npx", or leave it out`, setting)
}

// manager is how one launcher does its two tasks. Each task is a command line that a package is added to.
type manager struct {
	run, view []string
	env       func() []string // the variables a server started by it needs
	missing   string          // what to do when it is not installed
}

// bunx runs without --bun: a package written for Node.js, which is what Playwright supports, then runs on Node.js,
// and on Bun itself when the machine has no Node.js (docs/ARCHITECTURE.md, section 2d).
var (
	bun = manager{run: []string{"bunx"}, view: []string{"bun", "pm", "view"}, env: upstream.BunEnv,
		missing: `install Bun (https://bun.com) and put it on the PATH, or set the launcher to "npx"`}
	npx = manager{run: []string{"npx", "-y"}, view: []string{"npm", "view"}, env: upstream.NodeEnv,
		missing: `install Node.js (https://nodejs.org) and put it on the PATH, or set the launcher to "bun"`}
)

func (m manager) runs() []string  { return m.run }
func (m manager) views() []string { return m.view }

// choose returns the manager for a task. The error says why its program cannot run and what to do; the manager is
// then still the chosen one, or the zero value for an unknown launcher.
func (l Launcher) choose(task func(manager) []string) (manager, error) {
	known, err := ParseLauncher(string(l))
	if err != nil {
		return manager{}, err
	}
	_, noBun := exec.LookPath(task(bun)[0])
	_, noNpx := exec.LookPath(task(npx)[0])
	switch {
	case known == LauncherBun && noBun != nil:
		return bun, fmt.Errorf(`the launcher is "bun", but %w: %s`, noBun, bun.missing)
	case known == LauncherNpx && noNpx != nil:
		return npx, fmt.Errorf(`the launcher is "npx", but %w: %s`, noNpx, npx.missing)
	case known == LauncherBun, known == LauncherAuto && noBun == nil:
		return bun, nil
	case noNpx != nil:
		return npx, fmt.Errorf("%w, %w: install Bun (https://bun.com) or Node.js (https://nodejs.org) and put it on the PATH", noBun, noNpx)
	}
	return npx, nil
}

// forCommand returns the manager whose arguments a program chosen by the host takes: the launcher's, or without
// one bunx's for a program of that name and npx's for any other.
func (l Launcher) forCommand(command string) (manager, error) {
	known, err := ParseLauncher(string(l))
	if err != nil {
		return manager{}, err
	}
	name := filepath.Base(command)
	if known == LauncherBun || known == LauncherAuto && strings.TrimSuffix(name, filepath.Ext(name)) == "bunx" {
		return bun, nil
	}
	return npx, nil
}

// LatestVersion asks the launcher's package manager for the newest version of a package: `bun pm view <package>
// version` or `npm view <package> version`.
func (l Launcher) LatestVersion(ctx context.Context, pkg string) (string, error) {
	m, err := l.choose(manager.views)
	if err != nil {
		return "", err
	}
	args := append(m.view[1:len(m.view):len(m.view)], pkg)
	out, err := exec.CommandContext(ctx, m.view[0], append(args, "version")...).Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", strings.Join(m.view, " "), pkg, err)
	}
	return strings.TrimSpace(string(out)), nil
}
