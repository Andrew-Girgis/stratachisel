# stratachisel — The CLI & TUI for StrataScratch

Browse, solve, run, and submit [StrataScratch](https://www.stratascratch.com/) SQL, Python, R, PySpark, Polars, and Algorithm interview questions directly from your terminal or Neovim (`$EDITOR`).

Powered by StrataScratch's official Streamable HTTP MCP API with OAuth 2.1 + PKCE login — no scraping, no browser copy-pasting, and passing submissions sync straight to your StrataScratch solve history.

## Status

Early development: the full command line works today. An interactive Bubble Tea TUI is next.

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

Then pick a question and solve it in your editor:

```sh
stratachisel init                             # create ~/StrataScratch
stratachisel list --difficulty easy --free    # find a question
stratachisel open 2005                        # create its folder and open $EDITOR
cd ~/StrataScratch/2005-share-of-active-users
stratachisel run                              # try your solution
stratachisel submit                           # grade it and record it in your solve history
```

### Practice

| Command | Description |
|---|---|
| `list` | Browse the catalog. Filter with `--type`, `--difficulty`, `--company`, `--company-id`, `--free`, `--premium`, `--mode`; page with `--limit`, `--offset` |
| `companies [query]` | Find company IDs to filter by |
| `show [id]` | Show a question, never its hints or solutions |
| `open <id>` (`edit`) | Create a local folder for a question and open it in your editor. Your existing solution is kept unless you pass `--force` |
| `run [id\|file]` | Run your solution without grading it. Function questions take `--test-id` or `--input` |
| `submit [id\|file]` (`check`) | Grade your solution. It is recorded in your solve history unless you pass `--assistant` |
| `hint [id]` | Reveal one hint (`--level N`). The last one often contains the solution, so it needs `--yes` |
| `solution [id]` | Reveal the author's solution and walkthrough (needs `--yes`) |
| `reset [id]` | Replace your solution with fresh starter code (needs `--yes`) |

Inside a question's folder, the ID, type and language can be left out. Elsewhere, questions that are not analytical and have no local folder yet need `--type` (`algorithm`, `ml_coding`, `stats_coding`, `concept` or `visual`). StrataScratch's API cannot run or check `concept` and `visual` questions.

`run` on an analytical question appears in your StrataScratch attempt history; runs of function questions are not stored.

### Account

| Command | Description |
|---|---|
| `progress` | Summarize what you have solved, optionally `--since` a date |
| `attempts` | List past runs and submissions. Filter with `--type`, `--id`, `--correct`, `--since` |
| `login [--no-browser]` | Authenticate with StrataScratch via OAuth 2.1 + PKCE |
| `logout` | Revoke tokens remotely and remove local credentials |
| `whoami` | Display the connected account and plan tier |

### Setup and debugging

| Command | Description |
|---|---|
| `init` | Create the workspace and its tutor instructions for coding agents. `--write-config` also writes a default `config.toml` |
| `doctor` | Check the configuration, workspace, login, connection and editor |
| `inspect-tools` | List all MCP tools and input schemas advertised by StrataScratch |
| `call <tool-name> [json-args]` | Invoke any StrataScratch MCP tool directly |

Most commands take `--json`. `--endpoint <url>` overrides the MCP endpoint (default `https://api.stratascratch.com/mcp`). Colors turn off when output is not a terminal or `NO_COLOR` is set.

### Changing to the folder of a question

A program cannot change the folder of your shell, so `init --shell` prints a shell function, `sc`, that runs `open` and then does it:

```sh
eval "$(stratachisel init --shell=bash)"    # in ~/.bashrc, or --shell=zsh in ~/.zshrc
stratachisel init --shell=fish | source     # in ~/.config/fish/config.fish
```

It works through `STRATACHISEL_CD_FILE`: if that is set, `open` writes the path of the question's folder to the file it names.

### Configuration

`~/.config/stratachisel/config.toml` is optional:

| Key | Default | Environment override |
|---|---|---|
| `workspace_path` | `~/StrataScratch` | `STRATACHISEL_WORKSPACE` |
| `default_editor` | `$VISUAL`, `$EDITOR`, then a common editor | `STRATACHISEL_EDITOR` |
| `default_language` | `sql` | `STRATACHISEL_LANG` |
| `split_problem` | `true` | |

## Development

Run the test suite:

```sh
go test -v ./...
```
