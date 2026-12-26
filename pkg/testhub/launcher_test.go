//go:build unix

package testhub

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/upstream"
)

// onPath makes PATH a directory that holds only these programs: shell scripts, by name.
func onPath(t *testing.T, programs map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range programs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

// installed is a PATH with these programs, which do nothing.
func installed(t *testing.T, names ...string) {
	t.Helper()
	programs := map[string]string{}
	for _, name := range names {
		programs[name] = "exit 0"
	}
	onPath(t, programs)
}

func TestParseLauncher(t *testing.T) {
	for setting, want := range map[string]Launcher{"": LauncherAuto, " ": LauncherAuto, "bun": LauncherBun, " Bun\n": LauncherBun, "NPX": LauncherNpx} {
		if got, err := ParseLauncher(setting); err != nil || got != want {
			t.Errorf("ParseLauncher(%q) = %q, %v, want %q", setting, got, err, want)
		}
	}
	for _, setting := range []string{"yarn", "bunx", "auto"} {
		if _, err := ParseLauncher(setting); err == nil || !strings.Contains(err.Error(), `"bun" or "npx"`) {
			t.Errorf("ParseLauncher(%q) must name the values it takes: %v", setting, err)
		}
	}
}

// DMCP-50 AC-1: the launcher is the user's choice; without one it is Bun when installed, otherwise npx. A missing or
// unknown launcher is a problem that says what to do, never a switch to the other one.
func TestTheLauncherOfPlaywright(t *testing.T) {
	both, none := []string{"bunx", "npx"}, []string(nil)
	tests := map[string]struct {
		installed []string
		opts      PlaywrightOptions
		command   string
		npxArgs   bool
		problem   []string // what the text must contain; nil wants no problem
	}{
		"nothing set, both installed":  {both, PlaywrightOptions{}, "bunx", false, nil},
		"nothing set, only Bun":        {[]string{"bunx"}, PlaywrightOptions{}, "bunx", false, nil},
		"nothing set, only npx":        {[]string{"npx"}, PlaywrightOptions{}, "npx", true, nil},
		"nothing set, none installed":  {none, PlaywrightOptions{}, "npx", true, []string{"install Bun", "or Node.js"}},
		"bun chosen":                   {both, PlaywrightOptions{Launcher: LauncherBun}, "bunx", false, nil},
		"npx chosen":                   {both, PlaywrightOptions{Launcher: LauncherNpx}, "npx", true, nil},
		"bun chosen but missing":       {[]string{"npx"}, PlaywrightOptions{Launcher: LauncherBun}, "bunx", false, []string{`"bunx"`, "install Bun", `set the launcher to "npx"`}},
		"npx chosen but missing":       {[]string{"bunx"}, PlaywrightOptions{Launcher: LauncherNpx}, "npx", true, []string{`"npx"`, "install Node.js", `set the launcher to "bun"`}},
		"unknown launcher":             {both, PlaywrightOptions{Launcher: "yarn"}, "", true, []string{`"yarn"`, `"bun" or "npx"`}},
		"path of bunx":                 {none, PlaywrightOptions{Command: "/opt/bunx"}, "/opt/bunx", false, nil},
		"path of bunx on Windows":      {none, PlaywrightOptions{Command: "/opt/bunx.exe"}, "/opt/bunx.exe", false, nil},
		"path of npx":                  {both, PlaywrightOptions{Command: "/opt/npx"}, "/opt/npx", true, nil},
		"own program, bun's arguments": {none, PlaywrightOptions{Command: "/opt/start", Launcher: LauncherBun}, "/opt/start", false, nil},
		"own program, npx's arguments": {none, PlaywrightOptions{Command: "/opt/start", Launcher: LauncherNpx}, "/opt/start", true, nil},
		"own program, unknown":         {none, PlaywrightOptions{Command: "/opt/start", Launcher: "yarn"}, "", true, []string{`"yarn"`}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			installed(t, tt.installed...)
			c := PlaywrightChild(tt.opts)
			if c.Command != tt.command {
				t.Errorf("command = %q, want %q", c.Command, tt.command)
			}
			checkProblem(t, c.Problem, tt.problem)
			if tt.command != "" {
				checkArguments(t, c, tt.npxArgs)
			}
		})
	}
}

// checkProblem wants a text with all these parts, or none at all without parts.
func checkProblem(t *testing.T, problem string, parts []string) {
	t.Helper()
	if (problem != "") != (parts != nil) {
		t.Errorf("problem = %q, want one: %v", problem, parts != nil)
	}
	for _, part := range parts {
		if !strings.Contains(problem, part) {
			t.Errorf("problem = %q, want %q in it", problem, part)
		}
	}
}

// checkArguments wants the arguments and the variables that npx takes, or those that bunx takes.
func checkArguments(t *testing.T, c Child, npx bool) {
	t.Helper()
	if c.Args[0] == "-y" != npx || !slices.Contains(c.Args[:2], "@playwright/mcp@"+PlaywrightMCP.Version) {
		t.Errorf("args = %v, want the pinned package, after -y only for npx", c.Args)
	}
	want := upstream.BunEnv()
	if npx {
		want = upstream.NodeEnv()
	}
	if want = append(want, "PLAYWRIGHT_BROWSERS_PATH", "PLAYWRIGHT_DOWNLOAD_HOST"); !slices.Equal(c.PassEnv, want) {
		t.Errorf("PassEnv = %v, want %v", c.PassEnv, want)
	}
}

// The advice reaches the status tool. A host that builds a child from Prefix, Command, Args and PassEnv alone still
// learns which program is missing, and the chosen launcher is not replaced by the installed one.
func TestAMissingLauncherIsInTheStatus(t *testing.T) {
	installed(t, "npx")
	c := PlaywrightChild(PlaywrightOptions{OutputDir: "/lease", Launcher: LauncherBun})
	four := Child{Prefix: c.Prefix, Command: c.Command, Args: c.Args, PassEnv: c.PassEnv}
	for want, child := range map[string]Child{"install Bun": c, `"bunx": executable file not found`: four} {
		h := Start(context.Background(), child)
		if got := h.Status()["playwright"]; !strings.HasPrefix(got, "unavailable: ") || !strings.Contains(got, want) {
			t.Errorf("status = %q, want %q in it", got, want)
		}
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	}
}

// DMCP-50 AC-5: either package manager can name the latest version, and only the chosen one is asked.
func TestLatestVersion(t *testing.T) {
	const (
		bun    = `[ "$*" = "pm view @playwright/mcp version" ] && echo 8.8.8`
		npm    = `[ "$*" = "view @playwright/mcp version" ] && echo 9.9.9`
		broken = "exit 1"
	)
	tests := map[string]struct {
		installed map[string]string
		launcher  Launcher
		want, err string
	}{
		"nothing set, both":   {map[string]string{"bun": bun, "npm": npm}, LauncherAuto, "8.8.8", ""},
		"only Bun":            {map[string]string{"bun": bun}, LauncherAuto, "8.8.8", ""},
		"only npm":            {map[string]string{"npm": npm}, LauncherAuto, "9.9.9", ""},
		"npx chosen":          {map[string]string{"bun": bun, "npm": npm}, LauncherNpx, "9.9.9", ""},
		"npx chosen, missing": {map[string]string{"bun": bun}, LauncherNpx, "", "install Node.js"},
		"bun chosen, missing": {map[string]string{"npm": npm}, LauncherBun, "", "install Bun"},
		"none":                {nil, LauncherAuto, "", "install Bun"},
		"Bun fails":           {map[string]string{"bun": broken, "npm": npm}, LauncherAuto, "", "bun pm view @playwright/mcp"},
		"npm fails":           {map[string]string{"npm": broken}, LauncherAuto, "", "npm view @playwright/mcp"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			onPath(t, tt.installed)
			got := UpgradeCheck(context.Background(), tt.launcher.LatestVersion)[0]
			if got.Latest != tt.want || (got.Error == "") != (tt.err == "") || !strings.Contains(got.Error, tt.err) {
				t.Errorf("UpgradeCheck = %+v, want %q, error %q", got, tt.want, tt.err)
			}
			if tt.launcher == LauncherAuto {
				if auto := UpgradeCheck(context.Background(), nil)[0]; auto != got {
					t.Errorf("without a lookup UpgradeCheck = %+v, want %+v", auto, got)
				}
			}
		})
	}
}
