package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/editor"
	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/Andrew-Girgis/stratachisel/internal/workspace"
	"github.com/spf13/cobra"
)

// envCDFile names a file that open writes the problem folder to, which lets the
// shell function printed by `init --shell` change to it.
const envCDFile = "STRATACHISEL_CD_FILE"

func (a *app) openCmd() *cobra.Command {
	var (
		flags                            variantFlags
		editorCommand                    string
		noEditor, noSplit, force, asJSON bool
	)
	cmd := &cobra.Command{
		Use:     "open <id>",
		Aliases: []string{"edit"},
		Short:   "Create a local folder for a question and open it in your editor",
		Long: "Create a local folder for a question and open it in your editor. If the folder\n" +
			"exists, your solution in it is kept, and so are its language and type unless\n" +
			"you give others.",
		Example: `  stratachisel open 2005
  stratachisel open 2005 --lang python --editor "code --wait"
  stratachisel open 10395 --type algorithm --no-editor`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, root, err := workspaceConfig()
			if err != nil {
				return err
			}
			pr, err := findProblem(args, flags, cfg, root)
			if err != nil {
				return err
			}
			q, err := a.fetchQuestion(cmd.Context(), pr, false)
			if err != nil {
				return err
			}
			if err := checkLanguage(q, pr.codeType); err != nil {
				return err
			}

			res, err := workspace.Scaffold(root, q, workspace.ScaffoldOptions{
				CodeType:     pr.codeType,
				QuestionType: pr.qtype,
				Framework:    pr.framework,
				Force:        force,
			})
			if err != nil {
				return err
			}
			stderr := a.stderr(cmd)
			if res.VariantChanged {
				printVariantWarning(stderr, res, pr)
			}
			if path := os.Getenv(envCDFile); path != "" {
				if err := os.WriteFile(path, []byte(res.ProblemDir), 0o600); err != nil {
					return fmt.Errorf("write %s: %w", envCDFile, err)
				}
			}

			if asJSON {
				return printJSON(cmd.OutOrStdout(), struct {
					QuestionID     int                  `json:"question_id"`
					Language       string               `json:"language"`
					ProblemDir     string               `json:"problem_dir"`
					ProblemPath    string               `json:"problem_path"`
					SolutionPath   string               `json:"solution_path"`
					SolutionStatus workspace.FileStatus `json:"solution_status"`
					VariantChanged bool                 `json:"variant_changed"`
				}{q.ID, res.Meta.Language, res.ProblemDir, res.ProblemPath, res.SolutionPath, res.Solution, res.VariantChanged})
			}

			printScaffolded(stderr, q, pr, res)
			if noEditor {
				return nil
			}
			spec, err := editor.Resolve(editorCommand, cfg)
			if err != nil {
				return err
			}
			return a.openEditor(spec, editor.OpenTarget{
				ProblemDir:     res.ProblemDir,
				SolutionPath:   res.SolutionPath,
				ProblemDocPath: res.ProblemPath,
				SplitProblem:   cfg.SplitProblem && !noSplit,
			})
		},
	}
	flags.registerType(cmd)
	flags.registerCode(cmd)
	f := cmd.Flags()
	f.StringVarP(&editorCommand, "editor", "e", "", "Editor command to use instead of the configured one")
	f.BoolVar(&noEditor, "no-editor", false, "Only create the folder")
	f.BoolVar(&noSplit, "no-split", false, "Do not open problem.md beside the solution")
	f.BoolVar(&force, "force", false, "Overwrite the solution, AGENTS.md and CLAUDE.md in the question's folder")
	f.BoolVar(&asJSON, "json", false, "Print JSON and do not open an editor")
	cmd.MarkFlagsMutuallyExclusive("editor", "no-editor")
	return cmd
}

// checkLanguage reports an error if the question names its languages and ct is
// not one of them.
func checkLanguage(q *strata.Question, ct strata.CodeType) error {
	if q.Supports(ct) {
		return nil
	}
	return fmt.Errorf("question %d is not available in %s; pick one with --lang: %s", q.ID, ct, strings.Join(q.SupportedLanguages, ", "))
}

func printVariantWarning(p *render.Printer, res *workspace.ScaffoldResult, pr *problem) {
	meta := res.Meta
	started := ""
	if pr.meta != nil {
		started = " for " + render.VariantLabel(pr.meta.CodeType, pr.meta.Framework, pr.meta.Mode)
	}
	p.Printf("%s %s was started%s and has been kept as it is, but the folder is now set to %s.\n",
		p.Paint(render.Yellow, "Warning:"), meta.SolutionFile, started, render.VariantLabel(meta.CodeType, meta.Framework, meta.Mode))
	p.Printf("For fresh starter code, which replaces it, run: stratachisel reset %d\n\n", meta.QuestionID)
}

func printScaffolded(p *render.Printer, q *strata.Question, pr *problem, res *workspace.ScaffoldResult) {
	p.Title(q, pr.variant())
	p.Blank()
	p.Printf("%s\n", res.ProblemDir)
	p.Printf("  %s\n", filepath.Base(res.ProblemPath))
	statusStyle := render.Green
	if res.Solution != workspace.Created {
		statusStyle = render.Yellow
	}
	p.Printf("  %s (%s)\n", filepath.Base(res.SolutionPath), p.Paint(statusStyle, string(res.Solution)))
}
