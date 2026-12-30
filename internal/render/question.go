package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/strata"
)

// TypeLabels are the names of the question types as shown on the site.
var TypeLabels = map[string]string{
	strata.QuestionTypeEducational: "Analytical",
	strata.QuestionTypeAlgorithm:   "Algorithm",
	strata.QuestionTypeMLCoding:    "ML Coding",
	strata.QuestionTypeStatsCoding: "Stats Coding",
	strata.QuestionTypeVisual:      "Visual",
	strata.QuestionTypeTechnical:   "Concept",
}

// Variant is the version of a question that is shown. Framework and Mode are for
// ML and Stats Coding only.
type Variant struct {
	QuestionType    string
	CodeType        strata.CodeType
	Framework, Mode string
}

// Title prints the title of a question and a line of facts about it.
func (p *Printer) Title(q *strata.Question, v Variant) {
	p.Line(Bold, OneLine(q.DisplayTitle()))
	p.Printf("%s\n", p.Facts(q, v))
}

// Facts returns a line of facts about a question.
func (p *Printer) Facts(q *strata.Question, v Variant) string {
	d := Difficulty(q.Difficulty)
	facts := []string{fmt.Sprintf("#%d", q.ID), p.Paint(d.Style, d.Text), TypeLabels[v.QuestionType]}
	if v.QuestionType != strata.QuestionTypeTechnical {
		facts = append(facts, VariantLabel(v.CodeType, v.Framework, firstNonEmpty(q.Mode, v.Mode)))
	}
	if q.IsFreemium {
		facts = append(facts, "Free")
	} else {
		facts = append(facts, "Premium")
	}
	return strings.Join(facts, " · ")
}

// VariantLabel describes a language and, if they are set, a framework and mode.
func VariantLabel(ct strata.CodeType, framework, mode string) string {
	label := ct.String()
	if framework != "" {
		label += " (" + framework + ")"
	}
	if mode != "" {
		label += ", " + mode + " mode"
	}
	return label
}

// Question prints the body of a question: everything but its title, its hints and
// its solutions, which are spoilers.
func (p *Printer) Question(q *strata.Question, framework string) {
	p.Markdown(q.Question)
	if strings.TrimSpace(q.Constraints) != "" {
		p.Heading("Constraints")
		p.Markdown(q.Constraints)
	}

	if len(q.Datasets) > 0 {
		p.Heading("Datasets")
		for i, d := range q.Datasets {
			if i > 0 {
				p.Blank()
			}
			p.Line(Cyan, OneLine(d.Name))
			var rows [][]Cell
			for _, c := range d.Columns {
				rows = append(rows, []Cell{{c.Name, Plain}, {c.Type, Dim}})
			}
			p.Table([]Column{{Title: "COLUMN", Flex: true}, {Title: "TYPE", Flex: true}}, rows)
		}
	}
	if len(q.SupportedLanguages) > 0 {
		p.Heading("Languages")
		for _, line := range Wrap(strings.Join(q.SupportedLanguages, ", "), p.proseWidth()) {
			p.Printf("%s\n", Printable(line))
		}
	}

	if q.FunctionName != "" {
		p.Heading("Function")
		p.Line(Cyan, signature(q, framework))
	}
	if len(q.Tests) > 0 {
		p.Heading("Sample tests")
		for i, t := range q.Tests {
			if i > 0 {
				p.Blank()
			}
			p.Line(Bold, fmt.Sprintf("Test %d", t.ID))
			if t.Description != "" {
				p.Markdown(t.Description)
			}
			p.Field("Input", firstNonEmpty(t.NamedInput, t.Input))
			p.Field("Output", t.Output)
		}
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

// Solution prints the author's solution and walkthrough, without the title of the
// question. switchHint says how to
// pick another language.
func (p *Printer) Solution(q *strata.Question, v Variant, switchHint string) {
	shown := false

	byLanguage := variants(q.Solutions)
	languages := slices.Sorted(maps.Keys(byLanguage))
	if len(byLanguage) > 0 {
		shown = true
		language := v.CodeType.String()
		code, ok := byLanguage[language]
		if !ok {
			code, ok = byLanguage[""]
		}
		if ok {
			p.Heading("Solution")
			p.Code(code)
		} else {
			p.Blank()
			p.Printf("The author has no %s solution.\n", language)
		}
		others := slices.DeleteFunc(languages, func(name string) bool { return name == language || name == "" })
		if len(others) > 0 {
			p.Blank()
			p.Line(Dim, "Other languages ("+switchHint+"): "+strings.Join(others, ", "))
		}
	}

	for _, part := range []struct {
		title string
		raw   json.RawMessage
		prose bool
	}{
		{"Solution", q.Solution, v.QuestionType == strata.QuestionTypeTechnical},
		{"Walkthrough", q.Walkthrough, true},
	} {
		texts := variants(part.raw)
		if text, ok := texts[v.Framework]; ok {
			texts = map[string]string{v.Framework: text}
		} else if text, ok := texts[v.CodeType.String()]; ok {
			texts = map[string]string{v.CodeType.String(): text}
		}
		for _, key := range slices.Sorted(maps.Keys(texts)) {
			shown = true
			title := part.title
			if key != "" {
				title += " (" + key + ")"
			}
			p.Heading(title)
			if part.prose {
				p.Markdown(texts[key])
			} else {
				p.Code(texts[key])
			}
		}
	}
	if !shown {
		p.Blank()
		p.Printf("StrataScratch has no solution for this question.\n")
	}
}

// Code prints source code unwrapped and unindented, so that it can be copied.
func (p *Printer) Code(text string) {
	for line := range strings.SplitSeq(strings.Trim(Printable(text), "\n"), "\n") {
		p.Line(Cyan, line)
	}
}
