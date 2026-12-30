package cmd

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/spf13/cobra"
)

func (a *app) showCmd() *cobra.Command {
	var (
		flags  variantFlags
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "show [id]",
		Short: "Show a question, without hints or solutions",
		Long:  "Show a question, without hints or solutions. Inside a problem folder, the ID can be left out.",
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
			q, err := a.fetchQuestion(cmd.Context(), pr, false)
			if err != nil {
				return err
			}
			if asJSON {
				data, err := withoutSpoilers(q)
				if err != nil {
					return err
				}
				return printJSON(cmd.OutOrStdout(), data)
			}
			printQuestion(a.stdout(cmd), q, pr, len(args) == 0)
			return nil
		},
	}
	flags.registerType(cmd)
	flags.registerCode(cmd)
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}

// withoutSpoilers returns the question as received, with the number of hints in
// place of the hints.
func withoutSpoilers(q *strata.Question) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(q.Raw, &fields); err != nil {
		return nil, fmt.Errorf("decode question: %w", err)
	}
	for _, key := range []string{"hints", "solution", "solutions", "walkthrough"} {
		delete(fields, key)
	}
	fields["hints_available"] = json.RawMessage(strconv.Itoa(len(q.Hints)))
	return fields, nil
}

func printQuestion(p *render.Printer, q *strata.Question, pr *problem, inFolder bool) {
	p.Title(q, pr.variant())
	if pr.dir != "" {
		p.Line(render.Dim, "Local: "+pr.dir)
	}
	p.Blank()
	p.Question(q, pr.framework)

	var notes []string
	if len(q.Modes) > 1 {
		notes = append(notes, "Modes: "+strings.Join(q.Modes, ", ")+" (pick one with --mode)")
	}
	if n := len(q.Hints); n > 0 {
		notes = append(notes, fmt.Sprintf("Hints available: %d (run %s)", n, pr.commandFor("hint", inFolder)))
	}
	if pr.dir == "" && pr.qtype != strata.QuestionTypeTechnical {
		notes = append(notes, "Start it: "+pr.commandFor("open", false))
	}
	if len(notes) > 0 {
		p.Blank()
	}
	for _, note := range notes {
		p.Line(render.Dim, note)
	}
}
