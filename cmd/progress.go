package cmd

import (
	"fmt"
	"strconv"
	"time"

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

// localTime formats a timestamp from the API in the local time zone.
func localTime(timestamp, layout string) string {
	if timestamp == "" {
		return missingValue
	}
	t, err := time.Parse(time.RFC3339, timestamp)
	if err != nil {
		return timestamp
	}
	return t.Local().Format(layout)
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
			a.stdout(cmd).progress(progress, since)
			return nil
		},
	}
	cmd.Flags().StringVar(&since, "since", "", sinceUsage)
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}

func (p *printer) progress(progress *strata.Progress, since string) {
	p.printf("%s · %s plan\n", p.paint(bold, oneLine(progress.User.Username)), oneLine(progress.User.Plan.Name))
	if since != "" {
		p.line(dim, "Activity since "+since)
	}
	p.blank()

	var rows [][]cell
	for _, c := range []struct {
		qtype    string
		progress strata.TypeProgress
	}{
		{strata.QuestionTypeEducational, progress.Educational},
		{strata.QuestionTypeAlgorithm, progress.Algorithm},
		{strata.QuestionTypeMLCoding, progress.MLCoding},
		{strata.QuestionTypeStatsCoding, progress.StatsCoding},
		{strata.QuestionTypeVisual, progress.Visual},
		{strata.QuestionTypeTechnical, progress.Technical},
	} {
		solved := cell{missingValue, dim} // concept questions are not graded
		if n := c.progress.QuestionsSolved; n != nil {
			solved = count(*n)
			if *n > 0 {
				solved.style = green
			}
		}
		rows = append(rows, []cell{
			{typeLabels[c.qtype], plain},
			solved,
			count(c.progress.QuestionsAttempted),
			// The API sends one or the other, depending on the type.
			count(c.progress.TotalAttempts + c.progress.TotalSubmissions),
			{localTime(c.progress.LastAttemptAt, "Jan 2, 2006"), plain},
		})
	}
	p.table([]column{
		{title: "CATEGORY"}, {title: "SOLVED", right: true}, {title: "ATTEMPTED", right: true},
		{title: "RUNS/SUBMISSIONS", right: true, extra: true}, {title: "LAST ACTIVITY", extra: true},
	}, rows)
}

func count(n int) cell {
	if n == 0 {
		return cell{"0", dim}
	}
	return cell{strconv.Itoa(n), plain}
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
			p.attempts(list, params)
			if len(list.Attempts) == limit { // the API does not say if there are more
				p.blank()
				p.line(dim, "Next page: "+nextPage(cmd, offset+limit))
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

func (p *printer) attempts(list *strata.AttemptList, params strata.GetMyAttemptsParams) {
	label := typeLabels[params.QuestionType]
	if len(list.Attempts) == 0 {
		p.printf("No %s attempts found.\n", label)
		return
	}
	p.line(bold, fmt.Sprintf("%s attempts (%d–%d)", label, params.Offset+1, params.Offset+len(list.Attempts)))
	p.blank()

	functionType := strata.IsFunctionType(params.QuestionType)
	var rows [][]cell
	for _, at := range list.Attempts {
		language := cell{missingValue, dim}
		if at.CodeType.Valid() {
			language = cell{at.CodeType.String(), plain}
		} else if functionType {
			language = cell{strata.CodeTypePython.String(), plain}
		}
		kind := "Run"
		if at.IsSolutionSubmission || functionType { // runs of functions are not stored
			kind = "Submit"
		}
		result := cell{missingValue, dim}
		if at.IsCorrect != nil {
			result = cell{"FAIL", red}
			if *at.IsCorrect {
				result = cell{"PASS", green}
			}
		}
		rows = append(rows, []cell{
			{localTime(at.Created, "Jan 2, 2006 15:04"), plain},
			{strconv.Itoa(at.QuestionID), plain},
			language, {kind, plain}, result,
			{firstNonEmpty(at.Source, missingValue), dim},
		})
	}
	p.table([]column{
		{title: "DATE"}, {title: "QUESTION", right: true}, {title: "LANGUAGE", extra: true},
		{title: "TYPE", extra: true}, {title: "RESULT"}, {title: "SOURCE", extra: true},
	}, rows)
}
