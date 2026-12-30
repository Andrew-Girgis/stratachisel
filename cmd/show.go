package cmd

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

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
			a.stdout(cmd).question(q, pr, len(args) == 0)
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

// titleLines prints the title of a question and a line of facts about it.
func (p *printer) titleLines(q *strata.Question, pr *problem) {
	p.line(bold, oneLine(q.DisplayTitle()))
	d := p.difficulty(q.Difficulty)
	facts := []string{fmt.Sprintf("#%d", q.ID), p.paint(d.style, d.text), typeLabels[pr.qtype]}
	if pr.qtype != strata.QuestionTypeTechnical {
		facts = append(facts, variantLabel(pr.codeType, pr.framework, firstNonEmpty(q.Mode, pr.mode)))
	}
	if q.IsFreemium {
		facts = append(facts, "Free")
	} else {
		facts = append(facts, "Premium")
	}
	p.printf("%s\n", strings.Join(facts, " · "))
}

func variantLabel(ct strata.CodeType, framework, mode string) string {
	label := ct.String()
	if framework != "" {
		label += " (" + framework + ")"
	}
	if mode != "" {
		label += ", " + mode + " mode"
	}
	return label
}

func (p *printer) question(q *strata.Question, pr *problem, inFolder bool) {
	p.titleLines(q, pr)
	if pr.dir != "" {
		p.printf("%s\n", p.paint(dim, "Local: "+pr.dir))
	}
	p.blank()
	p.markdown(q.Question)
	if strings.TrimSpace(q.Constraints) != "" {
		p.heading("Constraints")
		p.markdown(q.Constraints)
	}

	if len(q.Datasets) > 0 {
		p.heading("Datasets")
		for i, d := range q.Datasets {
			if i > 0 {
				p.blank()
			}
			p.line(cyan, oneLine(d.Name))
			var rows [][]cell
			for _, c := range d.Columns {
				rows = append(rows, []cell{{c.Name, plain}, {c.Type, dim}})
			}
			p.table([]column{{title: "COLUMN", flex: true}, {title: "TYPE", flex: true}}, rows)
		}
	}
	if len(q.SupportedLanguages) > 0 {
		p.heading("Languages")
		for _, line := range wrap(strings.Join(q.SupportedLanguages, ", "), p.proseWidth()) {
			p.printf("%s\n", printable(line))
		}
	}

	if q.FunctionName != "" {
		p.heading("Function")
		p.line(cyan, signature(q, pr.framework))
	}
	if len(q.Tests) > 0 {
		p.heading("Sample tests")
		for i, t := range q.Tests {
			if i > 0 {
				p.blank()
			}
			p.line(bold, fmt.Sprintf("Test %d", t.ID))
			if t.Description != "" {
				p.markdown(t.Description)
			}
			p.field("Input", firstNonEmpty(t.NamedInput, t.Input))
			p.field("Output", t.Output)
		}
	}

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
		p.blank()
	}
	for _, note := range notes {
		p.line(dim, note)
	}
}

// signature returns the first line of the function to write, as the starter code
// has it.
func signature(q *strata.Question, framework string) string {
	name := regexp.QuoteMeta(q.FunctionName)
	def := regexp.MustCompile(`(?m)^[ \t]*(def\s+` + name + `\s*\([^)]*\)[^:\n]*):`)
	if m := def.FindStringSubmatch(q.StarterCode(framework)); m != nil {
		return strings.Join(strings.Fields(m[1]), " ")
	}
	return fmt.Sprintf("def %s(%s)", q.FunctionName, strings.Join(q.ParameterNames, ", "))
}
