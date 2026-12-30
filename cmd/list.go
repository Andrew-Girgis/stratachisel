package cmd

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/Andrew-Girgis/stratachisel/internal/workspace"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const maxPageSize = 100 // enforced by the server

// checkPage validates --limit and --offset.
func checkPage(limit, offset int) error {
	if limit < 1 || limit > maxPageSize {
		return fmt.Errorf("--limit must be between 1 and %d", maxPageSize)
	}
	if offset < 0 {
		return errors.New("--offset must not be negative")
	}
	return nil
}

func (a *app) listCmd() *cobra.Command {
	var (
		qtype, difficulty, company, mode string
		companyID, limit, offset         int
		free, premium, asJSON            bool
	)
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "Browse and filter the question catalog",
		Example: `  stratachisel list --difficulty easy --free
  stratachisel list --type algorithm --company google
  stratachisel list --type stats_coding --mode debug --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkPage(limit, offset); err != nil {
				return err
			}
			if free && premium {
				return errors.New("--free and --premium exclude each other")
			}
			if companyID < 0 {
				return fmt.Errorf("invalid company ID %d", companyID)
			}
			params := strata.ListQuestionsParams{
				CompanyID:   companyID,
				CompanyName: company,
				Limit:       limit,
				Offset:      offset,
				Mode:        mode,
			}
			var err error
			if params.QuestionType, err = strata.NormalizeQuestionType(qtype); err != nil {
				return err
			}
			if difficulty != "" {
				if params.Difficulty, err = strata.ParseDifficulty(difficulty); err != nil {
					return err
				}
			}
			if err := checkMode(mode, params.QuestionType); err != nil {
				return err
			}
			if free || premium {
				params.IsFreemium = &free
			}

			var list *strata.QuestionList
			err = a.withClient(func(client *strata.Client) error {
				list, err = client.ListQuestions(cmd.Context(), params)
				return err
			})
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(cmd.OutOrStdout(), list)
			}

			_, root, err := workspaceConfig()
			if err != nil {
				return err
			}
			local, err := workspace.ListLocal(root)
			if err != nil {
				return err
			}
			next := ""
			if end := offset + len(list.Questions); len(list.Questions) > 0 && end < list.Count {
				next = nextPage(cmd, end)
			}
			printQuestionList(a.stdout(cmd), list, params, local, next)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVarP(&qtype, "type", "t", "analytical", typeUsage)
	f.StringVarP(&difficulty, "difficulty", "d", "", "easy, medium, or hard (or 1, 2, 3)")
	f.StringVarP(&company, "company", "c", "", "Only questions of companies whose name contains this")
	f.IntVar(&companyID, "company-id", 0, "Only questions of this company (see `stratachisel companies`)")
	f.BoolVar(&free, "free", false, "Only free questions")
	f.BoolVar(&premium, "premium", false, "Only premium questions")
	f.StringVar(&mode, "mode", "", modeUsage)
	f.IntVarP(&limit, "limit", "n", 20, "Maximum number of results, up to 100")
	f.IntVar(&offset, "offset", 0, "Number of results to skip")
	f.BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}

func printQuestionList(p *render.Printer, list *strata.QuestionList, params strata.ListQuestionsParams, local map[int]string, next string) {
	label := render.TypeLabels[params.QuestionType]
	if len(list.Questions) == 0 {
		if list.Count > 0 {
			p.Printf("No %s questions after the first %d.\n", label, list.Count)
		} else {
			p.Printf("No %s questions match.\n", label)
		}
		return
	}
	p.Line(render.Bold, fmt.Sprintf("%s questions (%d–%d of %d)", label, params.Offset+1, params.Offset+len(list.Questions), list.Count))
	p.Blank()

	var rows [][]render.Cell
	for _, q := range list.Questions {
		badge := render.Cell{}
		if _, ok := local[q.ID]; ok {
			badge = render.Cell{Text: "●", Style: render.Cyan}
		}
		rows = append(rows, []render.Cell{render.Text(strconv.Itoa(q.ID)), render.Difficulty(q.Difficulty), render.Access(q), badge, render.Text(q.DisplayTitle())})
	}
	p.Table([]render.Column{{Title: "ID", Right: true}, {Title: "DIFF"}, {Title: "ACCESS", Extra: true}, {Title: "LOCAL", Extra: true}, {Title: "TITLE", Flex: true}}, rows)

	p.Blank()
	if next != "" {
		p.Line(render.Dim, "Next page: "+next)
	}
	verb := "open"
	if params.QuestionType == strata.QuestionTypeTechnical {
		verb = "show" // there is no code to write
	}
	suffix := ""
	if params.QuestionType != strata.QuestionTypeEducational {
		suffix = " --type " + typeFlagName(params.QuestionType)
	}
	p.Line(render.Dim, fmt.Sprintf("Start one: stratachisel %s <id>%s", verb, suffix))
}

// nextPage returns the command line that was given, with another offset.
func nextPage(cmd *cobra.Command, offset int) string {
	parts := []string{cmd.CommandPath()}
	cmd.Flags().Visit(func(f *pflag.Flag) {
		switch {
		case f.Name == "offset":
		case f.Value.Type() == "bool":
			parts = append(parts, "--"+f.Name+map[string]string{"false": "=false"}[f.Value.String()])
		default:
			parts = append(parts, "--"+f.Name, shellQuote(f.Value.String()))
		}
	})
	return strings.Join(append(parts, "--offset", strconv.Itoa(offset)), " ")
}

func shellQuote(s string) string {
	safe := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:+,@", r)
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !safe(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (a *app) companiesCmd() *cobra.Command {
	var (
		limit  int
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "companies [query]",
		Short: "Find companies to filter questions by",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkPage(limit, 0); err != nil {
				return err
			}
			query := strings.TrimSpace(strings.Join(args, " "))
			var list *strata.CompanyList
			err := a.withClient(func(client *strata.Client) (err error) {
				list, err = client.FindCompanies(cmd.Context(), query, limit)
				return err
			})
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(cmd.OutOrStdout(), list)
			}

			p := a.stdout(cmd)
			if len(list.Companies) == 0 {
				p.Printf("No companies match %q.\n", query)
				return nil
			}
			var rows [][]render.Cell
			for _, c := range list.Companies {
				rows = append(rows, []render.Cell{render.Text(strconv.Itoa(c.ID)), render.Text(c.Name)})
			}
			p.Table([]render.Column{{Title: "ID", Right: true}, {Title: "COMPANY", Flex: true}}, rows)
			p.Blank()
			if len(list.Companies) == limit && limit < maxPageSize {
				p.Line(render.Dim, fmt.Sprintf("Only the first %d are shown; see more with --limit", limit))
			}
			p.Line(render.Dim, "Filter with: stratachisel list --company-id <id>")
			return nil
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 20, "Maximum number of results, up to 100")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}
