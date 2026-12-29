# stratascratch-cli

A terminal CLI (and upcoming TUI) for browsing, solving, running, and checking [StrataScratch](https://www.stratascratch.com/) coding problems via StrataScratch's official MCP API.

## Requirements

- Go `1.27+` (or `mise` with [mise.toml](mise.toml))
- A StrataScratch account (Free or Premium)

## Build

```sh
go build -o bin/ss .
```

## Usage

Authenticate with your StrataScratch account via OAuth 2.1 + PKCE:

```sh
./bin/ss login
```

This starts a local loopback callback server on `127.0.0.1:43821` (falling back to an ephemeral port if busy), registers a dynamic OAuth client, opens your browser to authorize, and saves tokens to `~/.config/stratascratch-cli/auth.json` (override with `STRATASCRATCH_CONFIG_DIR`). Pass `--no-browser` to print the URL instead of launching a browser.

### Available Commands

| Command | Description |
|---|---|
| `ss login [--no-browser]` | Authenticate with StrataScratch via OAuth 2.1 + PKCE and run `whoami` |
| `ss logout` | Revoke tokens remotely and remove local credentials |
| `ss whoami [--json]` | Display the connected account and plan tier |
| `ss inspect-tools [--json]` | List all MCP tools and input schemas advertised by StrataScratch |
| `ss call <tool-name> [json-args]` | Invoke any StrataScratch MCP tool directly |

Global flag:

- `--endpoint <url>` — override the MCP endpoint (default `https://api.stratascratch.com/mcp`)

## Development

Run the test suite:

```sh
go test -v ./...
```
