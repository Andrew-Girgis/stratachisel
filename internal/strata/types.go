package strata

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// CodeType is StrataScratch's numeric language identifier.
type CodeType int

const (
	CodeTypeSQL     CodeType = 1 // PostgreSQL
	CodeTypePython  CodeType = 2
	CodeTypeMySQL   CodeType = 3
	CodeTypeR       CodeType = 4
	CodeTypeMSSQL   CodeType = 5
	CodeTypePySpark CodeType = 6
	CodeTypeOracle  CodeType = 7
	CodeTypePolars  CodeType = 8
)

var codeTypes = map[CodeType]struct{ name, ext string }{
	CodeTypeSQL:     {"sql", ".sql"},
	CodeTypePython:  {"python", ".py"},
	CodeTypeMySQL:   {"mysql", ".sql"},
	CodeTypeR:       {"r", ".r"},
	CodeTypeMSSQL:   {"mssql", ".sql"},
	CodeTypePySpark: {"pyspark", ".py"},
	CodeTypeOracle:  {"oracle", ".sql"},
	CodeTypePolars:  {"polars", ".py"},
}

var codeTypeAliases = map[string]CodeType{
	"postgresql": CodeTypeSQL,
	"postgres":   CodeTypeSQL,
	"py":         CodeTypePython,
	"pandas":     CodeTypePython,
	"tsql":       CodeTypeMSSQL,
}

// ParseCodeType resolves a language name or alias, case-insensitively.
func ParseCodeType(s string) (CodeType, error) {
	key := strings.ToLower(strings.TrimSpace(s))
	if ct, ok := codeTypeAliases[key]; ok {
		return ct, nil
	}
	for ct, info := range codeTypes {
		if info.name == key {
			return ct, nil
		}
	}
	return 0, fmt.Errorf("unknown language %q (want sql, python, mysql, r, mssql, pyspark, oracle, or polars)", s)
}

// Valid reports whether c is a language StrataScratch supports.
func (c CodeType) Valid() bool {
	_, ok := codeTypes[c]
	return ok
}

// String returns the canonical language name, e.g. "sql".
func (c CodeType) String() string {
	if info, ok := codeTypes[c]; ok {
		return info.name
	}
	return fmt.Sprintf("CodeType(%d)", int(c))
}

// Extension returns the source file extension with its dot, or "" if c is not valid.
func (c CodeType) Extension() string {
	return codeTypes[c].ext
}

// Question types, as the API names them.
const (
	QuestionTypeEducational = "educational" // shown as "Analytical" on the site
	QuestionTypeTechnical   = "technical"   // shown as "Concept" on the site
	QuestionTypeVisual      = "visual"
	QuestionTypeAlgorithm   = "algorithm"
	QuestionTypeMLCoding    = "ml_coding"
	QuestionTypeStatsCoding = "stats_coding"
)

// NormalizeQuestionType resolves a question type or alias, case-insensitively,
// to the API's name for it.
func NormalizeQuestionType(s string) (string, error) {
	key := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "-", "_")
	switch key {
	case "analytical":
		return QuestionTypeEducational, nil
	case "concept":
		return QuestionTypeTechnical, nil
	case QuestionTypeEducational, QuestionTypeTechnical, QuestionTypeVisual,
		QuestionTypeAlgorithm, QuestionTypeMLCoding, QuestionTypeStatsCoding:
		return key, nil
	}
	return "", fmt.Errorf("unknown question type %q (want analytical, concept, visual, algorithm, ml_coding, or stats_coding)", s)
}

// IsFunctionType reports whether questions of this type are solved by writing a
// function, which is run with RunFunctionTests and CheckFunctionSolution rather
// than RunCode and CheckSolution.
func IsFunctionType(qtype string) bool {
	normalized, err := NormalizeQuestionType(qtype)
	if err != nil {
		return false
	}
	switch normalized {
	case QuestionTypeAlgorithm, QuestionTypeMLCoding, QuestionTypeStatsCoding:
		return true
	}
	return false
}

// Difficulty is a question's difficulty level.
type Difficulty int

const (
	DifficultyEasy   Difficulty = 1
	DifficultyMedium Difficulty = 2
	DifficultyHard   Difficulty = 3
)

// ParseDifficulty resolves "easy"/"1", "medium"/"2", or "hard"/"3", case-insensitively.
func ParseDifficulty(s string) (Difficulty, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "easy", "1":
		return DifficultyEasy, nil
	case "medium", "2":
		return DifficultyMedium, nil
	case "hard", "3":
		return DifficultyHard, nil
	}
	return 0, fmt.Errorf("unknown difficulty %q (want easy, medium, or hard)", s)
}

func (d Difficulty) String() string {
	switch d {
	case DifficultyEasy:
		return "Easy"
	case DifficultyMedium:
		return "Medium"
	case DifficultyHard:
		return "Hard"
	}
	return fmt.Sprintf("Difficulty(%d)", int(d))
}

// Modes of ML and Stats Coding questions.
const (
	ModeSolve = "solve"
	ModeDebug = "debug"
)

// Values for the WrittenBy field of solution checks.
const (
	// WrittenByUser records the submission in the user's solve history.
	WrittenByUser = "user"
	// WrittenByAssistant checks the code without recording it.
	WrittenByAssistant = "assistant"
)

// Plan describes a user's subscription.
type Plan struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	IsPremium           bool   `json:"is_premium"`
	HasDataProjects     bool   `json:"has_data_projects"`
	HasAIGuidance       bool   `json:"has_ai_guidance"`
	HasAIAccess         bool   `json:"has_ai_access"`
	HasMarimoNotebooks  bool   `json:"has_marimo_notebooks"`
	HasLearningPaths    bool   `json:"has_learning_paths"`
	MockInterviewsQuota int    `json:"mock_interviews_quota"`
}

// User is the authenticated account.
type User struct {
	ID       int    `json:"id"`
	Email    string `json:"email"`
	Username string `json:"username"`
	Plan     Plan   `json:"plan"`
}

// Company is a company that questions are tagged with.
type Company struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// CompanyList is the result of FindCompanies.
type CompanyList struct {
	Query     string    `json:"query"`
	Limit     int       `json:"limit"`
	Companies []Company `json:"companies"`
}

// QuestionSummary is a catalog entry.
type QuestionSummary struct {
	ID            int        `json:"id"`
	Slug          string     `json:"slug"`
	Title         string     `json:"title,omitempty"`
	QuestionShort string     `json:"question_short,omitempty"`
	Difficulty    Difficulty `json:"difficulty"`
	IsFreemium    bool       `json:"is_freemium"`
	Modes         []string   `json:"modes,omitempty"`
	Locked        bool       `json:"locked"`
}

// DisplayTitle returns the best available human-readable title.
func (q QuestionSummary) DisplayTitle() string {
	return displayTitle(q.Title, q.QuestionShort, q.Slug)
}

// UnmarshalJSON accepts IDs sent as strings, as the API does for technical questions.
func (q *QuestionSummary) UnmarshalJSON(data []byte) error {
	type plain QuestionSummary
	aux := struct {
		*plain
		ID flexInt `json:"id"`
	}{plain: (*plain)(q)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	q.ID = int(aux.ID)
	return nil
}

// QuestionList is one page of the catalog. Count is the total across all pages.
type QuestionList struct {
	QuestionType string            `json:"question_type"`
	Count        int               `json:"count"`
	Limit        int               `json:"limit"`
	Offset       int               `json:"offset"`
	Questions    []QuestionSummary `json:"questions"`
}

// Column is a dataset column.
type Column struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Dataset is a table backing an analytical question.
type Dataset struct {
	Name    string   `json:"name"`
	Columns []Column `json:"columns"`
}

// DatasetSchema is the result of GetDatasetSchema.
type DatasetSchema struct {
	QuestionID int       `json:"question_id"`
	CodeType   CodeType  `json:"code_type"`
	Datasets   []Dataset `json:"datasets"`
}

// FunctionTest is a test case of a function-style question.
type FunctionTest struct {
	ID          int    `json:"id"`
	Input       string `json:"input"`
	NamedInput  string `json:"named_input,omitempty"`
	Output      string `json:"output"`
	Description string `json:"description,omitempty"`
	// Public is only sent for Algorithm questions.
	Public bool `json:"public,omitempty"`
}

// StarterCode is the code a function-style question starts from. The API sends
// a plain string for Algorithm questions and an object keyed by framework for
// ML and Stats Coding; exactly one of the fields is set.
type StarterCode struct {
	Raw         string
	ByFramework map[string]string
}

// UnmarshalJSON accepts a string, an object of framework to code, or null.
func (s *StarterCode) UnmarshalJSON(data []byte) error {
	*s = StarterCode{}
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '{' {
		return json.Unmarshal(data, &s.ByFramework)
	}
	return json.Unmarshal(data, &s.Raw)
}

// MarshalJSON writes the same form that was read.
func (s StarterCode) MarshalJSON() ([]byte, error) {
	if s.ByFramework != nil {
		return json.Marshal(s.ByFramework)
	}
	return json.Marshal(s.Raw)
}

// ForFramework returns the starter code for a framework. Code that is not
// framework-specific is returned for any fw. An empty fw picks "numpy", or else
// the first framework alphabetically. An unknown fw returns "".
func (s StarterCode) ForFramework(fw string) string {
	if len(s.ByFramework) == 0 {
		return s.Raw
	}
	if fw == "" {
		if code, ok := s.ByFramework["numpy"]; ok {
			return code
		}
		return s.ByFramework[slices.Min(slices.Collect(maps.Keys(s.ByFramework)))]
	}
	for name, code := range s.ByFramework {
		if strings.EqualFold(name, fw) {
			return code
		}
	}
	return ""
}

// Question is a question's full body. Which fields are set depends on its type.
type Question struct {
	ID            int        `json:"id"`
	Slug          string     `json:"slug"`
	QuestionType  string     `json:"question_type,omitempty"` // only sent for function-style questions
	Title         string     `json:"title,omitempty"`
	QuestionShort string     `json:"question_short,omitempty"`
	Difficulty    Difficulty `json:"difficulty"`
	IsFreemium    bool       `json:"is_freemium"`
	Question      string     `json:"question"`

	// Analytical questions.
	Tables             []string  `json:"tables,omitempty"`
	Datasets           []Dataset `json:"datasets,omitempty"`
	SupportedLanguages []string  `json:"supported_languages,omitempty"`

	// Function-style questions.
	Modes        []string       `json:"modes,omitempty"`
	FunctionName string         `json:"function_name,omitempty"`
	Constraints  string         `json:"constraints,omitempty"`
	Language     string         `json:"language,omitempty"`
	DefaultCode  StarterCode    `json:"default_code,omitzero"`
	Tests        []FunctionTest `json:"tests,omitempty"`
	Hints        []string       `json:"hints,omitempty"`

	// ML and Stats Coding questions. BuggyCode replaces DefaultCode in debug mode.
	Mode           string              `json:"mode,omitempty"`
	Frameworks     []string            `json:"frameworks,omitempty"`
	ParameterNames []string            `json:"parameter_names,omitempty"`
	Functions      map[string][]string `json:"functions,omitempty"`
	BuggyCode      StarterCode         `json:"buggy_code,omitzero"`

	// Set only when the solution was requested.
	Solutions   json.RawMessage `json:"solutions,omitempty"`
	Solution    json.RawMessage `json:"solution,omitempty"`
	Walkthrough json.RawMessage `json:"walkthrough,omitempty"`

	// Raw is the complete payload as received.
	Raw json.RawMessage `json:"-"`
}

// DisplayTitle returns the best available human-readable title.
func (q Question) DisplayTitle() string {
	return displayTitle(q.Title, q.QuestionShort, q.Slug)
}

// Supports reports whether the question can be solved in ct. A question that does
// not name its languages supports all of them.
func (q Question) Supports(ct CodeType) bool {
	return len(q.SupportedLanguages) == 0 || slices.ContainsFunc(q.SupportedLanguages, func(name string) bool {
		supported, err := ParseCodeType(name)
		return err == nil && supported == ct
	})
}

// StarterCode returns the code to begin from: the buggy code in debug mode,
// otherwise the default code.
func (q Question) StarterCode(framework string) string {
	if q.Mode == ModeDebug {
		return q.BuggyCode.ForFramework(framework)
	}
	return q.DefaultCode.ForFramework(framework)
}

// UnmarshalJSON accepts IDs sent as strings, as the API does for technical questions.
func (q *Question) UnmarshalJSON(data []byte) error {
	type plain Question
	aux := struct {
		*plain
		ID flexInt `json:"id"`
	}{plain: (*plain)(q)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	q.ID = int(aux.ID)
	return nil
}

// ResultTable is the output of a query or script. Numbers are json.Number, so
// large integers keep every digit.
type ResultTable struct {
	Index   []any    `json:"index"`
	Columns []string `json:"columns"`
	Data    [][]any  `json:"data"`

	// Value is set instead of the fields above when the code produced something
	// other than a table, such as a single number.
	Value any `json:"-"`
}

// UnmarshalJSON accepts non-tabular values as well as tables, and column labels
// that are not strings, which DataFrames can have.
func (t *ResultTable) UnmarshalJSON(data []byte) error {
	*t = ResultTable{}
	decode := func(v any) error {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		return dec.Decode(v)
	}

	var value any
	if err := decode(&value); err != nil {
		return err
	}
	object, _ := value.(map[string]any)
	if object["columns"] == nil || object["data"] == nil {
		t.Value = value
		return nil
	}

	var aux struct {
		Index   []any   `json:"index"`
		Columns []any   `json:"columns"`
		Data    [][]any `json:"data"`
	}
	if err := decode(&aux); err != nil {
		return err
	}
	t.Index, t.Data = aux.Index, aux.Data
	for _, c := range aux.Columns {
		t.Columns = append(t.Columns, fmt.Sprint(c))
	}
	return nil
}

// MarshalJSON writes the same form that was read.
func (t ResultTable) MarshalJSON() ([]byte, error) {
	if t.Value != nil {
		return json.Marshal(t.Value)
	}
	type plain ResultTable
	return json.Marshal(plain(t))
}

// Execution is the output of running code against a question's datasets. Error
// holds the failure reported by the user's code or query, if any.
type Execution struct {
	Results        *ResultTable `json:"results"`
	Error          string       `json:"error"`
	CapturedOutput string       `json:"captured_output"`
	ExecutionTime  float64      `json:"execution_time"` // seconds
}

// RunCodeResult is the result of RunCode.
type RunCodeResult struct {
	Execution
	InstructionsForAssistant string `json:"instructions_for_assistant,omitempty"`

	// Raw is the complete payload as received.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON accepts the execution fields either at the top level or nested
// under user_results. Nested values win; top-level ones fill any gaps.
func (r *RunCodeResult) UnmarshalJSON(data []byte) error {
	var aux struct {
		Execution
		UserResults              Execution `json:"user_results"`
		InstructionsForAssistant string    `json:"instructions_for_assistant"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	exec := aux.UserResults
	if exec.Results == nil {
		exec.Results = aux.Results
	}
	if exec.Error == "" {
		exec.Error = aux.Error
	}
	if exec.CapturedOutput == "" {
		exec.CapturedOutput = aux.CapturedOutput
	}
	if exec.ExecutionTime == 0 {
		exec.ExecutionTime = aux.ExecutionTime
	}
	*r = RunCodeResult{Execution: exec, InstructionsForAssistant: aux.InstructionsForAssistant}
	return nil
}

// ResultsDiff lists the rows that differ between the user's and author's output.
type ResultsDiff struct {
	MissingAuthorRowsIDs []int `json:"missing_author_rows_ids"`
	MissingUserRowsIDs   []int `json:"missing_user_rows_ids"`
}

// CheckSolutionResult is the result of CheckSolution.
type CheckSolutionResult struct {
	IsCorrect                bool         `json:"is_correct"`
	RecordedAsUserSolution   bool         `json:"recorded_as_user_solution"`
	UserResults              *Execution   `json:"user_results"`
	ResultsDiff              *ResultsDiff `json:"results_diff"`
	Error                    string       `json:"error,omitempty"`
	InstructionsForAssistant string       `json:"instructions_for_assistant,omitempty"`

	// Raw is the complete payload as received.
	Raw json.RawMessage `json:"-"`
}

// FunctionTestResult is the result of RunFunctionTests. Error holds the failure
// raised by the user's code, if any.
type FunctionTestResult struct {
	Input          string `json:"input"`
	ExpectedOutput string `json:"expected_output"`
	UserOutput     string `json:"user_output"`
	Stdout         string `json:"stdout"`
	Error          string `json:"error"`
	Passed         bool   `json:"passed"`

	// Raw is the complete payload as received.
	Raw json.RawMessage `json:"-"`
}

// FailedTest is a test that a function solution did not pass.
type FailedTest struct {
	// ID is only sent for Algorithm questions; it is 0 for ML and Stats Coding.
	ID             int    `json:"id"`
	Input          string `json:"input"`
	ExpectedOutput string `json:"expected_output"`
	UserOutput     string `json:"user_output"`
	// Description, Stdout and Error are only sent for ML and Stats Coding.
	Description string `json:"description,omitempty"`
	Stdout      string `json:"stdout,omitempty"`
	Error       string `json:"error,omitempty"`
}

// CheckFunctionResult is the result of CheckFunctionSolution.
type CheckFunctionResult struct {
	IsCorrect                bool         `json:"is_correct"`
	Error                    string       `json:"error"`
	TestsPassed              int          `json:"tests_passed"`
	TestsTotal               int          `json:"tests_total"`
	FailedTests              []FailedTest `json:"failed_tests"`
	RecordedAsUserSolution   bool         `json:"recorded_as_user_solution"`
	InstructionsForAssistant string       `json:"instructions_for_assistant,omitempty"`

	// Raw is the complete payload as received.
	Raw json.RawMessage `json:"-"`
}

// TypeProgress summarizes activity on one question type.
type TypeProgress struct {
	// TotalAttempts is sent for educational, technical and visual questions.
	TotalAttempts int `json:"total_attempts,omitempty"`
	// TotalSubmissions is sent for algorithm, ML and Stats Coding questions.
	TotalSubmissions   int `json:"total_submissions,omitempty"`
	QuestionsAttempted int `json:"questions_attempted"`
	// QuestionsSolved is nil for technical questions, which are not graded.
	QuestionsSolved *int `json:"questions_solved,omitempty"`
	// LastAttemptAt is an ISO 8601 timestamp, or "" if there is no activity.
	LastAttemptAt string `json:"last_attempt_at"`
}

// Progress is the result of GetMyProgress.
type Progress struct {
	User        User         `json:"user"`
	Since       string       `json:"since"`
	Educational TypeProgress `json:"educational"`
	Technical   TypeProgress `json:"technical"`
	Visual      TypeProgress `json:"visual"`
	Algorithm   TypeProgress `json:"algorithm"`
	MLCoding    TypeProgress `json:"ml_coding"`
	StatsCoding TypeProgress `json:"stats_coding"`
}

// Attempt is a past run or submission.
type Attempt struct {
	ID           int      `json:"id"`
	QuestionID   int      `json:"question_id"`
	QuestionSlug string   `json:"question_slug,omitempty"`
	Created      string   `json:"created"` // ISO 8601
	Code         string   `json:"code"`
	CodeType     CodeType `json:"code_type,omitempty"`
	// IsCorrect is nil when the attempt was run but not graded.
	IsCorrect            *bool  `json:"is_correct"`
	IsSolutionSubmission bool   `json:"is_solution_submission"`
	Error                string `json:"error"`
	Source               string `json:"source,omitempty"`
}

// UnmarshalJSON accepts question IDs sent as strings, as the API does for
// technical questions elsewhere.
func (a *Attempt) UnmarshalJSON(data []byte) error {
	type plain Attempt
	aux := struct {
		*plain
		QuestionID flexInt `json:"question_id"`
	}{plain: (*plain)(a)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	a.QuestionID = int(aux.QuestionID)
	return nil
}

// AttemptList is one page of attempts, most recent first. Unlike
// QuestionList.Count, Count is the number of attempts in this page, not the total.
type AttemptList struct {
	QuestionType string    `json:"question_type"`
	Count        int       `json:"count"`
	Limit        int       `json:"limit"`
	Offset       int       `json:"offset"`
	Attempts     []Attempt `json:"attempts"`
}

// flexInt decodes an integer sent as either a JSON number or a string.
type flexInt int

func (n *flexInt) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	v, err := strconv.Atoi(strings.Trim(string(data), `"`))
	if err != nil {
		return fmt.Errorf("expected an integer, got %s", data)
	}
	*n = flexInt(v)
	return nil
}

func displayTitle(candidates ...string) string {
	for _, s := range candidates {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}
