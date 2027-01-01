# stratachisel — The CLI & TUI for StrataScratch

> **Note:** `stratachisel` is an unofficial community project and is not affiliated with or endorsed by StrataScratch.

Browse, solve, run, and submit [StrataScratch](https://www.stratascratch.com/) SQL, Python, R, PySpark, Polars, and Algorithm interview questions directly from your terminal or Neovim (`$EDITOR`).

Powered by StrataScratch's Streamable HTTP MCP API with OAuth 2.1 + PKCE login — no scraping, no browser copy-pasting, and passing submissions sync straight to your StrataScratch solve history.

## Status

Early development: the full command line and the interactive interface work today.

## Requirements

- Go `1.27+` (or `mise` with [mise.toml](mise.toml))
- A StrataScratch account (Free or Premium)

## Install

```sh
go install github.com/Andrew-Girgis/stratachisel@latest
```

Or build from source:

```sh
go build -o bin/stratachisel .
```

## Usage

Authenticate with your StrataScratch account via OAuth 2.1 + PKCE:

```sh
./bin/stratachisel login
```

This starts a local loopback callback server on `127.0.0.1:43821` (falling back to an ephemeral port if busy), registers a dynamic OAuth client, opens your browser to authorize, and saves tokens to `~/.config/stratachisel/auth.json` (or `$XDG_CONFIG_HOME/stratachisel/auth.json`; override with `STRATACHISEL_CONFIG_DIR`). Pass `--no-browser` to print the URL instead of launching a browser.

Then start the interactive interface:

```sh
stratachisel                                  # or: stratachisel tui --type algorithm --difficulty easy --free
```

Browse and filter the catalog, press `Enter` to open a question and `e` to solve it in your editor. When you come back, `r` runs your solution, `s` submits it to your solve history, and `a` checks it without recording it. Press `?` for all keys.

Or do the same with commands:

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
| `tui` | Start the interactive interface. Filter with `--type`, `--difficulty`, `--company`, `--free`, `--premium`, `--mode` |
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

### Editors (Neovim, Vim, Helix, VS Code, Cursor, Zed)

`stratachisel` works with any editor via `default_editor`, `$VISUAL`, or `$EDITOR`, and automatically tailors how each problem opens:

- **Neovim / Vim:** opens `solution.<ext>` and `problem.md` side by side (`nvim -O`) so you read the prompt and schemas beside your code.
- **Helix:** opens side by side (`hx --vsplit`).
- **VS Code / Cursor / Windsurf / Zed (`zed` / `zeditor`):** opens the problem folder alongside `solution.<ext>` and `problem.md`.
- **Any other `$EDITOR`:** opens `solution.<ext>` directly in the problem folder.

Press `e` inside the TUI to suspend the TUI, edit in your editor, and return immediately on exit ready to press `r` (run) or `s` (submit).

### Local Workspace & Built-in Socratic AI Tutor

Every problem is saved persistently under `~/StrataScratch/<id>-<slug>/` with:

- `problem.md` — formatted prompt, constraints, and dataset schemas or sample tests (never spoilers)
- `solution.<ext>` — your local solution file (`.sql`, `.py`, or `.r`), preserved across updates
- `.stratachisel/problem.json` — metadata so `stratachisel run`, `submit`, and `hint` work with no arguments
- `AGENTS.md` and `CLAUDE.md` — Socratic coding-tutor instructions so if you open an AI coding agent inside your practice workspace, it coaches you one hint at a time instead of handing you the answer, and uses `--assistant` so it never pollutes your solve history

### Configuration

`~/.config/stratachisel/config.toml` is optional (uses `$XDG_CONFIG_HOME/stratachisel` if set, falls back to `~/Library/Application Support/stratachisel` on macOS if existing files live there, `%AppData%\stratachisel` on Windows, or `STRATACHISEL_CONFIG_DIR`):

| Key | Default | Environment override |
|---|---|---|
| `workspace_path` | `~/StrataScratch` | `STRATACHISEL_WORKSPACE` |
| `default_editor` | `$VISUAL`, `$EDITOR`, then a common editor | `STRATACHISEL_EDITOR` |
| `default_language` | `sql` | `STRATACHISEL_LANG` |
| `split_problem` | `true` | |

## FAQ

**Can I practice StrataScratch in the terminal or Neovim?**
Yes. Run `stratachisel` for the full-screen Bubble Tea TUI (filter by type, difficulty, company, or free/premium, open in Neovim or any `$EDITOR`, run tests, and view diffs) or use the scriptable CLI subcommands directly.

**How does `stratachisel` connect to StrataScratch?**
It uses StrataScratch's Streamable HTTP MCP API (`https://api.stratascratch.com/mcp`) with OAuth 2.1 + PKCE sign-in — no scraping or manual cookie copying.

**Do submissions count toward my StrataScratch solve history?**
Yes. `stratachisel submit` (and `s` in the TUI) submits with `written_by: "user"` so passing solutions sync to your account. Use `stratachisel submit --assistant` (or `a` in the TUI) to check code without recording it.

**Does it work on the Free plan?**
Yes. Free questions open and grade normally; premium-only questions are clearly marked `Locked` in the catalog.

## Development

Run the test suite:

```sh
go test -v ./...
```
