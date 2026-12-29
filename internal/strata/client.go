// Package strata is a typed client for StrataScratch's MCP tools.
package strata

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/mcp"
)

const codeUpgradeRequired = "upgrade_required"

// ToolCaller invokes MCP tools. *mcp.Client implements it.
type ToolCaller interface {
	CallTool(ctx context.Context, name string, args map[string]any) (*mcp.CallToolResult, error)
}

// Client is a typed StrataScratch client.
type Client struct {
	Caller ToolCaller
}

// NewClient constructs a Client that calls tools through caller.
func NewClient(caller ToolCaller) *Client {
	return &Client{Caller: caller}
}

// UpgradeRequiredError is returned when a question needs a plan the user does not have.
type UpgradeRequiredError struct {
	Tool             string
	Message          string // written for the user; may already contain URL
	URL              string
	RequiredFeatures []string // human-readable, e.g. "Premium subscription"
}

func (e *UpgradeRequiredError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = "this question requires a StrataScratch upgrade"
	}
	if e.URL != "" && !strings.Contains(msg, e.URL) {
		msg += ": " + e.URL
	}
	return msg
}

// ToolError is returned when StrataScratch rejects a call. It is not used for
// errors in the user's code, which are reported in the result's Error field.
type ToolError struct {
	Tool    string
	Code    string // machine-readable, e.g. "not_found"; may be empty
	Message string
}

func (e *ToolError) Error() string {
	parts := []string{e.Tool}
	for _, s := range []string{e.Code, e.Message} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 1 {
		parts = append(parts, "tool call failed")
	}
	return strings.Join(parts, ": ")
}

// WhoAmI returns the authenticated user and their plan.
func (c *Client) WhoAmI(ctx context.Context) (*User, error) {
	var out User
	if _, err := c.call(ctx, "whoami", nil, &out, "id"); err != nil {
		return nil, err
	}
	return &out, nil
}

// FindCompanies searches companies by name substring. An empty name lists
// companies alphabetically; a zero limit uses the server default.
func (c *Client) FindCompanies(ctx context.Context, name string, limit int) (*CompanyList, error) {
	args := toolArgs{}
	setNonZero(args, "name", name)
	setNonZero(args, "limit", limit)
	var out CompanyList
	if _, err := c.call(ctx, "find_companies", args, &out, "companies"); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListQuestionsParams filters the catalog. Zero-valued fields are not sent.
type ListQuestionsParams struct {
	QuestionType string // default educational; aliases accepted
	Difficulty   Difficulty
	CompanyID    int
	CompanyName  string
	IsFreemium   *bool // nil for both free and premium
	Limit        int
	Offset       int
	Mode         string // ML and Stats Coding only
}

// ListQuestions returns one page of the question catalog.
func (c *Client) ListQuestions(ctx context.Context, p ListQuestionsParams) (*QuestionList, error) {
	args := toolArgs{}
	if err := setQuestionType(args, p.QuestionType); err != nil {
		return nil, err
	}
	setNonZero(args, "difficulty", int(p.Difficulty))
	setNonZero(args, "company_id", p.CompanyID)
	setNonZero(args, "company_name", p.CompanyName)
	setPtr(args, "is_freemium", p.IsFreemium)
	setNonZero(args, "limit", p.Limit)
	setNonZero(args, "offset", p.Offset)
	setNonZero(args, "mode", p.Mode)
	var out QuestionList
	if _, err := c.call(ctx, "list_questions", args, &out, "questions"); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetQuestionParams selects a question. Zero-valued optional fields are not sent.
type GetQuestionParams struct {
	QuestionID      int
	QuestionType    string // default educational; aliases accepted
	IncludeSolution bool
	CodeType        CodeType // language of the dataset column types
	Mode            string   // ML and Stats Coding only
	Framework       string   // ML and Stats Coding only
}

// GetQuestion returns a question's full body, or an *UpgradeRequiredError if the
// user's plan does not include it.
func (c *Client) GetQuestion(ctx context.Context, p GetQuestionParams) (*Question, error) {
	args := toolArgs{"question_id": p.QuestionID}
	if err := setQuestionType(args, p.QuestionType); err != nil {
		return nil, err
	}
	setNonZero(args, "include_solution", p.IncludeSolution)
	setNonZero(args, "code_type", int(p.CodeType))
	setNonZero(args, "mode", p.Mode)
	setNonZero(args, "framework", p.Framework)
	var out Question
	raw, err := c.call(ctx, "get_question", args, &out, "id")
	if err != nil {
		return nil, err
	}
	out.Raw = raw
	return &out, nil
}

// GetDatasetSchema returns the tables behind an analytical question. A zero
// codeType uses the server default (SQL).
func (c *Client) GetDatasetSchema(ctx context.Context, questionID int, codeType CodeType) (*DatasetSchema, error) {
	args := toolArgs{"question_id": questionID}
	setNonZero(args, "code_type", int(codeType))
	var out DatasetSchema
	if _, err := c.call(ctx, "get_dataset_schema", args, &out, "datasets"); err != nil {
		return nil, err
	}
	return &out, nil
}

// RunCode executes code against an analytical question's datasets without
// grading it. StrataScratch records the run in the user's attempt history.
func (c *Client) RunCode(ctx context.Context, questionID int, code string, codeType CodeType) (*RunCodeResult, error) {
	if err := requireCodeType(codeType); err != nil {
		return nil, err
	}
	args := toolArgs{"question_id": questionID, "code": code, "code_type": int(codeType)}
	var out RunCodeResult
	raw, err := c.call(ctx, "run_code", args, &out, "user_results", "results", "captured_output", "execution_time")
	if err != nil {
		return nil, err
	}
	out.Raw = raw
	return &out, nil
}

// CheckSolutionParams is a submission for an analytical question.
type CheckSolutionParams struct {
	QuestionID int
	Code       string
	CodeType   CodeType
	// WrittenBy is WrittenByUser or WrittenByAssistant. Only WrittenByUser is
	// recorded in the user's history; empty is checked but not recorded.
	WrittenBy string
}

// CheckSolution grades code for an analytical question.
func (c *Client) CheckSolution(ctx context.Context, p CheckSolutionParams) (*CheckSolutionResult, error) {
	if err := requireCodeType(p.CodeType); err != nil {
		return nil, err
	}
	args := toolArgs{"question_id": p.QuestionID, "code": p.Code, "code_type": int(p.CodeType)}
	if err := setWrittenBy(args, p.WrittenBy); err != nil {
		return nil, err
	}
	var out CheckSolutionResult
	raw, err := c.call(ctx, "check_solution", args, &out, "is_correct", "user_results")
	if err != nil {
		return nil, err
	}
	out.Raw = raw
	return &out, nil
}

// RunFunctionTestsParams runs a function on one test. Set exactly one of TestID
// and TestInput.
type RunFunctionTestsParams struct {
	QuestionID   int
	QuestionType string // algorithm, ml_coding, or stats_coding
	Code         string
	TestID       *int
	TestInput    string // written like the question's own test inputs
	Framework    string // ML and Stats Coding only
	Mode         string // ML and Stats Coding only
}

// RunFunctionTests runs a function-style solution on one test, without grading
// or recording it.
func (c *Client) RunFunctionTests(ctx context.Context, p RunFunctionTestsParams) (*FunctionTestResult, error) {
	if (p.TestID == nil) == (p.TestInput == "") {
		return nil, errors.New("set exactly one of a test ID and a test input")
	}
	args, err := functionArgs(p.QuestionID, p.QuestionType, p.Code, p.Framework, p.Mode)
	if err != nil {
		return nil, err
	}
	setPtr(args, "test_id", p.TestID)
	setNonZero(args, "test_input", p.TestInput)
	var out FunctionTestResult
	raw, err := c.call(ctx, "run_function_tests", args, &out, "passed")
	if err != nil {
		return nil, err
	}
	out.Raw = raw
	return &out, nil
}

// CheckFunctionSolutionParams is a submission for a function-style question.
type CheckFunctionSolutionParams struct {
	QuestionID   int
	QuestionType string // algorithm, ml_coding, or stats_coding
	Code         string
	// WrittenBy is WrittenByUser or WrittenByAssistant. Only WrittenByUser is
	// recorded in the user's history; empty is checked but not recorded.
	WrittenBy string
	Framework string // ML and Stats Coding only
	Mode      string // ML and Stats Coding only
}

// CheckFunctionSolution grades a function-style solution on all of its tests.
func (c *Client) CheckFunctionSolution(ctx context.Context, p CheckFunctionSolutionParams) (*CheckFunctionResult, error) {
	args, err := functionArgs(p.QuestionID, p.QuestionType, p.Code, p.Framework, p.Mode)
	if err != nil {
		return nil, err
	}
	if err := setWrittenBy(args, p.WrittenBy); err != nil {
		return nil, err
	}
	var out CheckFunctionResult
	raw, err := c.call(ctx, "check_function_solution", args, &out, "is_correct")
	if err != nil {
		return nil, err
	}
	out.Raw = raw
	return &out, nil
}

// GetMyProgress summarizes the user's activity by question type. since is an
// ISO 8601 date or datetime; empty covers all time.
func (c *Client) GetMyProgress(ctx context.Context, since string) (*Progress, error) {
	args := toolArgs{}
	setNonZero(args, "since", since)
	var out Progress
	if _, err := c.call(ctx, "get_my_progress", args, &out, "user"); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetMyAttemptsParams filters attempts. Zero-valued fields are not sent.
type GetMyAttemptsParams struct {
	QuestionType string // default educational; aliases accepted
	QuestionID   int
	IsCorrect    *bool
	Since        string // ISO 8601
	Limit        int
	Offset       int
}

// GetMyAttempts returns one page of the user's attempts, most recent first.
func (c *Client) GetMyAttempts(ctx context.Context, p GetMyAttemptsParams) (*AttemptList, error) {
	args := toolArgs{}
	if err := setQuestionType(args, p.QuestionType); err != nil {
		return nil, err
	}
	setNonZero(args, "question_id", p.QuestionID)
	setPtr(args, "is_correct", p.IsCorrect)
	setNonZero(args, "since", p.Since)
	setNonZero(args, "limit", p.Limit)
	setNonZero(args, "offset", p.Offset)
	var out AttemptList
	if _, err := c.call(ctx, "get_my_attempts", args, &out, "attempts"); err != nil {
		return nil, err
	}
	return &out, nil
}

type toolArgs = map[string]any

func setNonZero[T comparable](args toolArgs, key string, value T) {
	var zero T
	if value != zero {
		args[key] = value
	}
}

func setPtr[T any](args toolArgs, key string, value *T) {
	if value != nil {
		args[key] = *value
	}
}

func setQuestionType(args toolArgs, qtype string) error {
	if qtype == "" {
		return nil
	}
	normalized, err := NormalizeQuestionType(qtype)
	if err != nil {
		return err
	}
	args["question_type"] = normalized
	return nil
}

func setWrittenBy(args toolArgs, writtenBy string) error {
	switch writtenBy {
	case "":
	case WrittenByUser, WrittenByAssistant:
		args["written_by"] = writtenBy
	default:
		return fmt.Errorf("invalid written_by %q (want %q or %q)", writtenBy, WrittenByUser, WrittenByAssistant)
	}
	return nil
}

func requireCodeType(ct CodeType) error {
	if !ct.Valid() {
		return fmt.Errorf("invalid code type %d", int(ct))
	}
	return nil
}

func functionArgs(questionID int, qtype, code, framework, mode string) (toolArgs, error) {
	if !IsFunctionType(qtype) {
		return nil, fmt.Errorf("question type %q does not use function tests (want algorithm, ml_coding, or stats_coding)", qtype)
	}
	args := toolArgs{"question_id": questionID, "code": code}
	if err := setQuestionType(args, qtype); err != nil {
		return nil, err
	}
	setNonZero(args, "framework", framework)
	setNonZero(args, "mode", mode)
	return args, nil
}

// call invokes a tool and decodes its JSON payload into out, returning the raw
// payload. resultKeys are top-level keys that identify a successful payload: the
// API reports most failures as an ordinary result with an "error" key, but also
// uses "error" inside successful results for failures in the user's code.
func (c *Client) call(ctx context.Context, tool string, args toolArgs, out any, resultKeys ...string) (json.RawMessage, error) {
	res, err := c.Caller.CallTool(ctx, tool, args)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("%s: empty tool result", tool)
	}

	payload := payloadOf(res)
	var fields map[string]json.RawMessage
	jsonErr := json.Unmarshal(payload, &fields)

	if res.IsError {
		if jsonErr == nil {
			return nil, failure(tool, payload, fields)
		}
		return nil, textFailure(tool, string(payload))
	}
	if jsonErr != nil {
		return nil, fmt.Errorf("decode %s response: %w (body: %s)", tool, jsonErr, truncate(string(payload), 200))
	}
	if !isResult(fields, resultKeys) {
		return nil, failure(tool, payload, fields)
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return nil, fmt.Errorf("decode %s response: %w", tool, err)
	}
	return payload, nil
}

// payloadOf returns the structured content if it is an object, else the text content.
func payloadOf(res *mcp.CallToolResult) json.RawMessage {
	if s := bytes.TrimSpace(res.StructuredContent); len(s) > 0 && s[0] == '{' {
		return json.RawMessage(s)
	}
	return json.RawMessage(strings.TrimSpace(res.Text()))
}

func isResult(fields map[string]json.RawMessage, resultKeys []string) bool {
	// A locked question may be described without its body.
	if _, hasBody := fields["question"]; isTrue(fields["locked"]) && !hasBody {
		return false
	}
	for _, key := range resultKeys {
		if _, ok := fields[key]; ok {
			return true
		}
	}
	return false
}

// failure converts a payload that is not a result into a typed error.
func failure(tool string, payload json.RawMessage, fields map[string]json.RawMessage) error {
	str := func(key string) string {
		var s string
		_ = json.Unmarshal(fields[key], &s) // a non-string value is treated as absent
		return s
	}
	code, message := str("error"), str("message")

	if code == codeUpgradeRequired || isTrue(fields[codeUpgradeRequired]) || isTrue(fields["locked"]) {
		e := &UpgradeRequiredError{Tool: tool, Message: message, URL: str("upgrade_url")}
		if e.URL == "" {
			e.URL = str("url")
		}
		_ = json.Unmarshal(fields["required_features_human"], &e.RequiredFeatures)
		return e
	}
	if code == "" && message == "" {
		message = "unexpected response: " + truncate(string(payload), 200)
	}
	return &ToolError{Tool: tool, Code: code, Message: message}
}

// textFailure converts a plain-text tool error into a typed error.
func textFailure(tool, text string) error {
	if !strings.Contains(text, codeUpgradeRequired) {
		return &ToolError{Tool: tool, Message: text}
	}
	e := &UpgradeRequiredError{Tool: tool, Message: text}
	for word := range strings.FieldsSeq(text) {
		if strings.HasPrefix(word, "https://") {
			e.URL = strings.TrimRight(word, `.,;)"'`)
			break
		}
	}
	return e
}

func isTrue(raw json.RawMessage) bool {
	return string(raw) == "true"
}

func truncate(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}
