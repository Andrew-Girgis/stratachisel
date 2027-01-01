# stratachisel

Unofficial community Go CLI and Bubble Tea TUI for StrataScratch powered by StrataScratch's Streamable HTTP MCP API (`https://api.stratascratch.com/mcp`) with OAuth 2.1 + PKCE authentication.

## Layout

- `main.go` — entrypoint calling `cmd.Execute()`; the only place that prints errors
- `cmd/` — Cobra commands, built by methods of `app` (`root.go`), which holds the dependencies that tests replace
  - `problem.go` — resolves IDs, files, flags and the current folder to a question
  - `tui.go` — the `tui` command, which also runs without a subcommand; `terminal_*.go` — terminal detection
  - `commands_test.go` — runs commands against a fake `strata.ToolCaller`
- `internal/tui/` — Bubble Tea v1 interface: `model.go` (update loop, status, footer), `catalog.go`, `workspace_view.go`, `overlays.go`, `commands.go` (background work), `styles.go`
  - API calls go through `Model.start`, never directly in `Update`. Results of superseded operations are dropped by ID
  - `tui_test.go` runs the model against a fake `strata.ToolCaller`; every key press also checks that the screen fits the terminal
- `internal/render/` — formatting shared by the commands and the TUI (questions, results, diffs, tables, Markdown)
- `internal/noquery/` — stops Bubble Tea's `init` from querying the terminal in every command; see its package comment before moving it
- `internal/auth/` — OAuth 2.1 discovery (RFC 9728 / RFC 8414), dynamic client registration (RFC 7591), PKCE loopback login, token auto-refresh, revocation, and `auth.json` store
- `internal/mcp/` — Streamable HTTP JSON-RPC 2.0 + SSE MCP client with session tracking and 401 refresh-and-retry; safe for concurrent calls
- `internal/strata/` — typed client for StrataScratch's MCP tools
- `internal/config/`, `internal/workspace/`, `internal/editor/` — `config.toml`, local problem folders, editor launching
- `bin/stratachisel` — compiled local binary (gitignored)

## Commands

```sh
go test -race -v ./...
go build -o bin/stratachisel .
```

Run tests on both Linux and macOS when touching paths, terminal handling, editors, or OS-specific behavior (GitHub Actions runs `go test -race -v ./...` on `ubuntu-latest` and `macos-latest`).

## Credentials & Auth

- Local tokens live in `~/.config/stratachisel/auth.json` (respecting `$XDG_CONFIG_HOME`, falling back to `~/Library/Application Support/stratachisel` on macOS if existing files live there, or `$STRATACHISEL_CONFIG_DIR/auth.json`) with `0600` permissions. Never commit or log tokens.
- Live calls to `check_solution` and `check_function_solution` accept `written_by: "user"` (recorded in solve history) vs. `"assistant"` (checked without recording).
- `run_code` is always recorded in the user's attempt history, so don't call it (or `submit` without `--assistant`) against the live server when testing.
- In `results_diff`, `missing_author_rows_ids` are the user's extra rows and `missing_user_rows_ids` are the expected rows they lack.
- StrataScratch's MCP server currently negotiates protocol version `2025-03-26`.
