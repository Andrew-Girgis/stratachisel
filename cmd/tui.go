package cmd

import (
	"context"
	"errors"
	"os"

	"github.com/Andrew-Girgis/stratachisel/internal/auth"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/Andrew-Girgis/stratachisel/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
)

func (a *app) tuiCmd() *cobra.Command {
	var (
		qtype, difficulty string
		free, premium     bool
		filter            tui.FilterState
	)
	cmd := &cobra.Command{
		Use:   "tui",
		Short: "Browse and solve questions interactively",
		Long: "Browse and solve questions interactively. This is also what stratachisel does without\n" +
			"a command. The flags set the filters to start with; press ? inside for the keys.",
		Example: `  stratachisel tui --difficulty easy --free
  stratachisel tui --type algorithm --company google`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var err error
			if filter.QuestionType, err = strata.NormalizeQuestionType(qtype); err != nil {
				return err
			}
			if difficulty != "" {
				if filter.Difficulty, err = strata.ParseDifficulty(difficulty); err != nil {
					return err
				}
			}
			if err := checkMode(filter.Mode, filter.QuestionType); err != nil {
				return err
			}
			switch {
			case free && premium:
				return errors.New("--free and --premium exclude each other")
			case free:
				filter.Access = tui.AccessFree
			case premium:
				filter.Access = tui.AccessPremium
			}
			if !a.interactive(cmd) {
				return errors.New("the interactive interface needs a terminal; see `stratachisel --help` for the other commands")
			}
			return a.runTUI(cmd, filter)
		},
	}
	f := cmd.Flags()
	f.StringVarP(&qtype, "type", "t", "analytical", typeUsage)
	f.StringVarP(&difficulty, "difficulty", "d", "", "easy, medium, or hard (or 1, 2, 3)")
	f.StringVarP(&filter.Company, "company", "c", "", "Only questions of companies whose name contains this")
	f.BoolVar(&free, "free", false, "Only free questions")
	f.BoolVar(&premium, "premium", false, "Only premium questions")
	f.StringVar(&filter.Mode, "mode", "", modeUsage)
	return cmd
}

// interactive reports whether there is a user at a terminal.
func (a *app) interactive(cmd *cobra.Command) bool {
	_, in := a.terminal(cmd.InOrStdin())
	_, out := a.terminal(cmd.OutOrStdout())
	return in && out
}

func (a *app) runTUI(cmd *cobra.Command, filter tui.FilterState) error {
	// Problems that the user has to solve outside of the interface are reported
	// before it takes over the terminal.
	store, err := auth.DefaultStore()
	if err != nil {
		return err
	}
	if _, err := store.Load(); errors.Is(err, os.ErrNotExist) {
		return auth.ErrNotLoggedIn
	} else if err != nil {
		return err
	}
	cfg, root, err := workspaceConfig()
	if err != nil {
		return err
	}
	if _, err := defaultCodeType(cfg); err != nil {
		return err
	}
	return a.withClient(func(client *strata.Client) error {
		return a.startTUI(cmd.Context(), tui.New(tui.Dependencies{
			Client:        client,
			Config:        cfg,
			WorkspaceRoot: root,
			InitialFilter: filter,
		}))
	})
}

func startTUI(ctx context.Context, model tea.Model) error {
	_, err := tea.NewProgram(model, tea.WithContext(ctx), tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}
