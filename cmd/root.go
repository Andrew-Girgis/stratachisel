// Package cmd implements the stratachisel command line.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Andrew-Girgis/stratachisel/internal/auth"
	"github.com/Andrew-Girgis/stratachisel/internal/config"
	"github.com/Andrew-Girgis/stratachisel/internal/editor"
	"github.com/Andrew-Girgis/stratachisel/internal/mcp"
	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/Andrew-Girgis/stratachisel/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
)

// closeTimeout bounds how long a finished command waits to end its MCP session.
const closeTimeout = 3 * time.Second

// app holds what the commands need from the outside world, so that tests can
// replace it.
type app struct {
	endpoint string

	// newCaller connects to StrataScratch. If the result has a Close method, it
	// is called when the command is done with it.
	newCaller  func(a *app) (strata.ToolCaller, error)
	openEditor func(editor.CommandSpec, editor.OpenTarget) error
	// terminal describes the terminal behind a stream. ok is false if the stream
	// is not a terminal; width is 0 if it is not known.
	terminal func(stream any) (width int, ok bool)
	// startTUI shows the interactive interface until the user quits.
	startTUI func(context.Context, tea.Model) error
}

func newApp() *app {
	return &app{
		endpoint:   auth.DefaultMCPURL,
		newCaller:  func(a *app) (strata.ToolCaller, error) { return a.newMCPClient() },
		openEditor: editor.Open,
		terminal:   terminalOf,
		startTUI:   startTUI,
	}
}

// Execute runs the command line given by os.Args. The caller prints the error.
func Execute() error {
	return friendlyError(newApp().rootCmd().ExecuteContext(context.Background()))
}

func (a *app) rootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "stratachisel",
		Short: "Practice StrataScratch problems from your terminal and editor",
		Long: "StrataChisel is an unofficial community CLI & TUI for browsing, solving, running, and checking StrataScratch coding problems via StrataScratch's MCP API.\n\n" +
			"Without a command, it starts the interactive interface (see `stratachisel tui --help`).",
		// Execute's caller prints the error, and a failed request is no reason to
		// print the usage.
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.interactive(cmd) {
				return cmd.Help()
			}
			return a.runTUI(cmd, tui.FilterState{})
		},
	}
	root.PersistentFlags().StringVar(&a.endpoint, "endpoint", auth.DefaultMCPURL, "StrataScratch MCP endpoint URL")
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return fmt.Errorf("%w\nSee `%s --help`", err, cmd.CommandPath())
	})

	const practice, account, setup = "practice", "account", "setup"
	root.AddGroup(
		&cobra.Group{ID: practice, Title: "Practice:"},
		&cobra.Group{ID: account, Title: "Account:"},
		&cobra.Group{ID: setup, Title: "Setup and debugging:"},
	)
	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
		}
		root.AddCommand(cmds...)
	}
	add(practice, a.tuiCmd(), a.listCmd(), a.companiesCmd(), a.showCmd(), a.openCmd(), a.runCmd(), a.submitCmd(),
		a.hintCmd(), a.solutionCmd(), a.resetCmd())
	add(account, a.progressCmd(), a.attemptsCmd(), a.loginCmd(), a.logoutCmd(), a.whoamiCmd())
	add(setup, a.initCmd(), a.doctorCmd(), a.inspectToolsCmd(), a.callCmd())
	return root
}

func (a *app) newAuthManager() (*auth.Manager, error) {
	store, err := auth.DefaultStore()
	if err != nil {
		return nil, err
	}
	mgr := auth.NewManager(store)
	mgr.MCPURL = a.endpoint
	return mgr, nil
}

func (a *app) newMCPClient() (*mcp.Client, error) {
	mgr, err := a.newAuthManager()
	if err != nil {
		return nil, err
	}
	return mcp.NewClient(a.endpoint, mgr), nil
}

// withCaller connects to StrataScratch for the duration of fn.
func (a *app) withCaller(fn func(strata.ToolCaller) error) error {
	caller, err := a.newCaller(a)
	if err != nil {
		return err
	}
	if c, ok := caller.(interface{ Close(context.Context) error }); ok {
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
			defer cancel()
			_ = c.Close(ctx) // the server drops abandoned sessions by itself
		}()
	}
	return fn(caller)
}

func (a *app) withClient(fn func(*strata.Client) error) error {
	return a.withCaller(func(caller strata.ToolCaller) error { return fn(strata.NewClient(caller)) })
}

// workspaceConfig returns the configuration and the workspace folder it names.
func workspaceConfig() (cfg config.Config, root string, err error) {
	if cfg, err = config.Load(); err != nil {
		return cfg, "", err
	}
	root, err = cfg.Workspace()
	return cfg, root, err
}

// friendlyError replaces errors that have a well-known remedy with one that says
// what to do.
func friendlyError(err error) error {
	var upgrade *strata.UpgradeRequiredError
	switch {
	case errors.As(err, &upgrade):
		return fmt.Errorf("this needs a StrataScratch upgrade\n%w\n\nFind questions you can open with: stratachisel list --free", upgrade)
	case errors.Is(err, auth.ErrNotLoggedIn):
		return auth.ErrNotLoggedIn
	case errors.Is(err, mcp.ErrUnauthorized):
		return fmt.Errorf("StrataScratch did not accept your saved login; run `stratachisel login` again\n%w", err)
	}
	return err
}

// stdout and stderr return printers for a command's streams.
func (a *app) stdout(cmd *cobra.Command) *render.Printer { return a.printer(cmd.OutOrStdout()) }
func (a *app) stderr(cmd *cobra.Command) *render.Printer { return a.printer(cmd.ErrOrStderr()) }

func (a *app) printer(w io.Writer) *render.Printer {
	width, tty := a.terminal(w)
	return &render.Printer{
		W:     w,
		Width: width,
		Color: tty && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb",
	}
}
