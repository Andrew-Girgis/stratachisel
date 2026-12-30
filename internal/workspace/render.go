package workspace

import (
	"embed"
	"fmt"
	"slices"
	"strings"
	"text/template"

	"github.com/Andrew-Girgis/stratachisel/internal/strata"
)

//go:embed templates/*.md
var templateFS embed.FS

var templates = template.Must(template.ParseFS(templateFS, "templates/*.md"))

var typeNames = map[string]string{
	strata.QuestionTypeEducational: "Analytical",
	strata.QuestionTypeVisual:      "Visual",
	strata.QuestionTypeAlgorithm:   "Algorithm",
	strata.QuestionTypeMLCoding:    "ML Coding",
	strata.QuestionTypeStatsCoding: "Stats Coding",
}

func renderRootAgents() string {
	return execute("root_agents.md", nil)
}

func renderProblemAgents(meta *ProblemMeta) string {
	return execute("problem_agents.md", struct {
		*ProblemMeta
		TypeName string
		Debug    bool
	}{meta, typeNames[meta.QuestionType], meta.Mode == strata.ModeDebug})
}

// execute renders an embedded template. The templates and their data types are
// fixed at build time, so a failure is a bug.
func execute(name string, data any) string {
	var b strings.Builder
	if err := templates.ExecuteTemplate(&b, name, data); err != nil {
		panic(err)
	}
	return strings.TrimSpace(b.String()) + "\n"
}

// renderProblem formats the question as Markdown. It leaves out the hints,
// solutions and walkthrough, which are spoilers.
func renderProblem(q *strata.Question, meta *ProblemMeta) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", meta.Title)

	access := "Premium"
	if q.IsFreemium {
		access = "Free"
	}
	for _, f := range []struct{ label, value string }{
		{"ID", fmt.Sprint(meta.QuestionID)},
		{"Type", typeNames[meta.QuestionType]},
		{"Difficulty", meta.Difficulty.String()},
		{"Language", meta.Language},
		{"Framework", meta.Framework},
		{"Mode", meta.Mode},
		{"Access", access},
	} {
		if f.value != "" {
			fmt.Fprintf(&b, "- **%s:** %s\n", f.label, f.value)
		}
	}

	fmt.Fprintf(&b, "\n## Problem\n\n%s\n", strings.TrimSpace(q.Question))
	if constraints := strings.TrimSpace(q.Constraints); constraints != "" {
		fmt.Fprintf(&b, "\n## Constraints\n\n%s\n", constraints)
	}
	if len(q.Datasets) > 0 {
		b.WriteString("\n## Datasets\n")
		for _, d := range q.Datasets {
			fmt.Fprintf(&b, "\n### %s\n\n| Column | Type |\n| --- | --- |\n", oneLine(d.Name))
			for _, c := range d.Columns {
				fmt.Fprintf(&b, "| %s | %s |\n", tableCell(c.Name), tableCell(c.Type))
			}
		}
	}
	if len(q.Tests) > 0 {
		b.WriteString("\n## Sample Tests\n")
		for _, t := range q.Tests {
			fmt.Fprintf(&b, "\n### Test %d\n\n", t.ID)
			if desc := strings.TrimSpace(t.Description); desc != "" {
				fmt.Fprintf(&b, "%s\n\n", desc)
			}
			fmt.Fprintf(&b, "Input:\n\n%s\nExpected output:\n\n%s", codeBlock(firstNonZero(t.NamedInput, t.Input)), codeBlock(t.Output))
		}
	}

	fmt.Fprintf(&b, "\n---\n\nWrite your solution in `%s`. Try it with `stratachisel run`, grade it with `stratachisel submit`, and if you're stuck, use `stratachisel hint`.\n", meta.SolutionFile)
	return b.String()
}

// renderStarter returns the initial content of the solution file.
func renderStarter(q *strata.Question, meta *ProblemMeta) string {
	header := []string{meta.Title, fmt.Sprintf("StrataScratch question %d", meta.QuestionID)}
	if strata.IsFunctionType(meta.QuestionType) {
		if code := q.StarterCode(meta.Framework); strings.TrimSpace(code) != "" {
			return strings.TrimRight(code, "\n") + "\n"
		}
		if q.FunctionName != "" {
			header = append(header, "Function: "+oneLine(q.FunctionName))
		}
		return comment("#", header)
	}

	tables := slices.Clone(q.Tables)
	if len(q.Datasets) > 0 {
		tables = nil
		for _, d := range q.Datasets {
			tables = append(tables, d.Name)
		}
	}
	if len(tables) > 0 {
		header = append(header, "Tables: "+oneLine(strings.Join(tables, ", ")))
	}
	switch meta.CodeType {
	case strata.CodeTypePython:
		return comment("#", header) + "\nimport pandas as pd\n"
	case strata.CodeTypePolars:
		return comment("#", header) + "\nimport polars as pl\n"
	case strata.CodeTypePySpark, strata.CodeTypeR:
		return comment("#", header)
	default:
		return comment("--", header)
	}
}

func comment(marker string, lines []string) string {
	var b strings.Builder
	for _, line := range lines {
		fmt.Fprintf(&b, "%s %s\n", marker, line)
	}
	return b.String()
}

// codeBlock fences s with more backticks than s contains in a row.
func codeBlock(s string) string {
	fence := "```"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	return fmt.Sprintf("%stext\n%s\n%s\n", fence, strings.Trim(s, "\n"), fence)
}

func tableCell(s string) string {
	return strings.ReplaceAll(oneLine(s), "|", `\|`)
}

// oneLine collapses whitespace, so that s cannot break out of a heading, table
// row or comment.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// normalized returns a copy of q whose text uses \n line endings; the API sends
// \r\n in some questions.
func normalized(q *strata.Question) *strata.Question {
	out := *q
	out.Question = unixLines(q.Question)
	out.Constraints = unixLines(q.Constraints)
	out.DefaultCode = normalizedCode(q.DefaultCode)
	out.BuggyCode = normalizedCode(q.BuggyCode)
	out.Hints = slices.Clone(q.Hints)
	for i, hint := range out.Hints {
		out.Hints[i] = unixLines(hint)
	}
	out.Tests = slices.Clone(q.Tests)
	for i := range out.Tests {
		t := &out.Tests[i]
		for _, field := range []*string{&t.Input, &t.NamedInput, &t.Output, &t.Description} {
			*field = unixLines(*field)
		}
	}
	return &out
}

func normalizedCode(code strata.StarterCode) strata.StarterCode {
	out := strata.StarterCode{Raw: unixLines(code.Raw)}
	if code.ByFramework != nil {
		out.ByFramework = make(map[string]string, len(code.ByFramework))
		for name, text := range code.ByFramework {
			out.ByFramework[name] = unixLines(text)
		}
	}
	return out
}

func unixLines(s string) string {
	return strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s)
}
