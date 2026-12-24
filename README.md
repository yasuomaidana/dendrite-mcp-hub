# dendrite-mcp-hub

Go unified MCP host bridging JetBrains IDEs, Penpot MCP, Plane AI, Engram and Dendrite tools (Pillar 5/9)

`dendrite-mcp-hub` (`github.com/yasuomaidana/dendrite-mcp-hub`) provides the Model Context Protocol (MCP) JSON-RPC 2.0 server and tool registry (`pkg/mcpserver`), the generic outbound MCP client (`pkg/mcpclient`), the streamable-HTTP handler for the registry (`pkg/mcphttp`), the JetBrains IDE bridge and configuration (`pkg/jetbrains`), and cross-language IPC contract drift monitoring (`pkg/polyglot/contract`).
Its client can reach any stdio or HTTP MCP server; `pkg/upstream` re-exports the tools of external servers through the registry (Engram is registered directly with the agents instead, DEN-427).
It also coordinates the multi-IDE plugin adapters (JetBrains, VS Code, Neovim, Zed) while delegating control-plane orchestration to `dendrite-control` and AST, Git, and RAG compute to the Rust sidecar crates (`dendrite-core-rs`, `dendrite-git-rs`, `dendrite-rag-rs`).
See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the technical specification and [docs/RESPONSIBILITIES.md](docs/RESPONSIBILITIES.md) for the ownership boundary, MCP tool-family map and Plane (`DMCP`) ticket tracking.

## Status of 0.2.0

| Package | State |
|---|---|
| `pkg/mcpclient` | complete: generic stdio and HTTP MCP client; the stdio handshake is tested against a real server and live against Engram; 100% test coverage |
| `pkg/mcphttp` | complete: serves a registry over the MCP streamable-HTTP transport (go-sdk); tested against the client in both response modes; 100% test coverage |
| `pkg/jetbrains` | complete: reverse IDE client, merge-safe MCP registration with per-synapse scopes, run configurations; 100% test coverage |
| `pkg/polyglot/contract` | complete: cross-language IPC contract drift monitor; 100% test coverage |
| `pkg/upstream` | new: proxies external MCP servers (stdio or streamable HTTP). Each entry's tools are listed as `<name>_<tool>`; an entry that is down leaves the hub running and the status tool says why. The official Penpot MCP server is a known entry (`OfficialPenpot`), disabled by default because it needs a person's browser tab; it was not checked live. 100% test coverage |
| `pkg/testhub` | new: the `synapse-test` endpoint. It starts the pinned `@playwright/mcp` (0.0.86, headless, `--snapshot-mode none` unless snapshots are asked for) as a stdio child, lists its tools as `playwright_*` and forwards calls unchanged; `testhub_status` says which children run. One browser lease per working copy, with acquire/release events. k6 is not proxied (grafana/mcp-k6 is AGPL-3.0 and needs an xk6 build): Dendrite runs the k6 CLI itself. 100% test coverage |
| `pkg/penpot` | new: read-only `penpot_*` tools (files, pages, tokens, tokens as CSS, components, frames, one frame's layout, SVG export) over a host-neutral `Port` that the host implements on the Penpot RPC API. No host implements it in this repository, so it is tested against a local HTTP server, not against Penpot. 100% test coverage |
| `pkg/mcpserver` | the server core, its types and the host-neutral helpers (result and schema builders, `FilterTools`, the probe harness). The tool implementations (about 11,000 lines) stay in the Dendrite control repository: they import its Plane, RAG and environment packages, and the hub never imports the control repository |

## Build and test

```bash
go build ./... && go vet ./... && go test ./... -cover
go test -tags integration ./pkg/testhub   # starts the pinned @playwright/mcp through npx and opens a local page
```

The first headless browser launch can take longer than the stdio transport's default 30-second call timeout: hosts call the Playwright tools with a context that carries a longer deadline.

### Upgrading the pinned test servers

`testhub.UpgradeCheck(ctx, nil)` compares each pin in `pkg/testhub/manifest.go` with `npm view <package> version` and reports `latest` and `current` per package. To upgrade, change the version in `manifest.go` and run the integration test.

See [CHANGELOG.md](CHANGELOG.md) for what each release contains.

## Release references

A final version refers to its sibling projects by release tag, or by their `main` branch, never by `develop`, a
`rev` or a bare git dependency. `scripts/check-release-refs.sh` (job `release refs`, on every pull request and on
pushes to main) fails when a `Cargo.toml` git dependency has no `tag = "vX.Y.Z"` and is not on `branch = "main"`,
when it names a `rev` or another branch, when a workflow checks out a `develop` ref, or when a Markdown file links
to a `develop` branch. `scripts/tests/check-release-refs.test.sh` tests the guard with passing and failing fixtures.
