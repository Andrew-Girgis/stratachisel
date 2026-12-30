package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/workspace"
	"github.com/spf13/cobra"
)

type hintJSON struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
}

func (a *app) hintCmd() *cobra.Command {
	var (
		flags            variantFlags
		level            int
		all, yes, asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "hint [id]",
		Short: "Reveal one of a question's hints",
		Long: "Reveal one of a question's hints. Only algorithm, ml_coding and stats_coding questions\n" +
			"have them. The last hint often contains the complete solution, so it needs --yes.",
		Example: `  stratachisel hint
  stratachisel hint --level 2
  stratachisel hint 10395 --type algorithm`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all && cmd.Flags().Changed("level") {
				return errors.New("--all and --level exclude each other")
			}
			cfg, root, err := workspaceConfig()
			if err != nil {
				return err
			}
			pr, err := findProblem(args, flags, cfg, root)
			if err != nil {
				return err
			}
			var hints []string
			if pr.meta != nil {
				hints = pr.meta.Hints
			} else {
				q, err := a.fetchQuestion(cmd.Context(), pr, false)
				if err != nil {
					return err
				}
				hints = q.Hints
			}

			total := len(hints)
			if total == 0 {
				return fmt.Errorf("StrataScratch has no hints for question %d", pr.id)
			}
			if level < 1 || level > total {
				return fmt.Errorf("there is no hint %d; question %d has %s", level, pr.id, render.Plural(total, "hint"))
			}
			first, last := level, level
			if all {
				first, last = 1, total
			}
			if all || last == total && total > 1 {
				err := a.confirm(cmd, yes,
					"The last hint often contains the complete solution. Show it?",
					"the last hint often contains the complete solution")
				if err != nil {
					return err
				}
			}

			if asJSON {
				out := struct {
					QuestionID int        `json:"question_id"`
					Total      int        `json:"total"`
					Hints      []hintJSON `json:"hints"`
				}{QuestionID: pr.id, Total: total}
				for n := first; n <= last; n++ {
					out.Hints = append(out.Hints, hintJSON{n, hints[n-1]})
				}
				return printJSON(cmd.OutOrStdout(), out)
			}
			p := a.stdout(cmd)
			for n := first; n <= last; n++ {
				if n > first {
					p.Blank()
				}
				p.Line(render.Bold, fmt.Sprintf("Hint %d of %d", n, total))
				p.Blank()
				p.Markdown(hints[n-1])
			}
			if last < total {
				next := fmt.Sprintf("Next: %s --level %d", pr.commandFor("hint", len(args) == 0), last+1)
				if last+1 == total {
					next += " (often the complete solution)"
				}
				p.Blank()
				p.Line(render.Dim, next)
			}
			return nil
		},
	}
	flags.registerType(cmd)
	f := cmd.Flags()
	f.IntVarP(&level, "level", "l", 1, "Which hint to show, starting at 1")
	f.BoolVar(&all, "all", false, "Show all hints (needs --yes)")
	f.BoolVarP(&yes, "yes", "y", false, "Show the last hint without asking")
	f.BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}

func (a *app) solutionCmd() *cobra.Command {
	var (
		flags       variantFlags
		yes, asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "solution [id]",
		Short: "Reveal the author's solution and walkthrough",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, root, err := workspaceConfig()
			if err != nil {
				return err
			}
			pr, err := findProblem(args, flags, cfg, root)
			if err != nil {
				return err
			}
			err = a.confirm(cmd, yes,
				fmt.Sprintf("Show the complete solution of question %d?", pr.id),
				"this shows the complete solution")
			if err != nil {
				return err
			}
			q, err := a.fetchQuestion(cmd.Context(), pr, true)
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(cmd.OutOrStdout(), q.Raw)
			}
			p := a.stdout(cmd)
			p.Title(q, pr.variant())
			p.Solution(q, pr.variant(), "--lang")
			return nil
		},
	}
	flags.registerType(cmd)
	flags.registerCode(cmd)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Show the solution without asking")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print StrataScratch's JSON response")
	return cmd
}

func (a *app) resetCmd() *cobra.Command {
	var (
		flags variantFlags
		yes   bool
	)
	cmd := &cobra.Command{
		Use:   "reset [id]",
		Short: "Replace your solution with fresh starter code",
		Long:  "Replace your solution with fresh starter code. The code you have written is lost.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, root, err := workspaceConfig()
			if err != nil {
				return err
			}
			pr, err := findProblem(args, flags, cfg, root)
			if err != nil {
				return err
			}
			if pr.meta == nil {
				return fmt.Errorf("question %d has no local folder to reset; create one with `%s`", pr.id, pr.commandFor("open", false))
			}

			name := strings.TrimSuffix(pr.meta.SolutionFile, filepath.Ext(pr.meta.SolutionFile)) + pr.codeType.Extension()
			path := filepath.Join(pr.dir, name)
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				err := a.confirm(cmd, yes,
					fmt.Sprintf("Replace %s with starter code? Your code in it will be lost.", path),
					fmt.Sprintf("this replaces your code in %s", path))
				if err != nil {
					return err
				}
			}
			q, err := a.fetchQuestion(cmd.Context(), pr, false)
			if err != nil {
				return err
			}
			if err := checkLanguage(q, pr.codeType); err != nil {
				return err
			}
			path, err = workspace.ResetSolution(pr.dir, q, workspace.ScaffoldOptions{
				CodeType:     pr.codeType,
				QuestionType: pr.qtype,
				Framework:    pr.framework,
			})
			if err != nil {
				return err
			}
			p := a.stdout(cmd)
			p.Printf("%s %s to %s starter code\n", p.Paint(render.PassStyle, "Reset"), path, render.VariantLabel(pr.codeType, pr.framework, firstNonEmpty(q.Mode, pr.mode)))
			return nil
		},
	}
	flags.registerCode(cmd)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Replace the solution without asking")
	return cmd
}
