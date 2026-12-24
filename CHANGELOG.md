# Changelog

All notable changes are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project follows [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added
- `pkg/upstream`: a generic proxy for external MCP servers (stdio and streamable HTTP) with a status tool; the official Penpot MCP server is a known entry, disabled by default. `pkg/testhub` runs on it, and its status now also reports a child that stopped after the start (DMCP-43).
- `pkg/penpot`: a host-neutral, read-only Penpot port and the tools `penpot_files`, `penpot_pages`, `penpot_tokens`, `penpot_tokens_css`, `penpot_components`, `penpot_frames`, `penpot_frame` and `penpot_export_svg`. Answers have a size limit, an unconfigured or unreachable Penpot is a tool error, and the host's secrets are removed from errors (DMCP-2).
- Live tests with the build tag `penpotlive`: the `penpot_*` tools against a running Penpot, and the pinned official Penpot MCP server behind `pkg/upstream` (DMCP-43).
- `penpot.ErrNeedsSession`: a host says with it that Penpot wants a signed-in session, as its exporter does (DMCP-43).

### Fixed
- `pkg/penpot`: a token that refers to another token with the same CSS property no longer declares the property twice, and bare numbers of `borderWidth` tokens and of shadow offsets, blur and spread get `px` (DMCP-43).
- `pkg/mcpclient`: closing a stdio server also stops what it started. Behind a wrapper such as `npx` the real server kept running, and `Close` waited for it (DMCP-43).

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
