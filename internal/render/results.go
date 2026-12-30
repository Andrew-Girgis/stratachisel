package render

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

// MaxResultRows is how many rows of a result the commands show by default.
const MaxResultRows = 50

// execution prints what running code on an analytical question gave. maxRows
// limits the rows shown, unless it is 0; more says how to see the rest.
func (p *Printer) execution(e *strata.Execution, maxRows int, more string) {
	if e == nil {
		return
	}
	if e.CapturedOutput != "" {
		p.Field("Stdout", e.CapturedOutput+"\n") // always a block of its own
		p.Blank()
	}
	if e.Error != "" {
		p.Line(Red, cleanError(e.Error))
		return
	}
	p.resultTable(e.Results, maxRows, more)
}

func (p *Printer) resultTable(t *strata.ResultTable, maxRows int, more string) {
	switch {
	case t == nil:
		p.Line(Dim, "No result.")
		return
	case t.Value != nil:
		p.Printf("%s\n", Printable(prettyValue(t.Value)))
		return
	case len(t.Columns) == 0:
		p.Line(Dim, "The result has no columns.")
		return
	}

	data := t.Data
	if maxRows > 0 && len(data) > maxRows {
		data = data[:maxRows]
	}
	cols := []Column{{Title: "#", Right: true}}
	for i, name := range t.Columns {
		numeric := len(data) > 0
		for _, row := range data {
			if i < len(row) && row[i] != nil {
				if _, ok := row[i].(json.Number); !ok {
					numeric = false
				}
			}
		}
		cols = append(cols, Column{Title: name, Right: numeric, Flex: true})
	}
	var rows [][]Cell
	for i, values := range data {
		// The index is what the grader's diff refers to.
		index := strconv.Itoa(i)
		if len(t.Index) == len(t.Data) {
			index = valueText(t.Index[i])
		}
		row := []Cell{{index, Dim}}
		for col := range t.Columns {
			c := Cell{"NULL", Dim}
			if col < len(values) && values[col] != nil {
				c = Cell{valueText(values[col]), Plain}
			}
			row = append(row, c)
		}
		rows = append(rows, row)
	}
	omitted := p.Table(cols, rows)

	p.Blank()
	if hidden := len(t.Data) - len(data); hidden > 0 {
		p.Line(Dim, fmt.Sprintf("... and %d more rows (%s)", hidden, more))
	} else {
		p.Line(Dim, Plural(len(t.Data), "row"))
	}
	if len(omitted) > 0 {
		p.Line(Dim, fmt.Sprintf("Too narrow to show: %s", OneLine(strings.Join(omitted, ", "))))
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
	s = Printable(s)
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
func (p *Printer) verdict(passed bool, text string) {
	badge := p.Paint(FailStyle, "FAIL")
	if passed {
		badge = p.Paint(PassStyle, "PASS")
	}
	p.Printf("%s  %s\n", badge, text)
}

// recorded says whether a submission went into the user's solve history.
func (p *Printer) recorded(recorded bool, writtenBy string) {
	answer := "no"
	switch {
	case recorded:
		answer = "yes (" + writtenBy + ")"
	case writtenBy == strata.WrittenByAssistant:
		answer = "no (assistant)"
	}
	p.Field("Recorded", answer)
}

// CheckResult prints the result of grading an analytical question. maxRows and
// more are as for RunResult.
func (p *Printer) CheckResult(res *strata.CheckSolutionResult, title, writtenBy string, maxRows int, more string) {
	p.verdict(res.IsCorrect, title)
	p.recorded(res.RecordedAsUserSolution, writtenBy)
	if e := res.UserResults; e != nil && e.ExecutionTime > 0 {
		p.Field("Time", duration(e.ExecutionTime))
	}
	p.diff(res.ResultsDiff)
	p.Blank()
	if res.Error != "" {
		p.Line(Red, cleanError(res.Error))
	}
	if res.UserResults != nil {
		p.Line(Bold, "Your output")
		p.execution(res.UserResults, maxRows, more)
	}
}

// diff summarizes how the user's rows differ from the expected ones. The API
// names each list after the side that the rows are missing from: "missing author
// rows" are rows of the user that the author does not have.
func (p *Printer) diff(d *strata.ResultsDiff) {
	if d == nil {
		return
	}
	if n := len(d.MissingUserRowsIDs); n > 0 {
		p.Field("Missing rows", fmt.Sprintf("%d expected, not in your output", n))
	}
	if n := len(d.MissingAuthorRowsIDs); n > 0 {
		p.Field("Extra rows", fmt.Sprintf("%d in your output, not expected (%s)", n, rowNumbers(d.MissingAuthorRowsIDs)))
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

// TestResult prints the result of running a function on one test. input replaces
// the input as the API sends it, unless it is empty.
func (p *Printer) TestResult(res *strata.FunctionTestResult, title, input string) {
	p.verdict(res.Passed, title)
	details := *res
	details.Input = firstNonEmpty(input, res.Input)
	p.testDetails(details)
}

func (p *Printer) testDetails(res strata.FunctionTestResult) {
	p.Field("Input", res.Input)
	p.Field("Expected", res.ExpectedOutput)
	if res.Error == "" {
		p.Field("Actual", res.UserOutput)
	}
	if res.Stdout != "" {
		p.Field("Stdout", res.Stdout)
	}
	if res.Error != "" {
		p.Line(Red, cleanError(res.Error))
	}
}

// FunctionCheckResult prints the result of grading a function. tests are the
// question's sample tests, as far as they are known.
func (p *Printer) FunctionCheckResult(res *strata.CheckFunctionResult, tests []strata.FunctionTest, title, writtenBy string) {
	p.verdict(res.IsCorrect, title)
	if res.IsCorrect {
		p.Printf("Passed %d/%d tests\n", res.TestsPassed, res.TestsTotal)
	} else {
		p.Printf("Failed: %d/%d tests passed\n", res.TestsPassed, res.TestsTotal)
	}
	p.recorded(res.RecordedAsUserSolution, writtenBy)
	if res.Error != "" {
		p.Blank()
		p.Line(Red, cleanError(res.Error))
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
			p.Heading(fmt.Sprintf("Test %d", id))
		} else {
			p.Heading("Failed test")
		}
		p.testDetails(strata.FunctionTestResult{
			Input: input, ExpectedOutput: t.ExpectedOutput, UserOutput: t.UserOutput, Stdout: t.Stdout, Error: t.Error,
		})
	}
}

// RunResult prints the result of running code without grading it. maxRows limits
// the rows shown, unless it is 0; more says how to see the rest.
func (p *Printer) RunResult(res *strata.RunCodeResult, maxRows int, more string) {
	if res.Error != "" {
		p.Printf("%s after %s\n\n", p.Paint(FailStyle, "ERROR"), duration(res.ExecutionTime))
	} else {
		p.Printf("%s in %s\n\n", p.Paint(PassStyle, "Ran"), duration(res.ExecutionTime))
	}
	p.execution(&res.Execution, maxRows, more)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
