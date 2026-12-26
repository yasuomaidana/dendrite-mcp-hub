# Changelog

All notable changes are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project follows [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.4.1] - 2026-12-26

### Fixed
- The server and the clients report the version of their release. Release 0.4.0 reports 0.3.1 in `mcpserver.DefaultVersion` and in the client identities of `pkg/mcpclient` and `pkg/jetbrains`. Apart from the version, the code is the same as in 0.4.0 (DMCP-52).

## [0.4.0] - 2026-12-26

### Added
- The user chooses what starts the Playwright server: `testhub.PlaywrightOptions.Launcher` is `LauncherBun` (`bunx`) or `LauncherNpx` (`npx -y`), and `testhub.ParseLauncher` reads it from a setting (`bun`, `npx` or empty). A chosen launcher is never replaced by the other one: when it is missing, the status says what to install or set (DMCP-50).
- `Launcher.LatestVersion` asks the chosen launcher's package manager for the latest version of a package (`bun pm view` or `npm view`) and can be passed to `testhub.UpgradeCheck` (DMCP-50).
- `upstream.BunEnv()`: the `PassEnv` for a server that runs through `bunx`, which is `NodeEnv()` with `BUN_INSTALL` and `BUN_INSTALL_CACHE_DIR` (DMCP-50).
- `upstream.Entry.Problem` and `testhub.Child.Problem`: why an entry cannot start, when its host knows it beforehand. The entry is not started and the status shows the text (DMCP-50).

### Changed
- Without a choice, `testhub.PlaywrightChild` starts the server with Bun when `bunx` is on the PATH, and with `npx` otherwise. It was always `npx`; set `LauncherNpx` to keep that. `PlaywrightOptions.Command` still replaces the program: it gets the arguments of `npx`, unless `Launcher` is `LauncherBun` or its file name is `bunx` (DMCP-50).
- `testhub.LatestVersion`, and with it `testhub.UpgradeCheck(ctx, nil)`, asks Bun when it is installed, otherwise npm (DMCP-50).

## [0.3.1] - 2026-12-25

### Added
- `upstream.Entry.PassEnv` and `testhub.Child.PassEnv`: the names of the environment variables that a stdio child gets. Without it (nil) the child still gets all of them, also access tokens and API keys. `upstream.NodeEnv()` is the list for a server that runs through `npx`, and `mcpclient.NewStdioTransportEnv` starts a stdio server with a given environment (DMCP-47).

### Changed
- `testhub.PlaywrightChild` no longer sees the host's other environment variables: it gets `upstream.NodeEnv()` (`PATH`, `HOME`, temporary directories, locale, proxies, certificates, Node.js and npm settings), `PLAYWRIGHT_BROWSERS_PATH` and `PLAYWRIGHT_DOWNLOAD_HOST`. A host that configures Playwright with other variables, such as `PLAYWRIGHT_MCP_*`, or that keeps npm access tokens in variables, appends their names to the child's `PassEnv` (DMCP-47).
- `upstream.OfficialPenpot` carries `upstream.NodeEnv()` too. It is reached by URL, so this only matters to a host that replaces the URL with a command: that server no longer sees other variables, and its `PENPOT_MCP_*` settings have to be appended (DMCP-47).
- `pkg/mcpclient`: the client no longer announces the `roots` capability, which it never served (DMCP-46).

### Fixed
- `pkg/mcpclient`: requests that a server sends to the client are answered, over stdio and streamable HTTP: `ping` with an empty result, any other method with the JSON-RPC error "method not found" (-32601). They used to be ignored, so a server could hold back a call until its own timeout: the first Playwright call waited 60 s for `roots/list`. Over streamable HTTP at most 8 answers are written at once (DMCP-46).

## [0.3.0] - 2026-12-24

### Added
- `pkg/upstream`: a generic proxy for external MCP servers (stdio and streamable HTTP) with a status tool; the official Penpot MCP server is a known entry, disabled by default (DMCP-43).
- `pkg/testhub`: the `synapse-test` endpoint, built on `pkg/upstream`. It starts the pinned `@playwright/mcp` 0.0.86 headless, lists its tools as `playwright_*` and reports its children, also one that stopped after the start, with `testhub_status`. `Leases` gives one browser per working copy, and `UpgradeCheck` compares the pin with npm (DMCP-41, DMCP-43).
- `pkg/penpot`: a host-neutral, read-only Penpot port and the tools `penpot_files`, `penpot_pages`, `penpot_tokens`, `penpot_tokens_css`, `penpot_components`, `penpot_frames`, `penpot_frame` and `penpot_export_svg`. Answers have a size limit, an unconfigured or unreachable Penpot is a tool error, and the host's secrets are removed from errors (DMCP-2). The host implements the port; this module contains no implementation of it.
- `penpot.ErrNeedsSession`: a host says with it that Penpot wants a signed-in session (DMCP-43).
- Live tests with the build tag `penpotlive`: the `penpot_*` tools against a running Penpot, and the pinned official Penpot MCP server behind `pkg/upstream` (DMCP-43).

### Changed
- `pkg/mcpclient`: on Unix a stdio server runs in its own process group, so Ctrl-C in a terminal no longer reaches it directly; it stops when the client is closed (DMCP-43).
- CI: a pull request that only adds or edits Markdown or licence files skips the heavy steps; every job still starts and reports (#12).

### Fixed
- `pkg/mcpclient`: closing a stdio server also stops what it started (on Unix). Behind a wrapper such as `npx` the real server kept running, and `Close` waited for it (DMCP-43).

### Known limits
- `penpot_export_svg` needs a signed-in Penpot session. With only an access token, Penpot's exporter (checked with 2.18.3) refuses, and the tool returns a clear error that says so and points to `penpot_frame`, provided that the host reports the refusal as `ErrNeedsSession` (DMCP-43).

## [0.2.0] - 2026-11-26

### Changed
- CI installs `loom-gate` from dendrite-rag-rs `v0.2.0`, the first release without the BUSL-1.1 oxillama backend (DMCP-40).

### Added
- `docs/adr/0001-penpot-mcp-deployment.md`: the official Penpot MCP server works through a browser plugin and is not headless, so the hub's Penpot tools read the Penpot RPC API and the official server is an optional interactive upstream (DMCP #3).
- `pkg/mcphttp` and `mcpclient.StreamableHTTPTransport`: the registry served over the MCP streamable-HTTP transport (sessions, JSON or SSE answers) and a client transport for it, both on the official go-sdk; stdio is unchanged. Adds the `github.com/modelcontextprotocol/go-sdk` dependency and raises the `go` directive to 1.25.0 (DMCP-37).
- `pkg/mcpclient`: generic outbound MCP client (stdio and HTTP transports, `Notify`, per-call timeouts, response matching by id, stderr in errors); `pkg/jetbrains` re-exports it (DMCP-34).
- CI: `.github/workflows/release-refs.yml` runs `scripts/check-release-refs.sh` on every pull request, the same guard as the other Dendrite repositories (DMCP-33).
- CI: `.github/workflows/complexity.yml` cross-checks function complexity with `gocyclo` and `gocognit`; report only while the debt (DMCP-28) is open (DMCP-27).

### Fixed
- The stdio MCP client hung in `Connect` against any real server: `notifications/initialized` went through `Send`, which waits for a reply that notifications never get. It also ignored its context, assumed one reply line per request, and left the child unreaped. Checked live against `engram mcp --tools=agent` (DMCP-34).

### Changed
- Docs no longer plan an Engram upstream: Engram is registered directly with the agents (DEN-427) (DMCP-34).

## [0.1.0]

First release as a standalone module, `github.com/yasuomaidana/dendrite-mcp-hub` (DEN-971, DMCP-1).

### Added
- `pkg/mcpserver`: the MCP JSON-RPC 2.0 server core and its types, merged from the Dendrite control repository.
- `pkg/jetbrains`: the reverse IDE client and configuration bridge, with merge-safe MCP registration and per-synapse IDE scopes (DEN-1004); `inter serve` registration and run configurations that use the cobra command names (DEN-1032).
- `pkg/polyglot/contract`: monitor for cross-language IPC contract drift.
- Synapse identity and the `dendrite-ecosystem` MCP entry for this repository; own technical specification (`docs/ARCHITECTURE.md`) and responsibilities (`docs/RESPONSIBILITIES.md`).
- CI quality workflow: no code file over 500 lines and no duplicated blocks (DMCP-11).

### Changed
- `docs/RESPONSIBILITIES.md` no longer claims the Penpot parser: it stays in `dendrite-control` because it imports control packages; the hub owns only the planned Penpot MCP proxy (DMCP-35).
- The default MCP binary written into IDE configuration is the running `dendrite` executable, never `<project>/bin/dendrite`.
- The four Go files over the line limit were split (DMCP-11).
- `pkg/jetbrains` and `pkg/polyglot/contract` reach 100% test coverage: repeated blocks were removed, error paths that cannot happen were dropped, and process-level calls (working directory, executable lookup, stdin and stdout) sit behind small seams so their failures are tested (DMCP-25).
- Imported Dendrite documents were reduced to the ones native to the hub.

### Not in this release
- The MCP tool implementations (`pkg/mcpserver` tools) still live in the control repository; their move is tracked as DMCP-1.
