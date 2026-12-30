package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/config"
	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/workspace"
	"github.com/spf13/cobra"
)

// shellAuto is the value of a --shell flag that is given without one.
const shellAuto = "auto"

const posixHook = `# Open a StrataScratch question and change to its folder: sc <id> [flags]
sc() {
  local file dir code
  file="$(mktemp)" || return
  ` + envCDFile + `="$file" command stratachisel open "$@"
  code=$?
  dir="$(cat "$file")"
  rm -f "$file"
  if [ -n "$dir" ]; then
    cd -- "$dir" || return
  fi
  return "$code"
}
`

const fishHook = `# Open a StrataScratch question and change to its folder: sc <id> [flags]
function sc --description 'Open a StrataScratch question and change to its folder'
    set -l file (mktemp); or return
    ` + envCDFile + `="$file" command stratachisel open $argv
    set -l code $status
    set -l dir (cat "$file")
    rm -f "$file"
    if test -n "$dir"
        cd "$dir"; or return
    end
    return $code
end
`

func (a *app) initCmd() *cobra.Command {
	var (
		force, writeConfig bool
		shell              string
	)
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create your workspace folder",
		Long: "Create your workspace folder, with instructions that make coding agents tutor you\n" +
			"instead of solving the questions.\n\n" +
			"With --shell, this only prints a shell function, sc, that opens a question and\n" +
			"changes to its folder. To load it, add this to your shell's startup file:\n\n" +
			"  eval \"$(stratachisel init --shell=bash)\"      # ~/.bashrc, or zsh and ~/.zshrc\n" +
			"  stratachisel init --shell=fish | source       # ~/.config/fish/config.fish",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("shell") {
				hook, err := shellHook(shell)
				if err != nil {
					return err
				}
				fmt.Fprint(cmd.OutOrStdout(), hook)
				return nil
			}

			_, root, err := workspaceConfig()
			if err != nil {
				return err
			}
			res, err := workspace.InitRoot(root, force)
			if err != nil {
				return err
			}
			p := a.stdout(cmd)
			p.Printf("Workspace: %s\n", res.Root)
			rows := [][]render.Cell{
				{render.Text("AGENTS.md"), statusCell(res.Agents)},
				{render.Text("CLAUDE.md"), statusCell(res.Claude)},
			}
			if writeConfig {
				path, status, err := writeDefaultConfig()
				if err != nil {
					return err
				}
				rows = append(rows, []render.Cell{render.Text(path), statusCell(status)})
			}
			p.Blank()
			p.Table([]render.Column{{Title: "FILE", Flex: true}, {Title: "STATUS"}}, rows)
			if !force && (res.Agents == workspace.Preserved || res.Claude == workspace.Preserved) {
				p.Blank()
				p.Line(render.Dim, "Replace AGENTS.md and CLAUDE.md with the current version: stratachisel init --force")
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&force, "force", false, "Overwrite the workspace's AGENTS.md and CLAUDE.md")
	f.BoolVar(&writeConfig, "write-config", false, "Also write a config.toml with the defaults, if there is none")
	f.StringVar(&shell, "shell", "", "Only print the sc shell function, for bash, zsh or fish (default: your $SHELL)")
	f.Lookup("shell").NoOptDefVal = shellAuto
	return cmd
}

func statusCell(status workspace.FileStatus) render.Cell {
	if status == workspace.Created {
		return render.Cell{Text: string(status), Style: render.Green}
	}
	return render.Cell{Text: string(status), Style: render.Yellow}
}

func writeDefaultConfig() (path string, status workspace.FileStatus, err error) {
	if path, err = config.ConfigPath(); err != nil {
		return "", "", err
	}
	if _, err := os.Lstat(path); err == nil {
		return path, workspace.Preserved, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", "", err
	}
	return path, workspace.Created, config.Save(path, config.Default())
}

func shellHook(shell string) (string, error) {
	if shell == shellAuto {
		shell = filepath.Base(os.Getenv("SHELL"))
	}
	switch strings.ToLower(shell) {
	case "bash", "zsh":
		return posixHook, nil
	case "fish":
		return fishHook, nil
	}
	return "", fmt.Errorf("no shell function for %q; use --shell=bash, --shell=zsh or --shell=fish", shell)
}
