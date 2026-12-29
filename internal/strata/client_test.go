package strata

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Andrew-Girgis/stratachisel/internal/mcp"
)

var _ ToolCaller = (*mcp.Client)(nil)

// stubCaller records the last call and returns a canned result.
type stubCaller struct {
	result *mcp.CallToolResult
	err    error

	calls int
	name  string
	args  map[string]any
}

func (s *stubCaller) CallTool(_ context.Context, name string, args map[string]any) (*mcp.CallToolResult, error) {
	s.calls++
	s.name, s.args = name, args
	return s.result, s.err
}

func (s *stubCaller) assertCall(t *testing.T, name string, args map[string]any) {
	t.Helper()
	if s.name != name {
		t.Errorf("called tool %q, want %q", s.name, name)
	}
	if len(s.args) == 0 && len(args) == 0 {
		return
	}
	if !reflect.DeepEqual(s.args, args) {
		t.Errorf("%s args = %#v, want %#v", name, s.args, args)
	}
}

func textResult(payload string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.ContentItem{{Type: "text", Text: payload}}}
}

func stub(payload string) (*Client, *stubCaller) {
	s := &stubCaller{result: textResult(payload)}
	return NewClient(s), s
}

func check(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, want %#v", what, got, want)
	}
}

func mustNot(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseCodeType(t *testing.T) {
	for in, want := range map[string]CodeType{
		"sql": 1, "postgresql": 1, "Postgres": 1,
		"python": 2, "py": 2, "PANDAS": 2,
		"mysql": 3, "r": 4, "R": 4,
		"mssql": 5, "tsql": 5,
		"pyspark": 6, "oracle": 7, " polars ": 8,
	} {
		got, err := ParseCodeType(in)
		if err != nil || got != want {
			t.Errorf("ParseCodeType(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "ruby", "9"} {
		if got, err := ParseCodeType(in); err == nil {
			t.Errorf("ParseCodeType(%q) = %v, want an error", in, got)
		}
	}
}

func TestCodeTypeNameAndExtension(t *testing.T) {
	for ct, want := range map[CodeType][2]string{
		1: {"sql", ".sql"}, 2: {"python", ".py"}, 3: {"mysql", ".sql"}, 4: {"r", ".r"},
		5: {"mssql", ".sql"}, 6: {"pyspark", ".py"}, 7: {"oracle", ".sql"}, 8: {"polars", ".py"},
	} {
		if got := [2]string{ct.String(), ct.Extension()}; got != want || !ct.Valid() {
			t.Errorf("CodeType %d = %v (valid %t), want %v", int(ct), got, ct.Valid(), want)
		}
	}
	if bad := CodeType(9); bad.Valid() || bad.Extension() != "" || bad.String() != "CodeType(9)" {
		t.Errorf("unexpected values for an invalid code type: %v %q", bad, bad.Extension())
	}
}

func TestNormalizeQuestionType(t *testing.T) {
	for in, want := range map[string]struct {
		name     string
		function bool
	}{
		"analytical":   {"educational", false},
		"Educational":  {"educational", false},
		"concept":      {"technical", false},
		"technical":    {"technical", false},
		"visual":       {"visual", false},
		" ALGORITHM ":  {"algorithm", true},
		"ml_coding":    {"ml_coding", true},
		"ml-coding":    {"ml_coding", true},
		"stats_coding": {"stats_coding", true},
	} {
		got, err := NormalizeQuestionType(in)
		if err != nil || got != want.name {
			t.Errorf("NormalizeQuestionType(%q) = %q, %v; want %q", in, got, err, want.name)
		}
		if IsFunctionType(in) != want.function {
			t.Errorf("IsFunctionType(%q) = %t, want %t", in, !want.function, want.function)
		}
	}
	if _, err := NormalizeQuestionType("bogus"); err == nil || IsFunctionType("bogus") {
		t.Error("unknown question type should be rejected")
	}
}

func TestDifficulty(t *testing.T) {
	for in, want := range map[string]string{
		"easy": "Easy", "1": "Easy", "Medium": "Medium", "2": "Medium", " HARD ": "Hard", "3": "Hard",
	} {
		got, err := ParseDifficulty(in)
		if err != nil || got.String() != want {
			t.Errorf("ParseDifficulty(%q) = %v, %v; want %s", in, got, err, want)
		}
	}
	if _, err := ParseDifficulty("4"); err == nil {
		t.Error("ParseDifficulty(4) should fail")
	}
	check(t, "Difficulty(0)", Difficulty(0).String(), "Difficulty(0)")
}

func TestStarterCode(t *testing.T) {
	tests := map[string]struct {
		in         string
		want       StarterCode
		frameworks map[string]string
	}{
		"string": {
			`"def f():\n    pass"`,
			StarterCode{Raw: "def f():\n    pass"},
			map[string]string{"": "def f():\n    pass", "numpy": "def f():\n    pass"},
		},
		"map": {
			`{"numpy": "np", "jax": "jx"}`,
			StarterCode{ByFramework: map[string]string{"numpy": "np", "jax": "jx"}},
			map[string]string{"": "np", "numpy": "np", "JAX": "jx", "torch": ""},
		},
		"map without numpy": {
			`{"torch": "th", "jax": "jx"}`,
			StarterCode{ByFramework: map[string]string{"torch": "th", "jax": "jx"}},
			map[string]string{"": "jx"},
		},
		"empty map": {`{}`, StarterCode{ByFramework: map[string]string{}}, map[string]string{"": "", "numpy": ""}},
		"null":      {`null`, StarterCode{}, map[string]string{"": ""}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got := StarterCode{Raw: "stale", ByFramework: map[string]string{"stale": "x"}}
			mustNot(t, json.Unmarshal([]byte(tc.in), &got))
			check(t, "decoded", got, tc.want)
			for fw, want := range tc.frameworks {
				check(t, "ForFramework("+fw+")", got.ForFramework(fw), want)
			}

			data, err := json.Marshal(got)
			mustNot(t, err)
			var again StarterCode
			mustNot(t, json.Unmarshal(data, &again))
			check(t, "round trip", again, tc.want)
		})
	}
	var s StarterCode
	if err := json.Unmarshal([]byte(`[1]`), &s); err == nil {
		t.Error("an array should be rejected")
	}
}

func TestWhoAmI(t *testing.T) {
	c, s := stub(`{"id":7,"email":"a@example.com","username":"ann","plan":{"id":"free-2020-05-28","name":"Free","is_premium":false,"has_ai_access":true,"has_learning_paths":true,"mock_interviews_quota":2}}`)
	got, err := c.WhoAmI(t.Context())
	mustNot(t, err)
	s.assertCall(t, "whoami", nil)
	check(t, "user", *got, User{ID: 7, Email: "a@example.com", Username: "ann", Plan: Plan{
		ID: "free-2020-05-28", Name: "Free", HasAIAccess: true, HasLearningPaths: true, MockInterviewsQuota: 2,
	}})
}

func TestFindCompanies(t *testing.T) {
	c, s := stub(`{"query":"meta","limit":3,"companies":[{"id":322,"name":"Meta"}]}`)
	got, err := c.FindCompanies(t.Context(), "meta", 3)
	mustNot(t, err)
	s.assertCall(t, "find_companies", map[string]any{"name": "meta", "limit": 3})
	check(t, "companies", *got, CompanyList{Query: "meta", Limit: 3, Companies: []Company{{ID: 322, Name: "Meta"}}})

	_, err = c.FindCompanies(t.Context(), "", 0)
	mustNot(t, err)
	s.assertCall(t, "find_companies", nil)
}

func TestListQuestions(t *testing.T) {
	c, s := stub(`{"question_type":"educational","count":71,"limit":2,"offset":4,"questions":[
		{"id":2005,"slug":"2005-share","question_short":"Share of Active Users","difficulty":2,"is_freemium":true,"modes":["solve"],"locked":false},
		{"id":"10759","slug":"10759-robotaxi","difficulty":3,"is_freemium":false,"locked":true}]}`)
	got, err := c.ListQuestions(t.Context(), ListQuestionsParams{
		QuestionType: "analytical", Difficulty: DifficultyMedium, CompanyID: 322, CompanyName: "meta",
		IsFreemium: new(false), Limit: 2, Offset: 4, Mode: ModeSolve,
	})
	mustNot(t, err)
	s.assertCall(t, "list_questions", map[string]any{
		"question_type": "educational", "difficulty": 2, "company_id": 322, "company_name": "meta",
		"is_freemium": false, "limit": 2, "offset": 4, "mode": "solve",
	})
	check(t, "page", []int{got.Count, got.Limit, got.Offset}, []int{71, 2, 4})
	check(t, "questions", got.Questions, []QuestionSummary{
		{ID: 2005, Slug: "2005-share", QuestionShort: "Share of Active Users", Difficulty: 2, IsFreemium: true, Modes: []string{"solve"}},
		{ID: 10759, Slug: "10759-robotaxi", Difficulty: 3, Locked: true}, // technical questions have string IDs
	})

	_, err = c.ListQuestions(t.Context(), ListQuestionsParams{})
	mustNot(t, err)
	s.assertCall(t, "list_questions", nil)
}

func TestDisplayTitle(t *testing.T) {
	for want, q := range map[string]QuestionSummary{
		"title": {Title: "title", QuestionShort: "short", Slug: "slug"},
		"short": {QuestionShort: "short", Slug: "slug"},
		"slug":  {Title: " ", Slug: "slug"},
	} {
		check(t, "summary title", q.DisplayTitle(), want)
		check(t, "question title", Question{Title: q.Title, QuestionShort: q.QuestionShort, Slug: q.Slug}.DisplayTitle(), want)
	}
}

func TestGetQuestionAnalytical(t *testing.T) {
	const payload = `{"id":2005,"slug":"2005-share","question_short":"Share of Active Users","difficulty":2,"is_freemium":true,
		"question":"Calculate...","tables":["fb_active_users"],
		"datasets":[{"name":"fb_active_users","columns":[{"name":"user_id","type":"bigint"}]}],
		"supported_languages":["sql","python"],
		"solutions":{"sql":"SELECT 1","r":null},"walkthrough":"First..."}`
	c, s := stub(payload)
	got, err := c.GetQuestion(t.Context(), GetQuestionParams{QuestionID: 2005, QuestionType: "analytical", IncludeSolution: true, CodeType: CodeTypePython})
	mustNot(t, err)
	s.assertCall(t, "get_question", map[string]any{
		"question_id": 2005, "question_type": "educational", "include_solution": true, "code_type": 2,
	})
	check(t, "id", got.ID, 2005)
	check(t, "title", got.DisplayTitle(), "Share of Active Users")
	check(t, "question", got.Question, "Calculate...")
	check(t, "tables", got.Tables, []string{"fb_active_users"})
	check(t, "datasets", got.Datasets, []Dataset{{Name: "fb_active_users", Columns: []Column{{Name: "user_id", Type: "bigint"}}}})
	check(t, "languages", got.SupportedLanguages, []string{"sql", "python"})
	check(t, "solutions", string(got.Solutions), `{"sql":"SELECT 1","r":null}`)
	check(t, "walkthrough", string(got.Walkthrough), `"First..."`)
	check(t, "raw", string(got.Raw), payload)
	check(t, "starter code", got.StarterCode(""), "")

	_, err = c.GetQuestion(t.Context(), GetQuestionParams{QuestionID: 2005})
	mustNot(t, err)
	s.assertCall(t, "get_question", map[string]any{"question_id": 2005})
}

func TestGetQuestionAlgorithm(t *testing.T) {
	c, _ := stub(`{"id":10395,"slug":"10395-alt","question_type":"algorithm","title":"Alternate Min-Max","difficulty":2,"is_freemium":true,
		"modes":["solve"],"function_name":"modify_array","constraints":"- list","language":"python","question":"Modify...",
		"default_code":"def modify_array(arr):\n    pass",
		"tests":[{"id":1,"input":"[13, 7]","output":"[7, 13]","description":"mix","public":true}],"hints":["Sort"]}`)
	got, err := c.GetQuestion(t.Context(), GetQuestionParams{QuestionID: 10395, QuestionType: "algorithm"})
	mustNot(t, err)
	check(t, "title", got.DisplayTitle(), "Alternate Min-Max")
	check(t, "function name", got.FunctionName, "modify_array")
	check(t, "language", got.Language, "python")
	check(t, "starter code", got.StarterCode(""), "def modify_array(arr):\n    pass")
	check(t, "tests", got.Tests, []FunctionTest{{ID: 1, Input: "[13, 7]", Output: "[7, 13]", Description: "mix", Public: true}})
	check(t, "hints", got.Hints, []string{"Sort"})
}

func TestGetQuestionMLCoding(t *testing.T) {
	const common = `"id":10738,"slug":"10738-kv","question_type":"ml_coding","title":"KV Cache","difficulty":2,"modes":["solve","debug"],
		"function_name":"decode","frameworks":["numpy"],"parameter_names":["x_steps","Wq"],"question":"Implement...",
		"functions":{"numpy":["np.exp()"]},"tests":[{"id":1,"input":"[[1.0]], 2","named_input":"x = [[1.0]], k = 2","output":"[[2.0]]"}]`

	c, s := stub(`{` + common + `,"mode":"solve","default_code":{"numpy":"import numpy as np"}}`)
	got, err := c.GetQuestion(t.Context(), GetQuestionParams{QuestionID: 10738, QuestionType: "ml_coding", Mode: ModeSolve, Framework: "numpy"})
	mustNot(t, err)
	s.assertCall(t, "get_question", map[string]any{
		"question_id": 10738, "question_type": "ml_coding", "mode": "solve", "framework": "numpy",
	})
	check(t, "default code", got.DefaultCode.ByFramework, map[string]string{"numpy": "import numpy as np"})
	check(t, "starter code", got.StarterCode("numpy"), "import numpy as np")
	check(t, "frameworks", got.Frameworks, []string{"numpy"})
	check(t, "parameters", got.ParameterNames, []string{"x_steps", "Wq"})
	check(t, "functions", got.Functions, map[string][]string{"numpy": {"np.exp()"}})
	check(t, "named input", got.Tests[0].NamedInput, "x = [[1.0]], k = 2")

	// Debug mode sends buggy_code in place of default_code.
	c, _ = stub(`{` + common + `,"mode":"debug","buggy_code":{"numpy":"import numpy as nope"}}`)
	got, err = c.GetQuestion(t.Context(), GetQuestionParams{QuestionID: 10738, QuestionType: "ml_coding", Mode: ModeDebug})
	mustNot(t, err)
	check(t, "debug starter code", got.StarterCode(""), "import numpy as nope")
}

func TestGetQuestionStringID(t *testing.T) {
	c, _ := stub(`{"id":"10759","slug":"10759-robotaxi","question_short":"Robotaxi","difficulty":2,"is_freemium":true,"question":"Riders..."}`)
	got, err := c.GetQuestion(t.Context(), GetQuestionParams{QuestionID: 10759, QuestionType: "concept"})
	mustNot(t, err)
	check(t, "id", got.ID, 10759)
	check(t, "slug", got.Slug, "10759-robotaxi")

	c, _ = stub(`{"id":"abc","question":"x"}`)
	if _, err := c.GetQuestion(t.Context(), GetQuestionParams{QuestionID: 1}); err == nil {
		t.Error("a non-numeric ID should be rejected")
	}
}

func TestGetDatasetSchema(t *testing.T) {
	c, s := stub(`{"question_id":2005,"code_type":2,"datasets":[{"name":"t","columns":[{"name":"user_id","type":"int64"}]}]}`)
	got, err := c.GetDatasetSchema(t.Context(), 2005, CodeTypePython)
	mustNot(t, err)
	s.assertCall(t, "get_dataset_schema", map[string]any{"question_id": 2005, "code_type": 2})
	check(t, "schema", *got, DatasetSchema{QuestionID: 2005, CodeType: 2, Datasets: []Dataset{
		{Name: "t", Columns: []Column{{Name: "user_id", Type: "int64"}}},
	}})
}

func TestRunCode(t *testing.T) {
	const results = `"results":{"index":[0],"columns":["n",0],"data":[[9007199254740993,null]]}`
	table := &ResultTable{
		Index:   []any{json.Number("0")},
		Columns: []string{"n", "0"},
		Data:    [][]any{{json.Number("9007199254740993"), nil}},
	}
	tests := map[string]struct {
		payload string
		want    Execution
	}{
		"nested": {
			`{"user_results":{` + results + `,"error":null,"captured_output":"hi","execution_time":0.5}}`,
			Execution{Results: table, CapturedOutput: "hi", ExecutionTime: 0.5},
		},
		"top level": {
			`{` + results + `,"error":null,"captured_output":"hi","execution_time":0.5}`,
			Execution{Results: table, CapturedOutput: "hi", ExecutionTime: 0.5},
		},
		"nested with top-level extras": {
			`{"user_results":{` + results + `},"execution_time":0.5,"captured_output":"hi"}`,
			Execution{Results: table, CapturedOutput: "hi", ExecutionTime: 0.5},
		},
		"nested null": {
			`{"user_results":null,` + results + `}`,
			Execution{Results: table},
		},
		"nested code error": {
			`{"user_results":{"results":null,"error":"syntax error","execution_time":0}}`,
			Execution{Error: "syntax error"},
		},
		"top-level code error": {
			`{"results":null,"error":"syntax error"}`,
			Execution{Error: "syntax error"},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			c, s := stub(tc.payload)
			got, err := c.RunCode(t.Context(), 2005, "SELECT 1", CodeTypeSQL)
			mustNot(t, err)
			s.assertCall(t, "run_code", map[string]any{"question_id": 2005, "code": "SELECT 1", "code_type": 1})
			check(t, "execution", got.Execution, tc.want)
			check(t, "raw", string(got.Raw), tc.payload)
		})
	}
}

// Python code that ends in a single value returns it bare instead of as a table.
func TestNonTabularResults(t *testing.T) {
	for in, want := range map[string]any{
		`42`:       json.Number("42"),
		`"text"`:   "text",
		`false`:    false,
		`[1, "a"]`: []any{json.Number("1"), "a"},
		`{"a": 1}`: map[string]any{"a": json.Number("1")},
	} {
		c, _ := stub(`{"is_correct":true,"user_results":{"results":` + in + `,"execution_time":0.5}}`)
		got, err := c.CheckSolution(t.Context(), CheckSolutionParams{QuestionID: 1, CodeType: CodeTypePython})
		mustNot(t, err)
		if !got.IsCorrect {
			t.Errorf("%s: verdict lost", in)
		}
		check(t, "result", *got.UserResults.Results, ResultTable{Value: want})

		data, err := json.Marshal(got.UserResults.Results)
		mustNot(t, err)
		var again ResultTable
		mustNot(t, json.Unmarshal(data, &again))
		check(t, "round trip", again.Value, want)
	}
}

func TestCheckSolution(t *testing.T) {
	const payload = `{"is_correct":false,"recorded_as_user_solution":true,
		"user_results":{"results":{"index":[0],"columns":["?column?"],"data":[[1]]},"error":null,"captured_output":null,"execution_time":0.0053},
		"results_diff":{"missing_author_rows_ids":[0],"missing_user_rows_ids":[0,2]},"instructions_for_assistant":"hint"}`
	for _, writtenBy := range []string{WrittenByUser, WrittenByAssistant, ""} {
		t.Run("written by "+writtenBy, func(t *testing.T) {
			c, s := stub(payload)
			got, err := c.CheckSolution(t.Context(), CheckSolutionParams{QuestionID: 2005, Code: "SELECT 1", CodeType: CodeTypeMySQL, WrittenBy: writtenBy})
			mustNot(t, err)
			want := map[string]any{"question_id": 2005, "code": "SELECT 1", "code_type": 3}
			if writtenBy != "" {
				want["written_by"] = writtenBy
			}
			s.assertCall(t, "check_solution", want)
			check(t, "verdict", []bool{got.IsCorrect, got.RecordedAsUserSolution}, []bool{false, true})
			check(t, "columns", got.UserResults.Results.Columns, []string{"?column?"})
			check(t, "time", got.UserResults.ExecutionTime, 0.0053)
			check(t, "diff", *got.ResultsDiff, ResultsDiff{MissingAuthorRowsIDs: []int{0}, MissingUserRowsIDs: []int{0, 2}})
			check(t, "instructions", got.InstructionsForAssistant, "hint")
			check(t, "raw", string(got.Raw), payload)
		})
	}

	c, _ := stub(`{"is_correct":true,"recorded_as_user_solution":true,"user_results":null,"results_diff":null}`)
	got, err := c.CheckSolution(t.Context(), CheckSolutionParams{QuestionID: 1, CodeType: CodeTypeSQL})
	mustNot(t, err)
	if !got.IsCorrect || got.UserResults != nil || got.ResultsDiff != nil {
		t.Errorf("unexpected result: %+v", got)
	}
}

func TestRunFunctionTests(t *testing.T) {
	c, s := stub(`{"input":"[13, 7]","expected_output":"[7, 13]","user_output":"NameError: x","stdout":"1\n","error":"NameError: x","passed":false}`)
	got, err := c.RunFunctionTests(t.Context(), RunFunctionTestsParams{QuestionID: 10395, QuestionType: "algorithm", Code: "def f(): x", TestID: new(1)})
	mustNot(t, err) // an error in the user's code is a result, not a failed call
	s.assertCall(t, "run_function_tests", map[string]any{
		"question_id": 10395, "question_type": "algorithm", "code": "def f(): x", "test_id": 1,
	})
	got.Raw = nil
	check(t, "result", *got, FunctionTestResult{
		Input: "[13, 7]", ExpectedOutput: "[7, 13]", UserOutput: "NameError: x", Stdout: "1\n", Error: "NameError: x",
	})

	_, err = c.RunFunctionTests(t.Context(), RunFunctionTestsParams{
		QuestionID: 1, QuestionType: "ML_Coding", Code: "c", TestInput: "x = 1", Framework: "numpy", Mode: ModeDebug,
	})
	mustNot(t, err)
	s.assertCall(t, "run_function_tests", map[string]any{
		"question_id": 1, "question_type": "ml_coding", "code": "c", "test_input": "x = 1", "framework": "numpy", "mode": "debug",
	})
}

func TestCheckFunctionSolution(t *testing.T) {
	c, s := stub(`{"is_correct":false,"error":null,"tests_passed":2,"tests_total":3,
		"failed_tests":[{"id":3,"input":"[1]","expected_output":"[2]","user_output":"[3]"}],
		"recorded_as_user_solution":true,"instructions_for_assistant":"hint"}`)
	got, err := c.CheckFunctionSolution(t.Context(), CheckFunctionSolutionParams{
		QuestionID: 10738, QuestionType: "stats_coding", Code: "c", WrittenBy: WrittenByUser, Framework: "numpy", Mode: ModeSolve,
	})
	mustNot(t, err)
	s.assertCall(t, "check_function_solution", map[string]any{
		"question_id": 10738, "question_type": "stats_coding", "code": "c", "written_by": "user", "framework": "numpy", "mode": "solve",
	})
	if len(got.Raw) == 0 {
		t.Error("Raw not set")
	}
	got.Raw = nil
	check(t, "result", *got, CheckFunctionResult{
		TestsPassed: 2, TestsTotal: 3, RecordedAsUserSolution: true, InstructionsForAssistant: "hint",
		FailedTests: []FailedTest{{ID: 3, Input: "[1]", ExpectedOutput: "[2]", UserOutput: "[3]"}},
	})

	_, err = c.CheckFunctionSolution(t.Context(), CheckFunctionSolutionParams{QuestionID: 1, QuestionType: "algorithm", Code: "c"})
	mustNot(t, err)
	if _, sent := s.args["written_by"]; sent {
		t.Error("empty WrittenBy must not be sent")
	}
}

func TestGetMyProgress(t *testing.T) {
	c, s := stub(`{"user":{"id":7,"username":"ann","plan":{"name":"Free"}},"since":"2026-01-01",
		"educational":{"total_attempts":271,"questions_attempted":13,"questions_solved":10,"last_attempt_at":"2026-04-28T14:15:42+00:00"},
		"technical":{"total_attempts":4,"questions_attempted":3,"last_attempt_at":null},
		"visual":{"total_attempts":12,"questions_attempted":1,"questions_solved":0,"last_attempt_at":null},
		"algorithm":{"total_submissions":5,"questions_attempted":2,"questions_solved":1,"last_attempt_at":null},
		"ml_coding":{"total_submissions":6,"questions_attempted":0,"questions_solved":0,"last_attempt_at":null},
		"stats_coding":{"total_submissions":7,"questions_attempted":0,"questions_solved":0,"last_attempt_at":null}}`)
	got, err := c.GetMyProgress(t.Context(), "2026-01-01")
	mustNot(t, err)
	s.assertCall(t, "get_my_progress", map[string]any{"since": "2026-01-01"})
	check(t, "user", got.User.Username+"/"+got.User.Plan.Name, "ann/Free")
	check(t, "since", got.Since, "2026-01-01")
	check(t, "educational", got.Educational, TypeProgress{TotalAttempts: 271, QuestionsAttempted: 13, QuestionsSolved: new(10), LastAttemptAt: "2026-04-28T14:15:42+00:00"})
	check(t, "technical", got.Technical, TypeProgress{TotalAttempts: 4, QuestionsAttempted: 3})
	check(t, "visual", got.Visual, TypeProgress{TotalAttempts: 12, QuestionsAttempted: 1, QuestionsSolved: new(0)})
	check(t, "algorithm", got.Algorithm, TypeProgress{TotalSubmissions: 5, QuestionsAttempted: 2, QuestionsSolved: new(1)})
	check(t, "ml_coding", got.MLCoding.TotalSubmissions, 6)
	check(t, "stats_coding", got.StatsCoding.TotalSubmissions, 7)

	_, err = c.GetMyProgress(t.Context(), "")
	mustNot(t, err)
	s.assertCall(t, "get_my_progress", nil)
}

func TestGetMyAttempts(t *testing.T) {
	c, s := stub(`{"question_type":"educational","count":2,"limit":2,"offset":1,"attempts":[
		{"id":89717458,"created":"2026-04-28T14:15:42+00:00","code":"SELECT 1","code_type":1,"is_correct":null,"is_solution_submission":false,"error":null,"source":"web","question_id":10355},
		{"id":2,"created":"2026-04-27T00:00:00+00:00","code":"x","is_correct":true,"question_id":"10529","question_slug":"10529-sub"}]}`)
	got, err := c.GetMyAttempts(t.Context(), GetMyAttemptsParams{
		QuestionType: "analytical", QuestionID: 10355, IsCorrect: new(false), Since: "2026-01-01", Limit: 2, Offset: 1,
	})
	mustNot(t, err)
	s.assertCall(t, "get_my_attempts", map[string]any{
		"question_type": "educational", "question_id": 10355, "is_correct": false, "since": "2026-01-01", "limit": 2, "offset": 1,
	})
	check(t, "count", got.Count, 2)
	check(t, "attempts", got.Attempts, []Attempt{
		{ID: 89717458, QuestionID: 10355, Created: "2026-04-28T14:15:42+00:00", Code: "SELECT 1", CodeType: CodeTypeSQL, Source: "web"},
		{ID: 2, QuestionID: 10529, QuestionSlug: "10529-sub", Created: "2026-04-27T00:00:00+00:00", Code: "x", IsCorrect: new(true)},
	})
}

func TestInvalidArgumentsAreNotSent(t *testing.T) {
	c, s := stub(`{}`)
	ctx := t.Context()
	for name, call := range map[string]func() error{
		"list question type":     func() error { _, err := c.ListQuestions(ctx, ListQuestionsParams{QuestionType: "x"}); return err },
		"get question type":      func() error { _, err := c.GetQuestion(ctx, GetQuestionParams{QuestionType: "x"}); return err },
		"attempts question type": func() error { _, err := c.GetMyAttempts(ctx, GetMyAttemptsParams{QuestionType: "x"}); return err },
		"run code type":          func() error { _, err := c.RunCode(ctx, 1, "c", 0); return err },
		"check code type":        func() error { _, err := c.CheckSolution(ctx, CheckSolutionParams{CodeType: 9}); return err },
		"check written by": func() error {
			_, err := c.CheckSolution(ctx, CheckSolutionParams{CodeType: CodeTypeSQL, WrittenBy: "me"})
			return err
		},
		"function written by": func() error {
			_, err := c.CheckFunctionSolution(ctx, CheckFunctionSolutionParams{QuestionType: "algorithm", WrittenBy: "me"})
			return err
		},
		"function question type": func() error {
			_, err := c.CheckFunctionSolution(ctx, CheckFunctionSolutionParams{QuestionType: "analytical"})
			return err
		},
		"no test": func() error {
			_, err := c.RunFunctionTests(ctx, RunFunctionTestsParams{QuestionType: "algorithm"})
			return err
		},
		"two tests": func() error {
			_, err := c.RunFunctionTests(ctx, RunFunctionTestsParams{QuestionType: "algorithm", TestID: new(1), TestInput: "[1]"})
			return err
		},
	} {
		if err := call(); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if s.calls != 0 {
		t.Errorf("%d invalid calls reached the server", s.calls)
	}
}

func TestUpgradeRequired(t *testing.T) {
	const url = "https://platform.stratascratch.com/pricing?ref=mcp"
	live := `{"error":"upgrade_required","required_features":["is_premium"],"required_features_human":["Premium subscription"],
		"upgrade_url":"` + url + `","message":"This question is part of Premium.\n` + url + `","question_id":514}`

	asError := func(r *mcp.CallToolResult) *mcp.CallToolResult { r.IsError = true; return r }
	tests := map[string]struct {
		result   *mcp.CallToolResult
		wantURL  string
		wantText string
	}{
		"live payload":          {textResult(live), url, "This question is part of Premium.\n" + url},
		"live payload, isError": {asError(textResult(live)), url, "This question is part of Premium.\n" + url},
		"structured content":    {&mcp.CallToolResult{StructuredContent: json.RawMessage(live)}, url, "This question is part of Premium.\n" + url},
		"boolean flag":          {textResult(`{"upgrade_required":true,"message":"Go Premium","url":"` + url + `"}`), url, "Go Premium: " + url},
		"locked stub":           {textResult(`{"id":514,"slug":"514-x","locked":true}`), "", "this question requires a StrataScratch upgrade"},
		"plain text":            {asError(textResult("upgrade_required: see " + url + ".")), url, "upgrade_required: see " + url + "."},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			c := NewClient(&stubCaller{result: tc.result})
			got, err := c.GetQuestion(t.Context(), GetQuestionParams{QuestionID: 514})
			var upgrade *UpgradeRequiredError
			if !errors.As(err, &upgrade) {
				t.Fatalf("got %+v, %v; want *UpgradeRequiredError", got, err)
			}
			check(t, "tool", upgrade.Tool, "get_question")
			check(t, "url", upgrade.URL, tc.wantURL)
			check(t, "text", upgrade.Error(), tc.wantText)
			if strings.Contains(name, "live") {
				check(t, "features", upgrade.RequiredFeatures, []string{"Premium subscription"})
			}
		})
	}

	// Every tool that takes a question can return it.
	c, _ := stub(live)
	_, err := c.CheckSolution(t.Context(), CheckSolutionParams{QuestionID: 514, CodeType: CodeTypeSQL})
	if _, ok := errors.AsType[*UpgradeRequiredError](err); !ok {
		t.Errorf("CheckSolution error = %v, want *UpgradeRequiredError", err)
	}

	// Code that merely fails with that text is still a normal result.
	c, _ = stub(`{"passed":false,"error":"upgrade_required"}`)
	res, err := c.RunFunctionTests(t.Context(), RunFunctionTestsParams{QuestionType: "algorithm", TestID: new(1)})
	mustNot(t, err)
	check(t, "code error", res.Error, "upgrade_required")
}

func TestToolErrors(t *testing.T) {
	tests := map[string]struct {
		result   *mcp.CallToolResult
		want     ToolError
		wantText string
	}{
		"error code": {
			textResult(`{"error":"not_found","question_id":99}`),
			ToolError{Tool: "get_question", Code: "not_found"}, "get_question: not_found",
		},
		"error code and message": {
			textResult(`{"error":"invalid_test","message":"Give either"}`),
			ToolError{Tool: "get_question", Code: "invalid_test", Message: "Give either"}, "get_question: invalid_test: Give either",
		},
		"isError text": {
			&mcp.CallToolResult{IsError: true, Content: []mcp.ContentItem{{Type: "text", Text: "1 validation error"}}},
			ToolError{Tool: "get_question", Message: "1 validation error"}, "get_question: 1 validation error",
		},
		"isError without content": {
			&mcp.CallToolResult{IsError: true},
			ToolError{Tool: "get_question"}, "get_question: tool call failed",
		},
		"isError beats a result": {
			&mcp.CallToolResult{IsError: true, StructuredContent: json.RawMessage(`{"id":1,"message":"boom"}`)},
			ToolError{Tool: "get_question", Message: "boom"}, "get_question: boom",
		},
		"unrecognised object": {
			textResult(`{}`),
			ToolError{Tool: "get_question", Message: "unexpected response: {}"}, "get_question: unexpected response: {}",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			c := NewClient(&stubCaller{result: tc.result})
			_, err := c.GetQuestion(t.Context(), GetQuestionParams{QuestionID: 99})
			var toolErr *ToolError
			if !errors.As(err, &toolErr) {
				t.Fatalf("error = %v, want *ToolError", err)
			}
			check(t, "error", *toolErr, tc.want)
			check(t, "text", err.Error(), tc.wantText)
		})
	}
}

func TestUndecodableResponses(t *testing.T) {
	for name, result := range map[string]*mcp.CallToolResult{
		"nil":        nil,
		"empty":      {},
		"not JSON":   textResult("<html>" + strings.Repeat("é", 500)),
		"wrong type": textResult(`{"id":1,"email":5}`),
	} {
		_, err := NewClient(&stubCaller{result: result}).WhoAmI(t.Context())
		if err == nil || !strings.Contains(err.Error(), "whoami") || len(err.Error()) > 700 {
			t.Errorf("%s: error = %v, want a short error naming the tool", name, err)
		}
	}
}

// TestCallErrorsPropagate checks that every method passes transport errors through.
func TestCallErrorsPropagate(t *testing.T) {
	want := errors.New("network down")
	c := NewClient(&stubCaller{err: want})
	ctx := t.Context()
	for tool, call := range map[string]func() (any, error){
		"whoami":             func() (any, error) { return c.WhoAmI(ctx) },
		"find_companies":     func() (any, error) { return c.FindCompanies(ctx, "", 0) },
		"list_questions":     func() (any, error) { return c.ListQuestions(ctx, ListQuestionsParams{}) },
		"get_question":       func() (any, error) { return c.GetQuestion(ctx, GetQuestionParams{}) },
		"get_dataset_schema": func() (any, error) { return c.GetDatasetSchema(ctx, 1, 0) },
		"run_code":           func() (any, error) { return c.RunCode(ctx, 1, "", CodeTypeSQL) },
		"check_solution":     func() (any, error) { return c.CheckSolution(ctx, CheckSolutionParams{CodeType: CodeTypeSQL}) },
		"run_function_tests": func() (any, error) {
			return c.RunFunctionTests(ctx, RunFunctionTestsParams{QuestionType: "algorithm", TestID: new(1)})
		},
		"check_function_solution": func() (any, error) {
			return c.CheckFunctionSolution(ctx, CheckFunctionSolutionParams{QuestionType: "algorithm"})
		},
		"get_my_progress": func() (any, error) { return c.GetMyProgress(ctx, "") },
		"get_my_attempts": func() (any, error) { return c.GetMyAttempts(ctx, GetMyAttemptsParams{}) },
	} {
		got, err := call()
		if !errors.Is(err, want) || !reflect.ValueOf(got).IsNil() {
			t.Errorf("%s: got %v, %v; want nil and the transport error", tool, got, err)
		}
	}
}
