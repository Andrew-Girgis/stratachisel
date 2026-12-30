package cmd

import (
	"errors"
	"fmt"

	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/spf13/cobra"
)

const sourceHelp = "Without an argument, the solution in the current problem folder is used. With an ID,\n" +
	"it is the solution in that question's folder. With a file, it is that file, and the\n" +
	"question is the one whose folder it is in, or --id."

func (a *app) runCmd() *cobra.Command {
	var (
		flags           variantFlags
		id, testID      int
		input           string
		showAll, asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "run [id|file]",
		Short: "Run your solution without grading it",
		Long: "Run your solution without grading it.\n\n" + sourceHelp + "\n\n" +
			"StrataScratch lists runs of analytical questions in your attempt history.",
		Example: `  stratachisel run
  stratachisel run 2005
  stratachisel run 10395 --test-id 2
  stratachisel run scratch.sql --id 2005`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			hasTestID, hasInput := cmd.Flags().Changed("test-id"), cmd.Flags().Changed("input")
			if hasTestID && hasInput {
				return errors.New("--test-id and --input exclude each other")
			}
			if hasInput && input == "" {
				return errors.New("--input must not be empty")
			}
			src, err := findSource(args, id, flags)
			if err != nil {
				return err
			}

			if !strata.IsFunctionType(src.qtype) {
				if hasTestID || hasInput {
					return fmt.Errorf("--test-id and --input are only for algorithm, ml_coding and stats_coding questions, not %s", typeFlagName(src.qtype))
				}
				var res *strata.RunCodeResult
				err = a.withClient(func(client *strata.Client) error {
					res, err = client.RunCode(cmd.Context(), src.id, src.code, src.codeType)
					return err
				})
				if err != nil {
					return err
				}
				if asJSON {
					return printJSON(cmd.OutOrStdout(), res.Raw)
				}
				maxRows := maxResultRows
				if showAll {
					maxRows = 0
				}
				a.stdout(cmd).runResult(res, maxRows)
				return nil
			}

			params := strata.RunFunctionTestsParams{
				QuestionID:   src.id,
				QuestionType: src.qtype,
				Code:         src.code,
				TestInput:    input,
				Framework:    src.framework,
				Mode:         src.mode,
			}
			tests := src.tests()
			title := "Custom input"
			if !hasInput {
				if !hasTestID {
					if len(tests) == 0 {
						return fmt.Errorf("no sample tests are known for question %d; give --test-id or --input", src.id)
					}
					testID = tests[0].ID
				}
				params.TestID = &testID
				title = fmt.Sprintf("Test %d", testID)
			}
			var res *strata.FunctionTestResult
			err = a.withClient(func(client *strata.Client) error {
				res, err = client.RunFunctionTests(cmd.Context(), params)
				return err
			})
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(cmd.OutOrStdout(), res.Raw)
			}
			namedInput := ""
			for _, t := range tests {
				if params.TestID != nil && t.ID == testID {
					namedInput = t.NamedInput
				}
			}
			a.stdout(cmd).testResult(res, title, namedInput)
			return nil
		},
	}
	flags.registerType(cmd)
	flags.registerCode(cmd)
	f := cmd.Flags()
	f.IntVar(&id, "id", 0, "Question ID, for a file outside of its problem folder")
	f.IntVar(&testID, "test-id", 0, "Function questions: sample test to run (default: the first)")
	f.StringVar(&input, "input", "", "Function questions: your own test input, written like the sample inputs")
	f.BoolVar(&showAll, "all", false, fmt.Sprintf("Show all result rows, not only the first %d", maxResultRows))
	f.BoolVar(&asJSON, "json", false, "Print StrataScratch's JSON response")
	return cmd
}

func (p *printer) runResult(res *strata.RunCodeResult, maxRows int) {
	if res.Error != "" {
		p.printf("%s after %s\n\n", p.paint(failStyle, "ERROR"), duration(res.ExecutionTime))
	} else {
		p.printf("%s in %s\n\n", p.paint(passStyle, "Ran"), duration(res.ExecutionTime))
	}
	p.execution(&res.Execution, maxRows, "see them with --all or --json")
}

func (a *app) submitCmd() *cobra.Command {
	var (
		flags             variantFlags
		id                int
		assistant, asJSON bool
	)
	cmd := &cobra.Command{
		Use:     "submit [id|file]",
		Aliases: []string{"check"},
		Short:   "Grade your solution and record it in your solve history",
		Long: "Grade your solution and record it in your StrataScratch solve history.\n\n" + sourceHelp + "\n\n" +
			"Coding agents must pass --assistant, which grades the code without recording it.\n" +
			"The exit code is 0 for wrong solutions too; scripts can read is_correct from --json.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			src, err := findSource(args, id, flags)
			if err != nil {
				return err
			}
			writtenBy := strata.WrittenByUser
			if assistant {
				writtenBy = strata.WrittenByAssistant
			}
			title := fmt.Sprintf("Question %d", src.id)
			if src.meta != nil {
				title = fmt.Sprintf("%s (#%d)", oneLine(src.meta.Title), src.id)
			}

			if !strata.IsFunctionType(src.qtype) {
				var res *strata.CheckSolutionResult
				err = a.withClient(func(client *strata.Client) error {
					res, err = client.CheckSolution(cmd.Context(), strata.CheckSolutionParams{
						QuestionID: src.id, Code: src.code, CodeType: src.codeType, WrittenBy: writtenBy,
					})
					return err
				})
				if err != nil {
					return err
				}
				if asJSON {
					return printJSON(cmd.OutOrStdout(), res.Raw)
				}
				a.stdout(cmd).checkResult(res, title, writtenBy)
				return nil
			}

			var res *strata.CheckFunctionResult
			err = a.withClient(func(client *strata.Client) error {
				res, err = client.CheckFunctionSolution(cmd.Context(), strata.CheckFunctionSolutionParams{
					QuestionID: src.id, QuestionType: src.qtype, Code: src.code, WrittenBy: writtenBy,
					Framework: src.framework, Mode: src.mode,
				})
				return err
			})
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(cmd.OutOrStdout(), res.Raw)
			}
			a.stdout(cmd).functionCheckResult(res, src.tests(), title, writtenBy)
			return nil
		},
	}
	flags.registerType(cmd)
	flags.registerCode(cmd)
	f := cmd.Flags()
	f.IntVar(&id, "id", 0, "Question ID, for a file outside of its problem folder")
	f.BoolVar(&assistant, "assistant", false, "The code is not (only) the user's: grade it without recording it")
	f.BoolVar(&asJSON, "json", false, "Print StrataScratch's JSON response")
	return cmd
}
