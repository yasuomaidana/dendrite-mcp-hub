# dendrite-mcp-hub Architecture

`dendrite-mcp-hub` (`github.com/yasuomaidana/dendrite-mcp-hub`) is a Go library with three jobs:

- an MCP server with a tool registry,
- a generic outbound MCP client (`pkg/mcpclient`, stdio and streamable HTTP), an HTTP server handler for the registry (`pkg/mcphttp`) and a bridge into JetBrains IDEs built on the client,
- a cross-language contract drift monitor.

It has no `main` package. Hosts (the `dendrite` CLI's `inter serve` command, IDE plugins) build a server, register tools and serve it.

## 1. MCP server: `pkg/mcpserver`

- **Protocol:** MCP `2024-11-05` over JSON-RPC 2.0. Methods: `initialize`, `notifications/initialized`, `ping`, `tools/list`, `tools/call`. Unknown methods return `-32601`, malformed JSON `-32700`, bad params `-32602`.
- **Registry:** `Server` keeps `map[name]Tool` and `map[name]ToolHandler` behind an `RWMutex`.
  - `RegisterTool(tool, handler)` replaces any existing entry, so hosts can override a default.
  - `ListTools` returns every registered tool (in map order).
  - `Handler(name)` lets hosts compose tools.
- **Calls:** `tools/call` decodes `CallToolParams{name, arguments}` and invokes the handler with the request context. A handler error becomes a `CallToolResult{isError: true}` with the message as text content. It is not a JSON-RPC error, so the client model sees why the tool failed.
- **Transport:** `ServeStdio(ctx, in, out)` reads one JSON message per line (scanner buffer up to 10 MB for large tool arguments) and writes one response per line. Notifications get no response. It stops on EOF or context cancellation.
- **Identity:** `ServerConfig{Name, Version}`, defaulting to `Dendrite MCP Hub` / `0.4.1`.

## 2. Generic MCP client: `pkg/mcpclient`

It speaks to any MCP server and knows nothing about JetBrains or any other one.

- **Transports** implement `Transport{Send, Notify, Close}`. `Send` waits for the response with the same id; `Notify` writes a notification and returns, because a server never answers one.
  - `HTTPTransport` posts JSON-RPC to a server's HTTP endpoint (default: the IDE's built-in `http://localhost:63342/api/mcp`).
  - `StdioTransport` runs an MCP server as a subprocess:
    - One reader goroutine routes each response to the call waiting for its id, so calls may overlap and answers may arrive in any order.
    - Requests of the server are answered (see below); other lines that are not responses (server notifications, log output on stdout) are skipped.
    - A call ends with its context, or after `DefaultCallTimeout` (30 s) when the context has no deadline, or when the child exits. The error quotes the last 4 KB of the child's stderr.
    - `Close` closes stdin, gives the child 2 s to leave, then kills it and always reaps it.
- **Client:**
  - `NewClient(transport, WithClientInfo, WithProtocolVersion)`.
  - `Connect` performs `initialize`, then sends `notifications/initialized` with `Notify` and records server info and capabilities. (Before DMCP-34 the notification went through `Send`, which waited for a reply a real server never sends, so the handshake hung.)
  - The client announces no capabilities. A request that the server sends is answered over stdio and streamable HTTP: `ping` with an empty result, any other method (`roots/list`, `sampling/createMessage`) with "method not found" (-32601). Without an answer a server may hold back the call it is working on (DMCP-46).
  - Also: `ListTools`, `CallTool(name, args)`, `Ping` (returns the round trip), `Disconnect`.
- **Verified** against a real stdio MCP server built on `pkg/mcpserver`, and live against `engram mcp --tools=agent` (23 `mem_*` tools listed, `mem_context` answered).

## 2b. Streamable HTTP: `pkg/mcphttp` and `StreamableHTTPTransport` (DMCP-37)

The official [go-sdk](https://github.com/modelcontextprotocol/go-sdk) carries the streamable-HTTP transport of the MCP specification (sessions through `Mcp-Session-Id`, JSON or SSE answers, stream resumption, DNS-rebinding protection). The hand-rolled stdio server and client stay as they are; the go-sdk is used for HTTP only (decision of DEN-433).

- **Server:** `mcphttp.Handler(srv, Options{JSONResponse})` returns an `http.Handler`. It builds a go-sdk server whose tools call the hub server's handlers, so every tool registered with `RegisterTool` is served over HTTP with the same behaviour as over stdio: a handler error becomes an `isError` result (`Tool error: ...`), image items travel as base64, and a schema root is always `{"type":"object"}`. Register every tool before calling `Handler`; tools added later are not served.
- **Client:** `mcpclient.NewStreamableHTTPTransport(endpoint, httpClient)` implements `Transport` on the go-sdk client connection. As with `StdioTransport`, one reader goroutine matches each response to its call by id, so calls may overlap; a call ends with its context or after `DefaultCallTimeout`. `Close` ends the session (the go-sdk sends the DELETE) and wakes waiting calls with `ErrTransportClosed`; it returns after 2 s at the latest, even while the server is busy with a call.
- **Tests:** the client and the server are tested against each other (both response modes), plus a lost session, timeouts, `Close` under a waiting call and a connection that dies.

## 2a. JetBrains bridge: `pkg/jetbrains`

`pkg/jetbrains` re-exports the client types from `pkg/mcpclient` (`NewClient` keeps the identity `dendrite-jetbrains-bridge`) and adds what is specific to the IDE:

- **Bridge:** typed wrappers over the IDE's tools:
  - `OpenFile(path, line, col)`
  - `GetFileProblems(path) → []Problem`
  - `SearchSymbol(query) → []Symbol`
  - `BuildProject → BuildResult`
  - `ExecuteRunConfiguration(name) → output`
  - `LintFiles(paths) → []Problem`

  Text content is parsed into the typed results. Empty or unstructured content falls back to the raw text rather than being invented. When the IDE is not running, calls fail with a connection error instead of returning placeholder diagnostics.
- **Provisioning:** `SetupJetBrainsToolset(SetupOptions)` writes:
  - the project and user MCP configs (`.ai/mcp/mcp.json`, `~/.ai/mcp/mcp.json`) registering the host binary as an MCP server,
  - `.idea/runConfigurations/*.xml`, named after the host's commands,
  - `.idea/tools/External_Tools.xml`.

  It reports what was created versus left untouched. `UpsertMCPServer` / `RemoveMCPServer` edit one server entry in an `mcp.json` without disturbing the others.

## 2c. Upstream proxy: `pkg/upstream` (DMCP-43)

`upstream.Register(ctx, srv, statusTool, entries...)` connects to external MCP servers and re-exports their tools on a hub server. `pkg/testhub` is built on it.

- **Entry:** `Entry{Name, Command, Args, PassEnv, URL, Problem, Disabled}`, with either a command (stdio) or a URL (streamable HTTP). Tools are listed as `<Name>_<tool>`. A tool the server already has is never replaced; the status names the skipped ones.
- **Failures:** `Register` never fails. The status tool gives one line per entry: `ok: N tools`, `disabled`, `unavailable: <why>` or `not answering: <why>` (silent, possibly busy). It pings connected upstreams, so one that stopped later is reported. Credentials and the query of a URL are left out of every message.
- **Hanging servers:** `Register` returns when its context ends. An entry that has not answered by then is stopped in the background, a stdio child with everything it started (`internal/proctree`), and `Close` waits until that is done.
- **Failures sent as text:** with `FailurePrefix` set, a text answer that starts with it becomes a tool error. The official Penpot server needs this: it reports a call without a connected browser tab as an ordinary answer.
- **Environment of a stdio child** (DMCP-47): `PassEnv` names the variables it gets. Nil passes the whole environment of the host, secrets included; an empty list passes nothing. It is an allow list of names, so an entry holds no secret and a new secret of the host is left out without a change. `NodeEnv()` is the list for servers that run through `npx` and `BunEnv()` for `bunx`; `testhub.PlaywrightChild` uses the one of its launcher, `OfficialPenpot()` the first. A proxy address on that list can contain a password.
- **Known problems** (DMCP-50): a host that already knows why an entry cannot work, such as a missing program, sets `Problem`. The entry is not started and its status line is that text.
- **Disabled entries** are never contacted or started. `OfficialPenpot()` is one: a host opts in by clearing `Disabled` (ADR 0001).
- **Limit:** an upstream that was down at the start, or that restarted and lost its session, is not reconnected; the host registers again. Register before calling `mcphttp.Handler`, which does not see tools added later.

## 2d. Launcher of the Playwright server: `pkg/testhub` (DMCP-50)

`PlaywrightOptions.Launcher` is the user's choice, `bun` or `npx`. A missing launcher becomes the child's `Problem`, never a switch to the other one. Without a choice it is Bun when `bunx` is on the PATH, otherwise npx.

- **`bunx` without `--bun`.** The server's program asks for Node.js in its first line, and Playwright supports Node.js, not Bun. Plain `bunx` follows that line when Node.js is on the PATH. Without Node.js, Bun runs the program itself, so a person who only has Bun needs nothing else. `--bun` would run it on Bun everywhere and gains little.
- **Measured** on 2026-12-26 (macOS, Bun 1.4.5, Node.js 26.13.1, `@playwright/mcp` 0.0.86, packages already downloaded, load average about 37, one run each). Every variant listed the same tools, opened a page and ended by itself:

| | Handshake | First page | Memory of launcher and server |
|---|---|---|---|
| `bunx`, server on Node.js | 0.3 s | 1.3 s | 119 MB |
| `bunx --bun` | 0.9 s | 1.2 s | 93 MB |
| `bunx`, no Node.js installed | 0.7 s | 1.3 s | 95 MB |
| `npx -y` | 2.4 s | 0.9 s | 287 MB (npm keeps running) |

- **Environment.** Bun reads the registry, proxy and certificate settings of `NodeEnv()`. `BunEnv()` adds only `BUN_INSTALL` and `BUN_INSTALL_CACHE_DIR`. `BUN_CONFIG_TOKEN` and `BUN_CONFIG_REGISTRY` stay out, because they hold or can hold a credential; a private registry goes into `npm_config_registry` or `~/.bunfig.toml`.
- **`.env` files.** Bun loads them from the working directory into programs it runs, but not when it stands in for `node`, which is the case here. The integration test starts each launcher in a directory whose `.env` holds a Playwright setting and checks that the server did not read it.

## 3. Contract drift monitor: `pkg/polyglot/contract`

Detects interface drift between a canonical schema and the data models that implement it in each language.

1. **Canonical schemas:** `ScanSchemas(dirs)` parses Protobuf messages, JSON Schema objects and OpenAPI component schemas into `ContractSchema{name, fields: [{name, type, required}]}`.
2. **Code models:** `ScanCodeModels({lang: dir})` parses Go structs (JSON tags), Rust serde structs (`rename`), TypeScript interfaces and Python Pydantic models into the same shape.
3. **Normalization:** `NormalizeType` maps language types onto a shared vocabulary (`string`, `int32`, `int64`, `float32`, `float64`, `bool`, `bytes`, `array`, `map`), unwrapping `Option<…>`/optional markers into an `optional` flag. Field names are compared after applying serialization renames.
4. **Comparison:** `CompareSchemas` / `CompareAll` produce `DriftViolation`s: `FIELD_MISSING`, `TYPE_MISMATCH`, `SERIALIZATION_TAG_MISMATCH` and `OPTIONALITY_MISMATCH`, each with the file and language. They are collected in a `DriftReport`.
5. **IDE notification:** `NotifyIDE(report)` opens each violating file at the offending declaration through the JetBrains bridge.

## 3b. Penpot tools: `pkg/penpot` (DMCP-2)

An agent reads a design without a browser (decision: [ADR 0001](adr/0001-penpot-mcp-deployment.md), point 2). The package has no Penpot client: the host implements `Port` over the Penpot RPC API and calls `penpot.Register(srv, port, Options{MaxBytes, Timeout, Secrets})`.

| Tool | Arguments (optional ones in brackets) | Answer |
|---|---|---|
| `penpot_files` | `[query, offset]` | the design files |
| `penpot_pages` | `file_id [query, offset]` | the pages of a file |
| `penpot_tokens` | `file_id [query, offset]` | the design tokens |
| `penpot_tokens_css` | `file_id` | the tokens as CSS custom properties |
| `penpot_components` | `file_id [query, offset]` | the components, each with all its variants |
| `penpot_frames` | `file_id [page_id, query, offset]` | the frames (boards), without layers |
| `penpot_frame` | `file_id, page_id, frame_id [depth]` | the layout specification of one frame |
| `penpot_export_svg` | `file_id, page_id, frame_id` | the frame as SVG |

- **Types:** file, page, token, component, frame and link mean the same as in the control repository's Penpot design types (`docs/specs/penpot/README.md` there). The host resolves token precedence.
- **Size:** an answer is compact and at most `MaxBytes` (32 KiB). A list stops there and gives `next_offset`; a frame loses its deepest layers first and counts them in `omitted_layers`; CSS and SVG are of no use in parts, so they are refused with advice.
- **Failures** are tool errors, never protocol errors, so the hub keeps serving. A nil port or `ErrNotConfigured`, `ErrUnreachable` (also any network error or timeout), `ErrNotFound` and `ErrNeedsSession` each say what to do next. Texts in `Options.Secrets` are removed from every error; the host passes its access token there.
- **Tokens to CSS** (`penpot.CSS`): `color.brand` becomes `--color-brand`, `{color.base}` becomes `var(--color-base)`, arithmetic becomes `calc()`, bare lengths get `px` and rotations `deg`, and each field of a composite token gets its own property. The output is sorted. A token without a faithful CSS form (no value, unknown reference, unsupported expression, a value that would leave its declaration, a property name that is already taken) is listed in a comment with the reason.

- **SVG export:** Penpot's exporter (2.18.3) passes its caller's `auth-token` cookie on, or the same value as a bearer token, and the backend accepts an access token only as `Authorization: Token`. A host that has just an access token therefore answers `ErrNeedsSession`. `TestLiveExportNeedsASession` proves it and fails when a newer Penpot changes it.

## 4. Design constraints

- Standard library only for the protocol core. No global state, so several servers can coexist in one process.
- Tool handlers are supplied by the host. The hub never imports the host's packages, which keeps the module dependency one-way (host → hub).
- Upstream MCP services (Penpot, Plane, disassembler bridges) can be reached with `pkg/mcpclient`, and `pkg/upstream` re-exports their tools through the registry. Engram is not an upstream: `dendrite soma install engram` registers `engram mcp --tools=agent` directly with Claude Code and Antigravity (DEN-427), which avoids one Engram subprocess per `inter serve` process.

## 5. Consumers and siblings

- **dendrite-control** registers its tool catalog on `mcpserver.Server`, including tools backed by **dendrite-core-rs**, **dendrite-rag-rs** and **dendrite-git-rs** through its sidecar client. It also uses `pkg/jetbrains` for the `bridge` CLI commands and IDE setup.
- IDE plugins and agent CLIs reach the hub through the MCP configs written by `SetupJetBrainsToolset`.

See [RESPONSIBILITIES.md](RESPONSIBILITIES.md) for the ownership boundary, the tool-family map and the ticket map.
