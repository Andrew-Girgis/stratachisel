package render

import (
	"fmt"
	"strconv"
	"time"

	"github.com/Andrew-Girgis/stratachisel/internal/strata"
)

// localTime formats a timestamp from the API in the local time zone.
func localTime(timestamp, layout string) string {
	if timestamp == "" {
		return MissingValue
	}
	t, err := time.Parse(time.RFC3339, timestamp)
	if err != nil {
		return timestamp
	}
	return t.Local().Format(layout)
}

// Progress prints what the user has solved, by question type.
func (p *Printer) Progress(progress *strata.Progress, since string) {
	p.Printf("%s · %s plan\n", p.Paint(Bold, OneLine(progress.User.Username)), OneLine(progress.User.Plan.Name))
	if since != "" {
		p.Line(Dim, "Activity since "+since)
	}
	p.Blank()

	var rows [][]Cell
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
		solved := Cell{MissingValue, Dim} // concept questions are not graded
		if n := c.progress.QuestionsSolved; n != nil {
			solved = count(*n)
			if *n > 0 {
				solved.Style = Green
			}
		}
		rows = append(rows, []Cell{
			{TypeLabels[c.qtype], Plain},
			solved,
			count(c.progress.QuestionsAttempted),
			// The API sends one or the other, depending on the type.
			count(c.progress.TotalAttempts + c.progress.TotalSubmissions),
			{localTime(c.progress.LastAttemptAt, "Jan 2, 2006"), Plain},
		})
	}
	p.Table([]Column{
		{Title: "CATEGORY"}, {Title: "SOLVED", Right: true}, {Title: "ATTEMPTED", Right: true},
		{Title: "RUNS/SUBMISSIONS", Right: true, Extra: true}, {Title: "LAST ACTIVITY", Extra: true},
	}, rows)
}

func count(n int) Cell {
	if n == 0 {
		return Cell{"0", Dim}
	}
	return Cell{strconv.Itoa(n), Plain}
}

// Attempts prints a page of past runs and submissions.
func (p *Printer) Attempts(list *strata.AttemptList, params strata.GetMyAttemptsParams) {
	label := TypeLabels[params.QuestionType]
	if len(list.Attempts) == 0 {
		p.Printf("No %s attempts found.\n", label)
		return
	}
	p.Line(Bold, fmt.Sprintf("%s attempts (%d–%d)", label, params.Offset+1, params.Offset+len(list.Attempts)))
	p.Blank()

	functionType := strata.IsFunctionType(params.QuestionType)
	var rows [][]Cell
	for _, at := range list.Attempts {
		language := Cell{MissingValue, Dim}
		if at.CodeType.Valid() {
			language = Cell{at.CodeType.String(), Plain}
		} else if functionType {
			language = Cell{strata.CodeTypePython.String(), Plain}
		}
		kind := "Run"
		if at.IsSolutionSubmission || functionType { // runs of functions are not stored
			kind = "Submit"
		}
		result := Cell{MissingValue, Dim}
		if at.IsCorrect != nil {
			result = Cell{"FAIL", Red}
			if *at.IsCorrect {
				result = Cell{"PASS", Green}
			}
		}
		rows = append(rows, []Cell{
			{localTime(at.Created, "Jan 2, 2006 15:04"), Plain},
			{strconv.Itoa(at.QuestionID), Plain},
			language, {kind, Plain}, result,
			{firstNonEmpty(at.Source, MissingValue), Dim},
		})
	}
	p.Table([]Column{
		{Title: "DATE"}, {Title: "QUESTION", Right: true}, {Title: "LANGUAGE", Extra: true},
		{Title: "TYPE", Extra: true}, {Title: "RESULT"}, {Title: "SOURCE", Extra: true},
	}, rows)
}
