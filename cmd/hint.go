package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/strata"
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
				return fmt.Errorf("there is no hint %d; question %d has %s", level, pr.id, plural(total, "hint"))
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
					p.blank()
				}
				p.line(bold, fmt.Sprintf("Hint %d of %d", n, total))
				p.blank()
				p.markdown(hints[n-1])
			}
			if last < total {
				next := fmt.Sprintf("Next: %s --level %d", pr.commandFor("hint", len(args) == 0), last+1)
				if last+1 == total {
					next += " (often the complete solution)"
				}
				p.blank()
				p.line(dim, next)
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
			a.stdout(cmd).solution(q, pr)
			return nil
		},
	}
	flags.registerType(cmd)
	flags.registerCode(cmd)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Show the solution without asking")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print StrataScratch's JSON response")
	return cmd
}

// variants reads a solution or walkthrough, which the API sends as a string or
// as an object keyed by language or framework. A plain string has the key "".
// Empty and null entries are left out.
func variants(raw json.RawMessage) map[string]string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	entries := map[string]json.RawMessage{}
	if json.Unmarshal(raw, &entries) != nil {
		entries = map[string]json.RawMessage{"": raw}
	}
	found := map[string]string{}
	for key, value := range entries {
		var text string
		if json.Unmarshal(value, &text) != nil {
			text = string(value) // not a form we know, but better shown than hidden
		}
		if strings.TrimSpace(text) != "" {
			found[key] = text
		}
	}
	return found
}

func (p *printer) solution(q *strata.Question, pr *problem) {
	p.titleLines(q, pr)
	shown := false

	byLanguage := variants(q.Solutions)
	languages := slices.Sorted(maps.Keys(byLanguage))
	if len(byLanguage) > 0 {
		shown = true
		language := pr.codeType.String()
		code, ok := byLanguage[language]
		if !ok {
			code, ok = byLanguage[""]
		}
		if ok {
			p.heading("Solution")
			p.code(code)
		} else {
			p.blank()
			p.printf("The author has no %s solution.\n", language)
		}
		others := slices.DeleteFunc(languages, func(name string) bool { return name == language || name == "" })
		if len(others) > 0 {
			p.blank()
			p.line(dim, "Other languages (--lang): "+strings.Join(others, ", "))
		}
	}

	for _, part := range []struct {
		title string
		raw   json.RawMessage
		prose bool
	}{
		{"Solution", q.Solution, pr.qtype == strata.QuestionTypeTechnical},
		{"Walkthrough", q.Walkthrough, true},
	} {
		texts := variants(part.raw)
		if text, ok := texts[pr.framework]; ok {
			texts = map[string]string{pr.framework: text}
		} else if text, ok := texts[pr.codeType.String()]; ok {
			texts = map[string]string{pr.codeType.String(): text}
		}
		for _, key := range slices.Sorted(maps.Keys(texts)) {
			shown = true
			title := part.title
			if key != "" {
				title += " (" + key + ")"
			}
			p.heading(title)
			if part.prose {
				p.markdown(texts[key])
			} else {
				p.code(texts[key])
			}
		}
	}
	if !shown {
		p.blank()
		p.printf("StrataScratch has no solution for this question.\n")
	}
}

// code prints source code unwrapped and unindented, so that it can be copied.
func (p *printer) code(text string) {
	for line := range strings.SplitSeq(strings.Trim(printable(text), "\n"), "\n") {
		p.line(cyan, line)
	}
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
			p.printf("%s %s to %s starter code\n", p.paint(passStyle, "Reset"), path, variantLabel(pr.codeType, pr.framework, firstNonEmpty(q.Mode, pr.mode)))
			return nil
		},
	}
	flags.registerCode(cmd)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Replace the solution without asking")
	return cmd
}
