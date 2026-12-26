# dendrite-mcp-hub

Go unified MCP host bridging JetBrains IDEs, Penpot MCP, Plane AI, Engram and Dendrite tools (Pillar 5/9)

`dendrite-mcp-hub` (`github.com/yasuomaidana/dendrite-mcp-hub`) provides the Model Context Protocol (MCP) JSON-RPC 2.0 server and tool registry (`pkg/mcpserver`), the generic outbound MCP client (`pkg/mcpclient`), the streamable-HTTP handler for the registry (`pkg/mcphttp`), the JetBrains IDE bridge and configuration (`pkg/jetbrains`), and cross-language IPC contract drift monitoring (`pkg/polyglot/contract`).
Its client can reach any stdio or HTTP MCP server; `pkg/upstream` re-exports the tools of external servers through the registry (Engram is registered directly with the agents instead, DEN-427).
It also coordinates the multi-IDE plugin adapters (JetBrains, VS Code, Neovim, Zed) while delegating control-plane orchestration to `dendrite-control` and AST, Git, and RAG compute to the Rust sidecar crates (`dendrite-core-rs`, `dendrite-git-rs`, `dendrite-rag-rs`).
See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the technical specification and [docs/RESPONSIBILITIES.md](docs/RESPONSIBILITIES.md) for the ownership boundary, MCP tool-family map and Plane (`DMCP`) ticket tracking.

## Status of 0.4.1

| Package | State |
|---|---|
| `pkg/mcpclient` | complete: generic stdio and HTTP MCP client; the stdio handshake is tested against a real server and live against Engram; 100% test coverage |
| `pkg/mcphttp` | complete: serves a registry over the MCP streamable-HTTP transport (go-sdk); tested against the client in both response modes; 100% test coverage |
| `pkg/jetbrains` | complete: reverse IDE client, merge-safe MCP registration with per-synapse scopes, run configurations; 100% test coverage |
| `pkg/polyglot/contract` | complete: cross-language IPC contract drift monitor; 100% test coverage |
| `pkg/upstream` | since 0.3.0: proxies external MCP servers (stdio or streamable HTTP). Each entry's tools are listed as `<name>_<tool>`; an entry that is down leaves the hub running and the status tool says why. The official Penpot MCP server is a known entry (`OfficialPenpot`), disabled by default because it needs a person's browser tab. The pinned `@penpot/mcp` was checked live without that tab: its tools are listed and a call that needs the tab is a tool error; drawing on a canvas is not checked. 100% test coverage |
| `pkg/testhub` | since 0.3.0: the `synapse-test` endpoint. It starts the pinned `@playwright/mcp` (0.0.86, headless, `--snapshot-mode none` unless snapshots are asked for) as a stdio child, lists its tools as `playwright_*` and forwards calls unchanged; `testhub_status` says which children run. One browser lease per working copy, with acquire/release events. k6 is not proxied (grafana/mcp-k6 is AGPL-3.0 and needs an xk6 build): Dendrite runs the k6 CLI itself. 100% test coverage |
| `pkg/penpot` | since 0.3.0: read-only `penpot_*` tools (files, pages, tokens, tokens as CSS, components, frames, one frame's layout, SVG export) over a host-neutral `Port` that the host implements on the Penpot RPC API. No host implements it in this repository; the tests bring their own small port, which reads two designs from a running Penpot 2.18.3 and, offline, its recorded answers. `penpot_export_svg` has no working host yet: Penpot's exporter takes a signed-in session, not an access token. 100% test coverage |
| `pkg/mcpserver` | the server core, its types and the host-neutral helpers (result and schema builders, `FilterTools`, the probe harness). The tool implementations (about 11,000 lines) stay in the Dendrite control repository: they import its Plane, RAG and environment packages, and the hub never imports the control repository |

## Build and test

```bash
go build ./... && go vet ./... && go test ./... -cover
go test -tags integration ./pkg/testhub   # opens a local page with the pinned @playwright/mcp, through bunx and npx; needs Chrome, Bun and Node.js
```

The first headless browser launch can take longer than the stdio transport's default 30-second call timeout: hosts call the Playwright tools with a context that carries a longer deadline.

On a very busy machine (load average above 100) a network helper of Chrome can stay behind, idle, after the hub has closed the server. This does not depend on the launcher; the integration test logs the process id.

### Live tests against Penpot

CI cannot reach a Penpot, so these run by hand, with the build tag `penpotlive`. A missing setting or server fails them; they never skip.

```bash
# The eight penpot_* tools, about 20 s. Reads the design "dendrite-scratch" and, in the same project, makes
# "dendrite-scratch-hub" when it is missing. It writes nothing else and names no other design.
export PENPOT_BACKEND_URL=http://127.0.0.1:9001 PENPOT_EXPORTER_URL=http://127.0.0.1:9002
export PENPOT_ACCESS_TOKEN=...   # Penpot: Profile > Access tokens; needs the flag enable-access-tokens
go test -count=1 -tags penpotlive -run Live ./pkg/penpot

# The official MCP server behind the hub, about 3 minutes: npx downloads and builds the pinned package in a
# temporary directory. It needs Node.js and the network, but no Penpot and no token.
go test -count=1 -tags penpotlive -run Live ./pkg/upstream
```

The version of the official server is `OfficialPenpotPackage` in `pkg/upstream/entry.go`. After an upgrade, run the second test: it checks the list of tools and that a call without a browser tab is still recognised as a failure. While it runs, that server's WebSocket port listens on every network interface; the package has no setting for it.

### Environment of external servers

A stdio server that the hub starts gets the whole environment of the host, access tokens included, unless its entry names the variables to pass:

```go
upstream.Entry{Name: "docs", Command: "npx", Args: []string{"-y", "some-mcp-server"},
	PassEnv: append(upstream.NodeEnv(), "DOCS_API_KEY")} // what npx needs, and this server's own key
```

`upstream.BunEnv()` is the list for a server that runs through `bunx`. `testhub.PlaywrightChild` passes only the list of its launcher and the location of Playwright's browsers.

### Bun or npx

The user chooses what starts the Playwright server. A host reads the setting and passes it on:

```go
launcher, err := testhub.ParseLauncher(setting) // "bun", "npx" or "" (no choice); anything else is an error
child := testhub.PlaywrightChild(testhub.PlaywrightOptions{OutputDir: dir, Launcher: launcher})
```

| Setting | Starts the server with |
|---|---|
| `bun` | `bunx`; when it is not installed, `testhub_status` says what to install or set, and `npx` is not used instead |
| `npx` | `npx -y`; when it is not installed, the same the other way round |
| nothing | `bunx` when it is on the PATH, otherwise `npx -y` |

`PlaywrightOptions.Command` replaces the program, for example with the path of a `bunx` that is not on the PATH. With `bunx` the server runs on Node.js when that is installed, and on Bun otherwise; [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) (2d) says why.

### Upgrading the pinned test servers

`testhub.UpgradeCheck(ctx, nil)` compares each pin in `pkg/testhub/manifest.go` with the latest published version (`bun pm view` when Bun is installed, otherwise `npm view`; pass `launcher.LatestVersion` instead of `nil` for a chosen launcher) and reports `latest` and `current` per package. To upgrade, change the version in `manifest.go` and run the integration test.

See [CHANGELOG.md](CHANGELOG.md) for what each release contains.

## Release references

A final version refers to its sibling projects by release tag, or by their `main` branch, never by `develop`, a
`rev` or a bare git dependency. `scripts/check-release-refs.sh` (job `release refs`, on every pull request and on
pushes to main) fails when a `Cargo.toml` git dependency has no `tag = "vX.Y.Z"` and is not on `branch = "main"`,
when it names a `rev` or another branch, when a workflow checks out a `develop` ref, or when a Markdown file links
to a `develop` branch. `scripts/tests/check-release-refs.test.sh` tests the guard with passing and failing fixtures.
