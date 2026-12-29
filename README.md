# stratachisel — The CLI & TUI for StrataScratch

Browse, solve, run, and submit [StrataScratch](https://www.stratascratch.com/) SQL, Python, R, PySpark, Polars, and Algorithm interview questions directly from your terminal or Neovim (`$EDITOR`).

Powered by StrataScratch's official Streamable HTTP MCP API with OAuth 2.1 + PKCE login — no scraping, no browser copy-pasting, and passing submissions sync straight to your StrataScratch solve history.

## Status

Early development: OAuth 2.1 authentication and live MCP client commands are working today. Problem-browsing CLI commands and an interactive Bubble Tea TUI are next.

## Requirements

- Go `1.27+` (or `mise` with [mise.toml](mise.toml))
- A StrataScratch account (Free or Premium)

## Build

```sh
go build -o bin/stratachisel .
```

## Usage

Authenticate with your StrataScratch account via OAuth 2.1 + PKCE:

```sh
./bin/stratachisel login
```

This starts a local loopback callback server on `127.0.0.1:43821` (falling back to an ephemeral port if busy), registers a dynamic OAuth client, opens your browser to authorize, and saves tokens to `~/.config/stratachisel/auth.json` (override with `STRATACHISEL_CONFIG_DIR`). Pass `--no-browser` to print the URL instead of launching a browser.

### Available Commands

| Command | Description |
|---|---|
| `stratachisel login [--no-browser]` | Authenticate with StrataScratch via OAuth 2.1 + PKCE and run `whoami` |
| `stratachisel logout` | Revoke tokens remotely and remove local credentials |
| `stratachisel whoami [--json]` | Display the connected account and plan tier |
| `stratachisel inspect-tools [--json]` | List all MCP tools and input schemas advertised by StrataScratch |
| `stratachisel call <tool-name> [json-args]` | Invoke any StrataScratch MCP tool directly |

Global flag:

- `--endpoint <url>` — override the MCP endpoint (default `https://api.stratascratch.com/mcp`)

## Development

Run the test suite:

```sh
go test -v ./...
```
