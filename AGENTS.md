# stratascratch-cli

Go CLI for StrataScratch powered by StrataScratch's official Streamable HTTP MCP API (`https://api.stratascratch.com/mcp`) with OAuth 2.1 + PKCE authentication.

## Layout

- `main.go` — entrypoint calling `cmd.Execute()`
- `cmd/` — Cobra commands (`root.go`, `auth.go`, `inspect.go`)
- `internal/auth/` — OAuth 2.1 discovery (RFC 9728 / RFC 8414), dynamic client registration (RFC 7591), PKCE loopback login, token auto-refresh, revocation, and `auth.json` store
- `internal/mcp/` — Streamable HTTP JSON-RPC 2.0 + SSE MCP client with session tracking and 401 refresh-and-retry
- `bin/ss` — compiled local binary (gitignored)

## Commands

```sh
go test -v ./...
go build -o bin/ss .
```

## Credentials & Auth

- Local tokens live in `~/.config/stratascratch-cli/auth.json` (or `$STRATASCRATCH_CONFIG_DIR/auth.json`) with `0600` permissions. Never commit or log tokens.
- Live calls to `check_solution` and `check_function_solution` accept `written_by: "user"` (recorded in solve history) vs. `"assistant"` (checked without recording).
- StrataScratch's MCP server currently negotiates protocol version `2025-03-26`.
