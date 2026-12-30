package cmd

import (
	"fmt"
	"strconv"
	"time"

	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/spf13/cobra"
)

const sinceUsage = "Only activity since this ISO date or time, e.g. 2026-01-31"

// checkSince validates --since, which the server would only answer with an
// unspecific error.
func checkSince(since string) error {
	if since == "" {
		return nil
	}
	for _, layout := range []string{time.DateOnly, "2006-01-02T15:04", "2006-01-02T15:04:05", time.RFC3339} {
		if _, err := time.Parse(layout, since); err == nil {
			return nil
		}
	}
	return fmt.Errorf("invalid --since %q (want a date like 2026-01-31 or a time like 2026-01-31T09:00:00Z)", since)
}

func (a *app) progressCmd() *cobra.Command {
	var (
		since  string
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "progress",
		Short: "Summarize what you have solved",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkSince(since); err != nil {
				return err
			}
			var progress *strata.Progress
			err := a.withClient(func(client *strata.Client) (err error) {
				progress, err = client.GetMyProgress(cmd.Context(), since)
				return err
			})
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(cmd.OutOrStdout(), progress)
			}
			a.stdout(cmd).Progress(progress, since)
			return nil
		},
	}
	cmd.Flags().StringVar(&since, "since", "", sinceUsage)
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}

func (a *app) attemptsCmd() *cobra.Command {
	var (
		qtype, correct, since string
		id, limit, offset     int
		asJSON                bool
	)
	cmd := &cobra.Command{
		Use:   "attempts",
		Short: "List your past runs and submissions, latest first",
		Example: `  stratachisel attempts --correct true
  stratachisel attempts --id 2005 --since 2026-01-01`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkPage(limit, offset); err != nil {
				return err
			}
			if err := checkSince(since); err != nil {
				return err
			}
			if id < 0 || id == 0 && cmd.Flags().Changed("id") {
				return fmt.Errorf("invalid question ID %d", id)
			}
			cfg, root, err := workspaceConfig()
			if err != nil {
				return err
			}
			params := strata.GetMyAttemptsParams{QuestionID: id, Since: since, Limit: limit, Offset: offset}
			if id != 0 {
				pr, err := findProblem([]string{strconv.Itoa(id)}, variantFlags{qtype: qtype}, cfg, root)
				if err != nil {
					return err
				}
				params.QuestionType = pr.qtype
			} else if params.QuestionType, err = strata.NormalizeQuestionType(firstNonEmpty(qtype, strata.QuestionTypeEducational)); err != nil {
				return err
			}
			if correct != "" {
				value, err := strconv.ParseBool(correct)
				if err != nil {
					return fmt.Errorf("invalid --correct %q (want true or false)", correct)
				}
				params.IsCorrect = &value
			}

			var list *strata.AttemptList
			err = a.withClient(func(client *strata.Client) error {
				list, err = client.GetMyAttempts(cmd.Context(), params)
				return err
			})
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(cmd.OutOrStdout(), list)
			}

			p := a.stdout(cmd)
			p.Attempts(list, params)
			if len(list.Attempts) == limit { // the API does not say if there are more
				p.Blank()
				p.Line(render.Dim, "Next page: "+nextPage(cmd, offset+limit))
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVarP(&qtype, "type", "t", "", typeUsage+" (default analytical)")
	f.IntVar(&id, "id", 0, "Only attempts at this question")
	f.StringVar(&correct, "correct", "", "Only attempts that were correct (true) or wrong (false)")
	f.StringVar(&since, "since", "", sinceUsage)
	f.IntVarP(&limit, "limit", "n", 20, "Maximum number of results, up to 100")
	f.IntVar(&offset, "offset", 0, "Number of results to skip")
	f.BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}
