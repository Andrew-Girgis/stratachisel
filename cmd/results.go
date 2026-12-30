package cmd

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Andrew-Girgis/stratachisel/internal/strata"
)

const maxResultRows = 50

// execution prints what running code on an analytical question gave. maxRows
// limits the rows shown, unless it is 0; more says how to see the rest.
func (p *printer) execution(e *strata.Execution, maxRows int, more string) {
	if e == nil {
		return
	}
	if e.CapturedOutput != "" {
		p.field("Stdout", e.CapturedOutput+"\n") // always a block of its own
		p.blank()
	}
	if e.Error != "" {
		p.line(red, cleanError(e.Error))
		return
	}
	p.resultTable(e.Results, maxRows, more)
}

func (p *printer) resultTable(t *strata.ResultTable, maxRows int, more string) {
	switch {
	case t == nil:
		p.line(dim, "No result.")
		return
	case t.Value != nil:
		p.printf("%s\n", printable(prettyValue(t.Value)))
		return
	case len(t.Columns) == 0:
		p.line(dim, "The result has no columns.")
		return
	}

	data := t.Data
	if maxRows > 0 && len(data) > maxRows {
		data = data[:maxRows]
	}
	cols := []column{{title: "#", right: true}}
	for i, name := range t.Columns {
		numeric := len(data) > 0
		for _, row := range data {
			if i < len(row) && row[i] != nil {
				if _, ok := row[i].(json.Number); !ok {
					numeric = false
				}
			}
		}
		cols = append(cols, column{title: name, right: numeric, flex: true})
	}
	var rows [][]cell
	for i, values := range data {
		// The index is what the grader's diff refers to.
		index := strconv.Itoa(i)
		if len(t.Index) == len(t.Data) {
			index = valueText(t.Index[i])
		}
		row := []cell{{index, dim}}
		for col := range t.Columns {
			c := cell{"NULL", dim}
			if col < len(values) && values[col] != nil {
				c = cell{valueText(values[col]), plain}
			}
			row = append(row, c)
		}
		rows = append(rows, row)
	}
	omitted := p.table(cols, rows)

	p.blank()
	if hidden := len(t.Data) - len(data); hidden > 0 {
		p.line(dim, fmt.Sprintf("... and %d more rows (%s)", hidden, more))
	} else {
		p.line(dim, plural(len(t.Data), "row"))
	}
	if len(omitted) > 0 {
		p.line(dim, fmt.Sprintf("Too narrow to show: %s", oneLine(strings.Join(omitted, ", "))))
	}
}

func valueText(v any) string {
	switch v := v.(type) {
	case nil:
		return "NULL"
	case string:
		return v
	case json.Number, bool:
		return fmt.Sprint(v)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}

func prettyValue(v any) string {
	switch v.(type) {
	case map[string]any, []any:
		if data, err := json.MarshalIndent(v, "", "  "); err == nil {
			return string(data)
		}
	}
	return valueText(v)
}

// cleanError leaves out what SQLAlchemy adds to database errors: a copy of the
// query and a link to its own documentation.
func cleanError(s string) string {
	s = printable(s)
	if i := strings.Index(s, "\n[SQL: "); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, "\n(Background on this error at: "); i >= 0 {
		s = s[:i]
	}
	return strings.TrimRight(strings.TrimLeft(s, "\n"), " \n")
}

var exceptionLine = regexp.MustCompile(`(?:^|\n)\w*(?:Error|Exception|Exit|Interrupt)(?::[^\n]*)?\n$`)

// encodedException returns the exception in the output of an Algorithm test.
// When grading, the API has no field for it, but sends it as the output, encoded
// as a JSON string. It returns "" if the output is not an exception.
func encodedException(output string) string {
	var text string
	if json.Unmarshal([]byte(output), &text) != nil || !exceptionLine.MatchString(text) {
		return ""
	}
	return text
}

func duration(seconds float64) string {
	d := time.Duration(seconds * float64(time.Second))
	if d < time.Second {
		return strconv.FormatFloat(seconds*1000, 'f', 1, 64) + " ms"
	}
	return strconv.FormatFloat(seconds, 'f', 2, 64) + " s"
}

// verdict prints a PASS or FAIL badge followed by text.
func (p *printer) verdict(passed bool, text string) {
	badge := p.paint(failStyle, "FAIL")
	if passed {
		badge = p.paint(passStyle, "PASS")
	}
	p.printf("%s  %s\n", badge, text)
}

// recorded says whether a submission went into the user's solve history.
func (p *printer) recorded(recorded bool, writtenBy string) {
	answer := "no"
	switch {
	case recorded:
		answer = "yes (" + writtenBy + ")"
	case writtenBy == strata.WrittenByAssistant:
		answer = "no (assistant)"
	}
	p.field("Recorded", answer)
}

func (p *printer) checkResult(res *strata.CheckSolutionResult, title, writtenBy string) {
	p.verdict(res.IsCorrect, title)
	p.recorded(res.RecordedAsUserSolution, writtenBy)
	if e := res.UserResults; e != nil && e.ExecutionTime > 0 {
		p.field("Time", duration(e.ExecutionTime))
	}
	p.diff(res.ResultsDiff)
	p.blank()
	if res.Error != "" {
		p.line(red, cleanError(res.Error))
	}
	if res.UserResults != nil {
		p.line(bold, "Your output")
		p.execution(res.UserResults, maxResultRows, "see them with --json")
	}
}

// diff summarizes how the user's rows differ from the expected ones. The API
// names each list after the side that the rows are missing from: "missing author
// rows" are rows of the user that the author does not have.
func (p *printer) diff(d *strata.ResultsDiff) {
	if d == nil {
		return
	}
	if n := len(d.MissingUserRowsIDs); n > 0 {
		p.field("Missing rows", fmt.Sprintf("%d expected, not in your output", n))
	}
	if n := len(d.MissingAuthorRowsIDs); n > 0 {
		p.field("Extra rows", fmt.Sprintf("%d in your output, not expected (%s)", n, rowNumbers(d.MissingAuthorRowsIDs)))
	}
}

func rowNumbers(ids []int) string {
	const limit = 10
	ids = slices.Sorted(slices.Values(ids))
	var parts []string
	for _, id := range ids[:min(len(ids), limit)] {
		parts = append(parts, "#"+strconv.Itoa(id))
	}
	if len(ids) > limit {
		parts = append(parts, "…")
	}
	return strings.Join(parts, ", ")
}

func (p *printer) testResult(res *strata.FunctionTestResult, title, input string) {
	p.verdict(res.Passed, title)
	details := *res
	details.Input = firstNonEmpty(input, res.Input)
	p.testDetails(details)
}

func (p *printer) testDetails(res strata.FunctionTestResult) {
	p.field("Input", res.Input)
	p.field("Expected", res.ExpectedOutput)
	if res.Error == "" {
		p.field("Actual", res.UserOutput)
	}
	if res.Stdout != "" {
		p.field("Stdout", res.Stdout)
	}
	if res.Error != "" {
		p.line(red, cleanError(res.Error))
	}
}

// functionCheckResult prints the result of grading a function. tests are the
// question's sample tests, as far as they are known.
func (p *printer) functionCheckResult(res *strata.CheckFunctionResult, tests []strata.FunctionTest, title, writtenBy string) {
	p.verdict(res.IsCorrect, title)
	if res.IsCorrect {
		p.printf("Passed %d/%d tests\n", res.TestsPassed, res.TestsTotal)
	} else {
		p.printf("Failed: %d/%d tests passed\n", res.TestsPassed, res.TestsTotal)
	}
	p.recorded(res.RecordedAsUserSolution, writtenBy)
	if res.Error != "" {
		p.blank()
		p.line(red, cleanError(res.Error))
	}
	for _, t := range res.FailedTests {
		if t.Error == "" {
			t.Error = encodedException(t.UserOutput)
		}
		id, input := t.ID, t.Input
		for _, known := range tests {
			// ML and Stats Coding tests come without their ID.
			if known.ID == t.ID || t.ID == 0 && known.Input == t.Input {
				id, input = known.ID, firstNonEmpty(known.NamedInput, input)
				break
			}
		}
		if id != 0 {
			p.heading(fmt.Sprintf("Test %d", id))
		} else {
			p.heading("Failed test")
		}
		p.testDetails(strata.FunctionTestResult{
			Input: input, ExpectedOutput: t.ExpectedOutput, UserOutput: t.UserOutput, Stdout: t.Stdout, Error: t.Error,
		})
	}
}
