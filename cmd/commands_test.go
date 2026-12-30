package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Andrew-Girgis/stratachisel/internal/auth"
	"github.com/Andrew-Girgis/stratachisel/internal/config"
	"github.com/Andrew-Girgis/stratachisel/internal/editor"
	"github.com/Andrew-Girgis/stratachisel/internal/mcp"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/Andrew-Girgis/stratachisel/internal/workspace"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
)

type toolCall struct {
	name string
	args map[string]any
}

// fakeCaller answers each tool with a canned payload, or an error for tools
// that a test did not expect to be called.
type fakeCaller struct {
	payloads map[string]string
	err      error
	calls    []toolCall
	closed   int
}

func (f *fakeCaller) CallTool(_ context.Context, name string, args map[string]any) (*mcp.CallToolResult, error) {
	f.calls = append(f.calls, toolCall{name, args})
	if f.err != nil {
		return nil, f.err
	}
	payload, ok := f.payloads[name]
	if !ok {
		return nil, fmt.Errorf("unexpected call of %s", name)
	}
	return &mcp.CallToolResult{Content: []mcp.ContentItem{{Type: "text", Text: payload}}}, nil
}

func (f *fakeCaller) Close(context.Context) error {
	f.closed++
	return nil
}

// harness runs commands against a fake server in temporary folders.
type harness struct {
	t         *testing.T
	fake      *fakeCaller
	configDir string
	workspace string

	stdin  string
	tty    bool // all streams are terminals
	width  int
	opened []editor.OpenTarget
	editor editor.CommandSpec
}

func newHarness(t *testing.T, payloads map[string]string) *harness {
	t.Helper()
	dir := t.TempDir()
	h := &harness{
		t:         t,
		fake:      &fakeCaller{payloads: payloads},
		configDir: filepath.Join(dir, "config"),
		workspace: filepath.Join(dir, "workspace"),
	}
	for name, value := range map[string]string{
		"STRATACHISEL_CONFIG_DIR": h.configDir,
		config.EnvWorkspace:       h.workspace,
		config.EnvEditor:          "",
		config.EnvLang:            "",
		envCDFile:                 "",
		"HOME":                    dir,
		"VISUAL":                  "",
		"EDITOR":                  os.Args[0], // an executable that exists everywhere
		"NO_COLOR":                "",
		"TERM":                    "xterm",
	} {
		t.Setenv(name, value)
	}
	t.Chdir(dir)
	return h
}

type output struct {
	stdout, stderr string
	err            error
}

func (h *harness) run(args ...string) output {
	h.t.Helper()
	h.fake.calls = nil
	a := newApp()
	a.newCaller = func(*app) (strata.ToolCaller, error) { return h.fake, nil }
	a.openEditor = func(spec editor.CommandSpec, target editor.OpenTarget) error {
		h.editor = spec
		h.opened = append(h.opened, target)
		return nil
	}
	a.terminal = func(any) (int, bool) { return h.width, h.tty }

	var stdout, stderr bytes.Buffer
	root := a.rootCmd()
	root.SetArgs(args)
	root.SetIn(strings.NewReader(h.stdin))
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := friendlyError(root.ExecuteContext(h.t.Context()))
	if strings.Contains(stdout.String()+stderr.String(), "Usage:") {
		h.t.Errorf("%v printed its usage", args)
	}
	return output{stdout.String(), stderr.String(), err}
}

// ok runs a command that must succeed.
func (h *harness) ok(args ...string) output {
	h.t.Helper()
	out := h.run(args...)
	if out.err != nil {
		h.t.Fatalf("%v: %v\nstderr: %s", args, out.err, out.stderr)
	}
	return out
}

// fails runs a command that must fail with an error containing want.
func (h *harness) fails(want string, args ...string) output {
	h.t.Helper()
	out := h.run(args...)
	if out.err == nil || !strings.Contains(out.err.Error(), want) {
		h.t.Errorf("%v: error = %v, want one containing %q", args, out.err, want)
	}
	return out
}

// called checks that the last command made exactly one call.
func (h *harness) called(name string, args map[string]any) {
	h.t.Helper()
	if len(h.fake.calls) != 1 {
		h.t.Fatalf("calls = %v, want one of %s", h.fake.calls, name)
	}
	got := h.fake.calls[0]
	if got.name != name || !(len(got.args) == 0 && len(args) == 0 || reflect.DeepEqual(got.args, args)) {
		h.t.Errorf("called %s %#v\nwant   %s %#v", got.name, got.args, name, args)
	}
}

func (h *harness) notCalled() {
	h.t.Helper()
	if len(h.fake.calls) != 0 {
		h.t.Errorf("unexpected calls: %v", h.fake.calls)
	}
}

// open scaffolds a question and returns its folder.
func (h *harness) open(args ...string) string {
	h.t.Helper()
	out := h.ok(append([]string{"open", "--json"}, args...)...)
	return decode[struct {
		ProblemDir string `json:"problem_dir"`
	}](h.t, out.stdout).ProblemDir
}

func decode[T any](t *testing.T, s string) (v T) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, s)
	}
	return v
}

func contains(t *testing.T, s string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
}

func lacks(t *testing.T, s string, unwanted ...string) {
	t.Helper()
	for _, text := range unwanted {
		if strings.Contains(s, text) {
			t.Errorf("unexpected %q in:\n%s", text, s)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const (
	analyticalQuestion = `{"id":2005,"slug":"2005-share-of-active-users","question_short":"Share of Active Users",
		"difficulty":2,"is_freemium":true,"question":"-- Calculate the share.","tables":["fb_active_users"],
		"datasets":[{"name":"fb_active_users","columns":[{"name":"user_id","type":"bigint"},{"name":"status","type":"text"}]}],
		"supported_languages":["sql","python","polars"]}`
	algorithmQuestion = `{"id":10395,"slug":"10395-rearrange","question_type":"algorithm","title":"Rearrange","difficulty":3,
		"is_freemium":false,"function_name":"modify_array","constraints":"- ints only","language":"python",
		"question":"Rearrange the array.","default_code":"def modify_array(arr):\r\n    \"\"\" doc \"\"\"",
		"tests":[{"id":7,"input":"[2, 1]","output":"[1, 2]","description":"Two","public":true},{"id":8,"input":"[]","output":"[]"}],
		"hints":["SPOILER-ONE","SPOILER-TWO","SPOILER-LAST"]}`
	statsQuestion = `{"id":10662,"slug":"10662-z-test","question_type":"stats_coding","title":"z-Test","difficulty":1,
		"is_freemium":true,"modes":["solve","debug"],"function_name":"z_test","mode":"debug","frameworks":["numpy"],
		"parameter_names":["x1","n1"],"question":"Test it.","buggy_code":{"numpy":"def z_test(x1, n1):\n    return 1"},
		"tests":[{"id":3,"input":"1, 2","named_input":"x1 = 1, n1 = 2","output":"[0]"}],"hints":["SPOILER-ONLY"]}`
)

func questionPayload(q string) map[string]string { return map[string]string{"get_question": q} }

const catalog = `{"question_type":"educational","count":71,"limit":3,"offset":0,"questions":[
	{"id":2005,"slug":"2005-x","question_short":"Share of Active Users","difficulty":2,"is_freemium":true,"locked":false},
	{"id":514,"slug":"514-x","question_short":"Marketing","difficulty":3,"is_freemium":false,"locked":true},
	{"id":99,"slug":"99-x","question_short":"Hotel <Stays>","difficulty":1,"is_freemium":false,"locked":false}]}`

func TestList(t *testing.T) {
	h := newHarness(t, map[string]string{"list_questions": catalog, "get_question": analyticalQuestion})
	h.open("2005")

	out := h.ok("list", "-n", "3", "-c", "O'Neil & co", "--free")
	h.called("list_questions", map[string]any{
		"question_type": "educational", "company_name": "O'Neil & co", "is_freemium": true, "limit": 3,
	})
	want := `Analytical questions (1–3 of 71)

  ID  DIFF    ACCESS   LOCAL  TITLE
2005  Medium  Free     ●      Share of Active Users
 514  Hard    Locked          Marketing
  99  Easy    Premium         Hotel <Stays>

Next page: stratachisel list --company 'O'\''Neil & co' --free --limit 3 --offset 3
Start one: stratachisel open <id>
`
	if out.stdout != want {
		t.Errorf("list printed:\n%s\nwant:\n%s", out.stdout, want)
	}

	h.ok("list", "-t", "ml-coding", "-d", "HARD", "--premium", "--mode", "debug", "--company-id", "22", "--offset", "40")
	h.called("list_questions", map[string]any{
		"question_type": "ml_coding", "difficulty": 3, "is_freemium": false, "mode": "debug", "company_id": 22, "limit": 20, "offset": 40,
	})

	out = h.ok("list", "--json")
	got := decode[strata.QuestionList](t, out.stdout)
	if got.Count != 71 || len(got.Questions) != 3 || got.Questions[1].Locked != true {
		t.Errorf("list --json = %+v", got)
	}
	contains(t, out.stdout, "Hotel <Stays>") // not HTML-escaped
	if h.fake.closed == 0 {
		t.Error("the session was not closed")
	}
}

func TestListLastPageAndEmpty(t *testing.T) {
	h := newHarness(t, map[string]string{"list_questions": `{"count":1,"questions":[{"id":"7","slug":"7-a","question_short":"A","difficulty":1}]}`})
	out := h.ok("list", "-t", "concept")
	contains(t, out.stdout, "Concept questions (1–1 of 1)", "stratachisel show <id> --type concept")
	lacks(t, out.stdout, "Next page")

	h.fake.payloads["list_questions"] = `{"count":0,"questions":[]}`
	contains(t, h.ok("list", "-t", "visual").stdout, "No Visual questions match.")
	h.fake.payloads["list_questions"] = `{"count":5,"questions":[]}`
	contains(t, h.ok("list", "--offset", "9").stdout, "No Analytical questions after the first 5.")
}

func TestInvalidFlagsAreNotSent(t *testing.T) {
	h := newHarness(t, nil)
	for _, tc := range []struct{ want, args string }{
		{"exclude each other", "list --free --premium"},
		{"unknown question type", "list --type bogus"},
		{"unknown difficulty", "list --difficulty 4"},
		{"between 1 and 100", "list --limit 0"},
		{"between 1 and 100", "list --limit 101"},
		{"must not be negative", "list --offset -1"},
		{"--mode is only for", "list --mode debug"},
		{"unknown mode", "list --type ml_coding --mode fix"},
		{"unknown flag: --bogus\nSee `stratachisel list --help`", "list --bogus"},
		{"between 1 and 100", "companies --limit 0"},
		{"invalid question ID", "show abc"},
		{"invalid question ID", "open 0"},
		{"unknown language", "open 1 --lang ruby"},
		{"--mode is only for", "open 1 --mode debug"},
		{"exclude each other", "run 1 --test-id 1 --input 2"},
		{"does not match --id", "submit 1 --id 2"},
		{"neither a question ID nor a file", "run missing.sql"},
		{"not inside a StrataScratch problem folder", "run"},
		{"not inside a StrataScratch problem folder", "submit"},
		{"not inside a StrataScratch problem folder", "show"},
		{"not inside a StrataScratch problem folder", "hint"},
		{"no local folder", "submit 1"},
		{"no local folder", "reset 1 --yes"},
		{"exclude each other", "hint 1 --all --level 2"},
		{"invalid --since", "progress --since yesterday"},
		{"invalid --correct", "attempts --correct maybe"},
		{"unknown command", "bogus"},
	} {
		h.fails(tc.want, strings.Fields(tc.args)...)
		h.notCalled()
	}
}

func TestCompanies(t *testing.T) {
	h := newHarness(t, map[string]string{"find_companies": `{"query":"goo","limit":20,"companies":[{"id":22,"name":"Google"},{"id":361,"name":"Google DeepMind"}]}`})
	out := h.ok("companies", "goo")
	h.called("find_companies", map[string]any{"name": "goo", "limit": 20})
	contains(t, out.stdout, " ID  COMPANY\n 22  Google\n361  Google DeepMind\n", "Filter with: stratachisel list --company-id <id>")
	contains(t, h.ok("companies", "-n", "2").stdout, "Only the first 2")
	h.called("find_companies", map[string]any{"limit": 2})

	if got := decode[strata.CompanyList](t, h.ok("companies", "goo", "--json").stdout); len(got.Companies) != 2 {
		t.Errorf("companies --json = %+v", got)
	}
	h.fake.payloads["find_companies"] = `{"companies":[]}`
	contains(t, h.ok("companies", "zzz").stdout, `No companies match "zzz".`)
}

func TestShowByID(t *testing.T) {
	h := newHarness(t, questionPayload(analyticalQuestion))
	out := h.ok("show", "2005", "--lang", "python")
	h.called("get_question", map[string]any{"question_id": 2005, "question_type": "educational", "code_type": 2})
	contains(t, out.stdout, "Share of Active Users\n#2005 · Medium · Analytical · python · Free\n\nCalculate the share.\n",
		"fb_active_users\nCOLUMN   TYPE\nuser_id  bigint\n", "sql, python, polars", "Start it: stratachisel open 2005")
	lacks(t, out.stdout, "Local:", "Hints available")
}

func TestShowHasNoSpoilers(t *testing.T) {
	withSolution := strings.Replace(algorithmQuestion, `"hints"`, `"solution":"SPOILER-SOLUTION","walkthrough":"SPOILER-WALK","hints"`, 1)
	h := newHarness(t, questionPayload(withSolution))

	out := h.ok("show", "10395", "--type", "algorithm")
	h.called("get_question", map[string]any{"question_id": 10395, "question_type": "algorithm"})
	contains(t, out.stdout, "Hard · Algorithm · python · Premium", "Constraints\n- ints only", "def modify_array(arr)\n",
		"Test 7\nTwo\nInput: [2, 1]\nOutput: [1, 2]", "Hints available: 3 (run stratachisel hint 10395 --type algorithm)")
	lacks(t, out.stdout, "SPOILER")

	out = h.ok("show", "10395", "--type", "algorithm", "--json")
	lacks(t, out.stdout, "SPOILER")
	if got := decode[map[string]any](t, out.stdout); got["hints_available"] != 3.0 || got["title"] != "Rearrange" {
		t.Errorf("show --json = %v", got)
	}
}

func TestShowFromFolder(t *testing.T) {
	h := newHarness(t, questionPayload(statsQuestion))
	dir := h.open("10662", "--type", "stats_coding", "--mode", "debug")
	h.called("get_question", map[string]any{"question_id": 10662, "question_type": "stats_coding", "mode": "debug"})

	sub := filepath.Join(dir, "notes")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	out := h.ok("show")
	h.called("get_question", map[string]any{"question_id": 10662, "question_type": "stats_coding", "mode": "debug", "framework": "numpy"})
	contains(t, out.stdout, "Local: "+dir, "python (numpy), debug mode", "def z_test(x1, n1)", "Input: x1 = 1, n1 = 2",
		"Modes: solve, debug", "Hints available: 1 (run stratachisel hint)")
	lacks(t, out.stdout, "SPOILER", "Start it")

	// Outside of the folder, the type and mode still come from it.
	t.Chdir(t.TempDir())
	h.ok("show", "10662", "--mode", "solve")
	h.called("get_question", map[string]any{"question_id": 10662, "question_type": "stats_coding", "mode": "solve", "framework": "numpy"})
}

func TestQuestionErrors(t *testing.T) {
	h := newHarness(t, questionPayload(`{"error":"not_found","question_id":10395}`))
	h.fails("there is no Analytical question 10395; if it is of another type, give its --type", "show", "10395")

	h.fake.payloads = questionPayload(`{"error":"upgrade_required","message":"This question is part of Premium.","upgrade_url":"https://example.com/pricing"}`)
	out := h.fails("This question is part of Premium.: https://example.com/pricing", "open", "514")
	contains(t, out.err.Error(), "needs a StrataScratch upgrade", "stratachisel list --free")
	if _, err := os.Stat(h.workspace); !errors.Is(err, os.ErrNotExist) {
		t.Error("a locked question should not create the workspace")
	}

	h.fake.err = fmt.Errorf("MCP initialize: %w", auth.ErrNotLoggedIn)
	if out := h.run("show", "1"); out.err != auth.ErrNotLoggedIn {
		t.Errorf("error = %v", out.err)
	}
	h.fake.err = fmt.Errorf("MCP initialize: %w", mcp.ErrUnauthorized)
	h.fails("run `stratachisel login` again", "show", "1")
}

func TestOpenNoEditor(t *testing.T) {
	h := newHarness(t, questionPayload(analyticalQuestion))
	cdFile := filepath.Join(h.t.TempDir(), "cd")
	t.Setenv(envCDFile, cdFile)
	out := h.ok("open", "2005", "--no-editor")
	dir := filepath.Join(h.workspace, "2005-share-of-active-users")
	if out.stdout != "" {
		t.Errorf("stdout should stay clean, got %q", out.stdout)
	}
	contains(t, out.stderr, dir, "problem.md", "solution.sql (created)")
	contains(t, readFile(t, filepath.Join(dir, "problem.md")), "# Share of Active Users")
	contains(t, readFile(t, filepath.Join(dir, "solution.sql")), "-- Share of Active Users")
	contains(t, readFile(t, filepath.Join(h.workspace, "AGENTS.md")), "Socratic")
	if got := readFile(t, cdFile); got != dir {
		t.Errorf("%s = %q, want %q", envCDFile, got, dir)
	}
	if len(h.opened) != 0 {
		t.Error("an editor was opened")
	}
}

func TestOpenJSONAndVariantChange(t *testing.T) {
	h := newHarness(t, questionPayload(analyticalQuestion))
	t.Setenv(config.EnvLang, "python")
	out := h.ok("open", "2005", "--json", "--editor", "vim")
	dir := filepath.Join(h.workspace, "2005-share-of-active-users")
	want := map[string]any{
		"question_id": 2005.0, "language": "python", "problem_dir": dir, "problem_path": filepath.Join(dir, "problem.md"),
		"solution_path": filepath.Join(dir, "solution.py"), "solution_status": "created", "variant_changed": false,
	}
	if got := decode[map[string]any](t, out.stdout); !reflect.DeepEqual(got, want) {
		t.Errorf("open --json = %v\nwant %v", got, want)
	}
	if out.stderr != "" || len(h.opened) != 0 {
		t.Errorf("stderr = %q, opened = %v", out.stderr, h.opened)
	}

	solution := writeFile(t, filepath.Join(dir, "solution.py"), "my pandas code")
	out = h.ok("open", "2005", "--json", "--lang", "polars")
	if got := decode[map[string]any](t, out.stdout); got["variant_changed"] != true || got["solution_status"] != "preserved" {
		t.Errorf("open --json = %v", got)
	}
	contains(t, out.stderr, "Warning: solution.py was started for python", "now set to polars", "stratachisel reset 2005")
	if got := readFile(t, solution); got != "my pandas code" {
		t.Errorf("solution = %q", got)
	}

	// The language now comes from the folder rather than the configuration.
	out = h.ok("open", "2005", "--no-editor", "--force")
	h.called("get_question", map[string]any{"question_id": 2005, "question_type": "educational", "code_type": 8})
	contains(t, out.stderr, "solution.py (overwritten)")
	lacks(t, out.stderr, "Warning")
	contains(t, readFile(t, solution), "import polars")
}

func TestOpenEditor(t *testing.T) {
	h := newHarness(t, questionPayload(analyticalQuestion))
	h.ok("open", "2005")
	h.ok("edit", "2005", "--no-split", "--editor", os.Args[0]+" --wait")
	if len(h.opened) != 2 || !h.opened[0].SplitProblem || h.opened[1].SplitProblem {
		t.Fatalf("opened = %+v", h.opened)
	}
	if got := h.opened[0].SolutionPath; filepath.Base(got) != "solution.sql" {
		t.Errorf("opened %s", got)
	}
	if !slices.Equal(h.editor.Args, []string{"--wait"}) {
		t.Errorf("editor = %+v", h.editor)
	}
	h.fails("not available in oracle", "open", "2005", "--lang", "oracle")
}

const runTable = `{"user_results":{"results":{"index":[0,1],"columns":["name","total"],"data":[["Ann",12345678901234567890],[null,5]]},
	"error":null,"captured_output":"hi\u001b[31m\nthere","execution_time":0.0052},"instructions_for_assistant":"be nice"}`

func TestRunAnalytical(t *testing.T) {
	h := newHarness(t, map[string]string{"get_question": analyticalQuestion, "run_code": runTable})
	dir := h.open("2005")
	writeFile(t, filepath.Join(dir, "solution.sql"), "SELECT 1")
	want := `Ran in 5.2 ms

Stdout:
  hi[31m
  there

#  name                 total
0  Ann   12345678901234567890
1  NULL                     5

2 rows
`
	t.Chdir(dir)
	for _, args := range [][]string{{"run"}, {"run", "2005"}, {"run", "solution.sql"}, {"run", "--id", "2005"}} {
		if out := h.ok(args...); out.stdout != want {
			t.Errorf("%v printed:\n%s\nwant:\n%s", args, out.stdout, want)
		}
		h.called("run_code", map[string]any{"question_id": 2005, "code": "SELECT 1", "code_type": 1})
	}
	contains(t, h.ok("run", "--json").stdout, `"instructions_for_assistant": "be nice"`, "12345678901234567890")
	h.fails("only for algorithm", "run", "--test-id", "1")

	h.fake.payloads["run_code"] = `{"user_results":{"results":13.5,"error":null,"execution_time":2.5}}`
	if got := h.ok("run").stdout; got != "Ran in 2.50 s\n\n13.5\n" {
		t.Errorf("scalar result printed %q", got)
	}
	h.fake.payloads["run_code"] = `{"user_results":{"results":null,"error":"syntax error at x\nLINE 1: x\n\n[SQL: x]\n(Background on this error at: https://sqlalche.me)"}}`
	out := h.ok("run")
	contains(t, out.stdout, "ERROR", "syntax error at x\nLINE 1: x\n")
	lacks(t, out.stdout, "sqlalche.me", "[SQL:")
}

func TestRunCapsRows(t *testing.T) {
	var rows []string
	for i := range 60 {
		rows = append(rows, fmt.Sprintf("[%d]", i+1000))
	}
	h := newHarness(t, map[string]string{
		"get_question": analyticalQuestion,
		"run_code":     `{"user_results":{"results":{"columns":["n"],"data":[` + strings.Join(rows, ",") + `]}}}`,
	})
	h.open("2005")
	out := h.ok("run", "2005")
	contains(t, out.stdout, "1049", "... and 10 more rows (see them with --all or --json)")
	lacks(t, out.stdout, "1050")
	out = h.ok("run", "2005", "--all")
	contains(t, out.stdout, "1059", "60 rows")
}

func TestRunFile(t *testing.T) {
	h := newHarness(t, map[string]string{"get_question": analyticalQuestion, "run_code": runTable})
	stray := writeFile(t, filepath.Join(t.TempDir(), "scratch.py"), "x = 1")
	h.fails("with --id", "run", stray)
	h.ok("run", stray, "--id", "2005")
	h.called("run_code", map[string]any{"question_id": 2005, "code": "x = 1", "code_type": 2})
	h.ok("run", stray, "--id", "2005", "--lang", "pyspark")
	h.called("run_code", map[string]any{"question_id": 2005, "code": "x = 1", "code_type": 6})

	dir := h.open("2005")
	h.ok("run", writeFile(t, filepath.Join(dir, "try.py"), "y = 2")) // Python in a SQL folder
	h.called("run_code", map[string]any{"question_id": 2005, "code": "y = 2", "code_type": 2})
	h.fails("solution.py does not exist", "run", "2005", "--lang", "python")
	h.fails("not a regular file", "run", dir)
	h.fails("is empty", "run", writeFile(t, filepath.Join(dir, "empty.sql"), " \n"))
	h.notCalled()
}

func TestRunRejectsQuestionsWithoutRunner(t *testing.T) {
	h := newHarness(t, nil)
	file := writeFile(t, filepath.Join(t.TempDir(), "plot.py"), "x")
	for _, qtype := range []string{"visual", "concept"} {
		h.fails("cannot run or check "+qtype, "run", file, "--id", "5", "--type", qtype)
		h.fails("cannot run or check "+qtype, "submit", file, "--id", "5", "--type", qtype)
		h.notCalled()
	}
}

func TestRunFunction(t *testing.T) {
	h := newHarness(t, map[string]string{
		"get_question":       algorithmQuestion,
		"run_function_tests": `{"input":"[2, 1]","expected_output":"[1, 2]","user_output":"[1, 2]","stdout":"","error":null,"passed":true}`,
	})
	dir := h.open("10395", "--type", "algorithm")
	code := writeFile(t, filepath.Join(dir, "solution.py"), "def modify_array(arr): ...")
	base := map[string]any{"question_id": 10395, "question_type": "algorithm", "code": "def modify_array(arr): ..."}
	with := func(key string, value any) map[string]any {
		args := map[string]any{key: value}
		for k, v := range base {
			args[k] = v
		}
		return args
	}

	out := h.ok("run", "10395") // the first sample test
	h.called("run_function_tests", with("test_id", 7))
	if want := "PASS  Test 7\nInput: [2, 1]\nExpected: [1, 2]\nActual: [1, 2]\n"; out.stdout != want {
		t.Errorf("run printed %q, want %q", out.stdout, want)
	}

	h.fake.payloads["run_function_tests"] = `{"input":"[9]","expected_output":"[9]","user_output":"NameError: x","stdout":"dbg\n","error":"NameError: x","passed":false}`
	out = h.ok("run", "10395", "--input", "[9]")
	h.called("run_function_tests", with("test_input", "[9]"))
	contains(t, out.stdout, "FAIL  Custom input", "Stdout: dbg\nNameError: x\n")
	h.ok("run", "10395", "--test-id", "8", "--json")
	h.called("run_function_tests", with("test_id", 8))

	// Without a local folder, the sample tests are not known.
	stray := writeFile(t, filepath.Join(t.TempDir(), "f.py"), "x")
	h.fails("give --test-id or --input", "run", stray, "--id", "5", "--type", "algorithm")
	h.ok("run", code, "--id", "5", "--type", "algorithm", "--test-id", "0")
	h.called("run_function_tests", map[string]any{"question_id": 5, "question_type": "algorithm", "code": "def modify_array(arr): ...", "test_id": 0})
}

func TestSubmitAnalytical(t *testing.T) {
	h := newHarness(t, map[string]string{
		"get_question": analyticalQuestion,
		"check_solution": `{"is_correct":true,"recorded_as_user_solution":true,"user_results":{"results":{"index":[0],"columns":["share"],"data":[[13.04]]},
			"execution_time":0.0053},"results_diff":null}`,
	})
	dir := h.open("2005")
	writeFile(t, filepath.Join(dir, "solution.sql"), "SELECT 1")

	out := h.ok("submit", "2005")
	h.called("check_solution", map[string]any{"question_id": 2005, "code": "SELECT 1", "code_type": 1, "written_by": "user"})
	contains(t, out.stdout, "PASS  Share of Active Users (#2005)\nRecorded: yes (user)\nTime: 5.3 ms\n", "13.04", "1 row\n")

	// Rows "missing from the author" are the user's extra rows, and vice versa.
	h.fake.payloads["check_solution"] = `{"is_correct":false,"recorded_as_user_solution":false,"user_results":{"results":{"index":[0,1],"columns":["a"],"data":[[1],[2]]}},
		"results_diff":{"missing_author_rows_ids":[1,0],"missing_user_rows_ids":[4]}}`
	t.Chdir(dir)
	out = h.ok("check", "--assistant") // wrong solutions are not an error of the command
	h.called("check_solution", map[string]any{"question_id": 2005, "code": "SELECT 1", "code_type": 1, "written_by": "assistant"})
	contains(t, out.stdout, "FAIL  ", "Recorded: no (assistant)", "Missing rows: 1 expected", "Extra rows: 2 in your output, not expected (#0, #1)")

	if got := decode[strata.CheckSolutionResult](t, h.ok("submit", "--assistant", "--json").stdout); got.IsCorrect || got.ResultsDiff == nil {
		t.Errorf("submit --json = %+v", got)
	}

	h.fake.payloads["check_solution"] = `{"is_correct":false,"recorded_as_user_solution":true,"user_results":{"results":null,"error":"boom"},"results_diff":null}`
	contains(t, h.ok("submit").stdout, "FAIL", "Recorded: yes (user)", "boom")
}

func TestSubmitFunction(t *testing.T) {
	h := newHarness(t, map[string]string{
		"get_question":            statsQuestion,
		"check_function_solution": `{"is_correct":true,"error":null,"tests_passed":3,"tests_total":3,"failed_tests":[],"recorded_as_user_solution":true}`,
	})
	dir := h.open("10662", "--type", "stats_coding", "--mode", "debug")
	args := func(writtenBy string) map[string]any {
		return map[string]any{"question_id": 10662, "question_type": "stats_coding", "code": "def z_test(x1, n1):\n    return 1\n",
			"framework": "numpy", "mode": "debug", "written_by": writtenBy}
	}
	t.Chdir(dir)
	out := h.ok("submit")
	h.called("check_function_solution", args("user"))
	contains(t, out.stdout, "PASS  z-Test (#10662)\nPassed 3/3 tests\nRecorded: yes (user)\n")

	// ML and Stats Coding tests come without an ID.
	h.fake.payloads["check_function_solution"] = `{"is_correct":false,"tests_passed":1,"tests_total":3,"recorded_as_user_solution":false,"failed_tests":[
		{"input":"1, 2","expected_output":"[0]","user_output":"1","stdout":"dbg\n","error":null},
		{"input":"5, 6","expected_output":"[1]","user_output":"ZeroDivisionError","error":"ZeroDivisionError: x"}]}`
	out = h.ok("submit", "--assistant")
	h.called("check_function_solution", args("assistant"))
	contains(t, out.stdout, "FAIL", "Failed: 1/3 tests passed", "Recorded: no (assistant)",
		"Test 3\nInput: x1 = 1, n1 = 2\nExpected: [0]\nActual: 1\nStdout: dbg\n", "Failed test\nInput: 5, 6\nExpected: [1]\nZeroDivisionError: x\n")

	// Algorithm tests have the exception as a JSON string in the output.
	h.fake.payloads["check_function_solution"] = `{"is_correct":false,"tests_passed":0,"tests_total":1,"failed_tests":[
		{"id":9,"input":"1","expected_output":"2","user_output":"\"IndexError: out of range\\n\""}]}`
	contains(t, h.ok("submit", "--assistant").stdout, "Test 9\nInput: 1\nExpected: 2\nIndexError: out of range\n")
}

func TestHint(t *testing.T) {
	h := newHarness(t, questionPayload(algorithmQuestion))
	dir := h.open("10395", "--type", "algorithm")
	t.Chdir(dir)

	out := h.ok("hint")
	h.notCalled() // the hints are in the folder
	contains(t, out.stdout, "Hint 1 of 3\n\nSPOILER-ONE\n", "Next: stratachisel hint --level 2\n")
	lacks(t, out.stdout, "SPOILER-TWO", "SPOILER-LAST")
	out = h.ok("hint", "10395", "--level", "2")
	contains(t, out.stdout, "SPOILER-TWO", "Next: stratachisel hint 10395 --level 3 (often the complete solution)")
	lacks(t, out.stdout, "SPOILER-LAST")

	for _, args := range [][]string{{"hint", "-l", "3"}, {"hint", "--all"}, {"hint", "-l", "3", "--json"}} {
		out := h.fails("pass --yes", args...)
		lacks(t, out.stdout+out.stderr, "SPOILER")
	}
	contains(t, h.ok("hint", "-l", "3", "--yes").stdout, "SPOILER-LAST")
	contains(t, h.ok("hint", "--all", "--yes").stdout, "SPOILER-ONE", "SPOILER-TWO", "SPOILER-LAST")
	contains(t, h.ok("hint", "--json").stdout, `"level": 1`, `"total": 3`, "SPOILER-ONE")
	h.fails("there is no hint 4; question 10395 has 3 hints", "hint", "-l", "4")
	h.fails("there is no hint 0", "hint", "-l", "0")

	h.tty = true
	h.stdin = "n\n"
	lacks(t, h.fails("cancelled", "hint", "-l", "3").stdout, "SPOILER")
	h.stdin = ""
	lacks(t, h.fails("cancelled", "hint", "-l", "3").stdout, "SPOILER")
	h.stdin = "y\n"
	out = h.ok("hint", "-l", "3")
	contains(t, out.stdout, "SPOILER-LAST")
	contains(t, out.stderr, "Show it? [y/N]")
}

func TestHintWithoutFolder(t *testing.T) {
	h := newHarness(t, questionPayload(statsQuestion))
	out := h.ok("hint", "10662", "--type", "stats_coding") // an only hint is not guarded
	h.called("get_question", map[string]any{"question_id": 10662, "question_type": "stats_coding"})
	contains(t, out.stdout, "Hint 1 of 1", "SPOILER-ONLY")
	h.fake.payloads["get_question"] = analyticalQuestion
	h.fails("no hints for question 2005", "hint", "2005")
}

func TestSolution(t *testing.T) {
	payload := strings.Replace(analyticalQuestion, `"tables"`, `"solutions":{"sql":"SELECT\r\n  42","python":"x = 42","polars":null},"walkthrough":"## Steps\nThink.","tables"`, 1)
	h := newHarness(t, questionPayload(payload))
	h.fails("pass --yes", "solution", "2005")
	h.notCalled()

	out := h.ok("solution", "2005", "--yes")
	h.called("get_question", map[string]any{"question_id": 2005, "question_type": "educational", "code_type": 1, "include_solution": true})
	contains(t, out.stdout, "Solution\nSELECT\n  42\n", "Other languages (--lang): python\n", "Walkthrough\nSteps\nThink.\n")
	lacks(t, out.stdout, "x = 42", "null")
	out = h.ok("solution", "2005", "-y", "--lang", "polars")
	contains(t, out.stdout, "The author has no polars solution.", "Other languages (--lang): python, sql")
	contains(t, h.ok("solution", "2005", "-y", "--json").stdout, `"sql": "SELECT\r\n  42"`)

	h.tty, h.stdin = true, "yes\n"
	contains(t, h.ok("solution", "2005").stdout, "42")
	h.stdin = "\n"
	h.fails("cancelled", "solution", "2005")
	h.notCalled()
}

func TestSolutionForms(t *testing.T) {
	h := newHarness(t, nil)
	for solution, want := range map[string]string{
		`"solution":"def f(): pass"`:                        "Solution\ndef f(): pass\n",
		`"solution":{"numpy":"import numpy"}`:               "Solution (numpy)\nimport numpy\n",
		`"solution":null,"solutions":null`:                  "has no solution for this question",
		`"solutions":{"sql":null},"walkthrough":{"np":"W"}`: "Walkthrough (np)\nW\n",
	} {
		h.fake.payloads = questionPayload(strings.Replace(statsQuestion, `"tests"`, solution+`,"tests"`, 1))
		contains(t, h.ok("solution", "10662", "-t", "stats_coding", "-y").stdout, want)
	}
}

func TestReset(t *testing.T) {
	h := newHarness(t, questionPayload(analyticalQuestion))
	dir := h.open("2005")
	solution := filepath.Join(dir, "solution.sql")
	starter := readFile(t, solution)
	writeFile(t, solution, "my work")

	h.fails("pass --yes", "reset", "2005")
	h.notCalled()
	h.tty, h.stdin = true, "n\n"
	h.fails("cancelled", "reset", "2005")
	if got := readFile(t, solution); got != "my work" {
		t.Fatalf("solution = %q after refusing", got)
	}

	h.tty, h.stdin = false, ""
	t.Chdir(dir)
	contains(t, h.ok("reset", "--yes").stdout, "Reset "+solution+" to sql starter code")
	if got := readFile(t, solution); got != starter {
		t.Errorf("solution = %q, want %q", got, starter)
	}

	// There is nothing to lose in a file that does not exist yet.
	h.ok("reset", "--lang", "python")
	contains(t, readFile(t, filepath.Join(dir, "solution.py")), "import pandas")
	if got := readFile(t, solution); got != starter {
		t.Error("the solution in the other language was changed")
	}

	h.fake.payloads = questionPayload(`{"error":"not_found"}`)
	writeFile(t, solution, "my work")
	h.run("reset", "--lang", "sql", "--yes")
	if got := readFile(t, solution); got != "my work" {
		t.Error("a failed request must not reset the solution")
	}
}

func TestProgress(t *testing.T) {
	h := newHarness(t, map[string]string{"get_my_progress": `{"user":{"id":1,"username":"andrew","plan":{"name":"Free"}},"since":null,
		"educational":{"total_attempts":271,"questions_attempted":13,"questions_solved":10,"last_attempt_at":"2026-04-28T12:00:00.782384+00:00"},
		"technical":{"total_attempts":4,"questions_attempted":3,"last_attempt_at":null},
		"visual":{"total_attempts":12,"questions_attempted":1,"questions_solved":0,"last_attempt_at":null},
		"algorithm":{"total_submissions":5,"questions_attempted":2,"questions_solved":1,"last_attempt_at":null},
		"ml_coding":{"total_submissions":0},"stats_coding":{"total_submissions":0}}`})
	time.Local = time.UTC
	out := h.ok("progress")
	h.called("get_my_progress", nil)
	contains(t, out.stdout, "andrew · Free plan\n",
		"CATEGORY      SOLVED  ATTEMPTED  RUNS/SUBMISSIONS  LAST ACTIVITY\n",
		"Analytical        10         13               271  Apr 28, 2026\n",
		"Algorithm          1          2                 5  —\n",
		"Concept            —          3                 4  —\n", "ML Coding", "Stats Coding", "Visual")

	contains(t, h.ok("progress", "--since", "2026-01-01").stdout, "since 2026-01-01")
	h.called("get_my_progress", map[string]any{"since": "2026-01-01"})
	if got := decode[strata.Progress](t, h.ok("progress", "--json").stdout); got.Educational.TotalAttempts != 271 {
		t.Errorf("progress --json = %+v", got)
	}
}

func TestAttempts(t *testing.T) {
	h := newHarness(t, map[string]string{"get_question": algorithmQuestion, "get_my_attempts": `{"count":3,"attempts":[
		{"id":1,"created":"2026-04-28T14:15:42.78+00:00","code_type":1,"is_correct":null,"is_solution_submission":false,"source":"web","question_id":10355},
		{"id":2,"created":"2026-04-27T09:00:00+00:00","code_type":2,"is_correct":true,"is_solution_submission":true,"source":"mcp","question_id":2005},
		{"id":3,"created":"2026-04-26T09:00:00+00:00","code_type":8,"is_correct":false,"is_solution_submission":true,"source":"mcp","question_id":2005}]}`})
	time.Local = time.UTC
	out := h.ok("attempts")
	h.called("get_my_attempts", map[string]any{"question_type": "educational", "limit": 20})
	contains(t, out.stdout,
		"DATE                QUESTION  LANGUAGE  TYPE    RESULT  SOURCE\n",
		"Apr 28, 2026 14:15     10355  sql       Run     —       web\n",
		"Apr 27, 2026 09:00      2005  python    Submit  PASS    mcp\n",
		"Apr 26, 2026 09:00      2005  polars    Submit  FAIL    mcp\n")
	lacks(t, out.stdout, "Next page")

	out = h.ok("attempts", "--correct", "false", "--since", "2026-01-01T00:00:00Z", "-n", "3", "--offset", "3")
	h.called("get_my_attempts", map[string]any{"question_type": "educational", "is_correct": false, "since": "2026-01-01T00:00:00Z", "limit": 3, "offset": 3})
	contains(t, out.stdout, "Next page: stratachisel attempts --correct false --limit 3 --since 2026-01-01T00:00:00Z --offset 6")

	h.open("10395", "--type", "algorithm") // the type of a local question is known
	h.ok("attempts", "--id", "10395")
	h.called("get_my_attempts", map[string]any{"question_type": "algorithm", "question_id": 10395, "limit": 20})

	if got := decode[strata.AttemptList](t, h.ok("attempts", "--json").stdout); len(got.Attempts) != 3 {
		t.Errorf("attempts --json = %+v", got)
	}
	h.fake.payloads["get_my_attempts"] = `{"count":0,"attempts":[]}`
	contains(t, h.ok("attempts", "-t", "visual").stdout, "No Visual attempts found.")
}

func (h *harness) logIn(creds auth.Credentials) string {
	h.t.Helper()
	store, err := auth.DefaultStore()
	if err != nil {
		h.t.Fatal(err)
	}
	if err := store.Save(&creds); err != nil {
		h.t.Fatal(err)
	}
	return store.Path
}

const whoami = `{"id":1,"email":"a@example.com","username":"andrew","plan":{"name":"Free"}}`

func TestDoctor(t *testing.T) {
	h := newHarness(t, map[string]string{"whoami": whoami})
	path := h.logIn(auth.Credentials{AccessToken: "SECRET-TOKEN", RefreshToken: "SECRET-REFRESH", ExpiresAt: time.Now().Add(time.Hour)})

	out := h.ok("doctor")
	contains(t, out.stdout, "[OK]    Config file", "using the defaults", "[WARN]  Workspace", "does not exist yet",
		"[OK]    Login", path, "[OK]    StrataScratch    connected as andrew (Free plan)", "[OK]    Default editor")
	lacks(t, out.stdout, "SECRET", "a@example.com")

	h.ok("init")
	type report struct {
		OK     bool
		Checks []checkResult
	}
	got := decode[report](t, h.ok("doctor", "--json").stdout)
	if !got.OK || len(got.Checks) != 6 || got.Checks[1].Status != statusOK {
		t.Errorf("doctor --json = %+v", got)
	}
	entries, err := os.ReadDir(h.workspace)
	if err != nil || len(entries) != 2 {
		t.Errorf("doctor left something in the workspace: %v, %v", entries, err)
	}

	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	contains(t, h.ok("doctor").stdout, "[WARN]  Login", "chmod 600")
	h.logIn(auth.Credentials{AccessToken: "x", ExpiresAt: time.Now().Add(-time.Hour), RefreshToken: "y"})
	contains(t, h.ok("doctor").stdout, "renewed when needed")
	h.logIn(auth.Credentials{AccessToken: "x", ExpiresAt: time.Now().Add(-time.Hour)})
	contains(t, h.fails("1 check failed", "doctor").stdout, "[FAIL]  Login", "expired")

	writeFile(t, filepath.Join(h.configDir, config.FileName), "nonsense")
	h.fake.err = errors.New("connection refused")
	out = h.fails("3 checks failed", "doctor", "--json")
	if got := decode[report](t, out.stdout); got.OK || got.Checks[0].Status != statusFail || got.Checks[3].Detail != "connection refused" {
		t.Errorf("doctor --json = %+v", got)
	}
}

func TestDoctorNotLoggedIn(t *testing.T) {
	h := newHarness(t, nil)
	h.fake.err = fmt.Errorf("MCP initialize: %w", auth.ErrNotLoggedIn)
	out := h.fails("1 check failed", "doctor")
	contains(t, out.stdout, "[FAIL]  Login            not logged in; run `stratachisel login`", "[WARN]  StrataScratch    not checked")
}

func TestInit(t *testing.T) {
	h := newHarness(t, nil)
	out := h.ok("init", "--write-config")
	h.notCalled()
	configPath := filepath.Join(h.configDir, config.FileName)
	contains(t, out.stdout, "Workspace: "+h.workspace, "AGENTS.md", "CLAUDE.md", configPath, "created")
	lacks(t, out.stdout, "preserved")
	contains(t, readFile(t, filepath.Join(h.workspace, "AGENTS.md")), "Socratic")
	if cfg, err := config.LoadFrom(configPath); err != nil || cfg != config.Default() {
		t.Errorf("config = %+v, %v", cfg, err)
	}

	agents := writeFile(t, filepath.Join(h.workspace, "AGENTS.md"), "mine")
	writeFile(t, configPath, "default_language = \"python\"\n")
	contains(t, h.ok("init", "--write-config").stdout, "preserved", "init --force")
	if got := readFile(t, agents); got != "mine" {
		t.Errorf("AGENTS.md = %q", got)
	}
	contains(t, h.ok("init", "--force", "--write-config").stdout, "overwritten")
	contains(t, readFile(t, agents), "Socratic")
	contains(t, readFile(t, configPath), "python") // --force is not about the configuration
}

func TestInitShell(t *testing.T) {
	h := newHarness(t, nil)
	t.Setenv("SHELL", "/usr/bin/fish")
	contains(t, h.ok("init", "--shell").stdout, "function sc", envCDFile)
	contains(t, h.ok("init", "--shell=zsh").stdout, "sc() {", envCDFile)
	h.fails(`no shell function for "tcsh"`, "init", "--shell=tcsh")
	if _, err := os.Stat(h.workspace); !errors.Is(err, os.ErrNotExist) {
		t.Error("init --shell should only print")
	}
}

func TestExistingCommands(t *testing.T) {
	h := newHarness(t, map[string]string{"whoami": whoami})
	contains(t, h.ok("whoami").stdout, `"username": "andrew"`)
	contains(t, h.ok("call", "whoami", "{}").stdout, `"username": "andrew"`)
	h.fails("invalid JSON arguments", "call", "whoami", "{")
}

func TestRootIsSilent(t *testing.T) {
	root := newApp().rootCmd()
	if !root.SilenceUsage || !root.SilenceErrors {
		t.Error("the root command must leave printing errors to main")
	}
	h := newHarness(t, nil)
	if out := h.run("show", "1"); out.err == nil || out.stdout+out.stderr != "" {
		t.Errorf("a failed command printed %q, %q", out.stdout, out.stderr)
	}
}

func TestColor(t *testing.T) {
	h := newHarness(t, map[string]string{"list_questions": catalog})
	lacks(t, h.ok("list").stdout, "\x1b")
	h.tty, h.width = true, 120
	contains(t, h.ok("list").stdout, "\x1b[33mMedium\x1b[0m", "\x1b[31mHard\x1b[0m", "\x1b[32mEasy\x1b[0m")
	t.Setenv("NO_COLOR", "1")
	lacks(t, h.ok("list").stdout, "\x1b")
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "dumb")
	lacks(t, h.ok("list").stdout, "\x1b")
}

// screen starts the TUI in a terminal and returns the first screen it shows.
func (h *harness) screen(args ...string) (string, error) {
	h.t.Helper()
	h.fake.calls = nil
	a := newApp()
	a.newCaller = func(*app) (strata.ToolCaller, error) { return h.fake, nil }
	a.terminal = func(any) (int, bool) { return 100, true }
	view := ""
	a.startTUI = func(_ context.Context, model tea.Model) error {
		var run func(tea.Cmd)
		run = func(cmd tea.Cmd) {
			if cmd == nil {
				return
			}
			switch msg := cmd().(type) {
			case spinner.TickMsg:
			case tea.BatchMsg:
				for _, c := range msg {
					run(c)
				}
			default:
				var next tea.Cmd
				model, next = model.Update(msg)
				run(next)
			}
		}
		model, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		run(model.Init())
		view = model.View()
		return nil
	}
	root := a.rootCmd()
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return view, friendlyError(root.ExecuteContext(h.t.Context()))
}

func TestTUI(t *testing.T) {
	h := newHarness(t, map[string]string{"whoami": whoami, "list_questions": catalog})
	for _, args := range [][]string{nil, {"tui"}} {
		if view, err := h.screen(args...); !errors.Is(err, auth.ErrNotLoggedIn) || view != "" {
			t.Errorf("%v without a login: %v", args, err)
		}
		h.notCalled()
	}

	h.logIn(auth.Credentials{AccessToken: "x"})
	view, err := h.screen()
	if err != nil {
		t.Fatal(err)
	}
	contains(t, view, "andrew · Free", "[1:Analytical]", "Share of Active Users")
	if h.fake.closed == 0 {
		t.Error("the session was not closed")
	}

	view, err = h.screen("tui", "-t", "ml-coding", "-d", "hard", "-c", "Google", "--premium", "--mode", "debug")
	if err != nil {
		t.Fatal(err)
	}
	contains(t, view, "[3:ML Coding]", "Difficulty: Hard", "Access: Premium", "Company: Google", "Mode: debug")
	if _, err := h.screen("tui", "--free"); err != nil {
		t.Fatal(err)
	}
	if got := h.fake.calls[1].args["is_freemium"]; got != true {
		t.Errorf("is_freemium = %v", got)
	}

	for _, tc := range []struct{ want, args string }{
		{"exclude each other", "tui --free --premium"},
		{"unknown question type", "tui --type bogus"},
		{"unknown difficulty", "tui --difficulty 4"},
		{"--mode is only for", "tui --mode debug"},
		{"unknown command", "bogus"},
	} {
		if _, err := h.screen(strings.Fields(tc.args)...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want one containing %q", tc.args, err, tc.want)
		}
		h.notCalled()
	}
	t.Setenv(config.EnvLang, "cobol")
	if _, err := h.screen(); err == nil || !strings.Contains(err.Error(), "default_language") {
		t.Errorf("error = %v", err)
	}
}

func TestTUIWithoutTerminal(t *testing.T) {
	h := newHarness(t, nil)
	h.logIn(auth.Credentials{AccessToken: "x"})
	h.fails("needs a terminal", "tui")

	for _, tc := range []struct {
		args []string
		want []string
	}{
		{nil, []string{"Usage:", "Practice:", "tui ", "list "}},
		{[]string{"tui", "--help"}, []string{"Usage:", "--type", "--difficulty", "--company", "--free", "--premium", "--mode"}},
	} {
		a := newApp()
		a.terminal = func(any) (int, bool) { return 0, false }
		a.startTUI = func(context.Context, tea.Model) error { return errors.New("the TUI was started") }
		var stdout bytes.Buffer
		root := a.rootCmd()
		root.SetArgs(append([]string{}, tc.args...))
		root.SetOut(&stdout)
		if err := root.ExecuteContext(t.Context()); err != nil {
			t.Fatal(err)
		}
		contains(t, stdout.String(), tc.want...)
	}
	h.notCalled()
}

// Bubble Tea must not question the terminal when other commands start; see
// package noquery.
func TestNoTerminalQuery(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "GODEBUG=inittrace=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	guard := bytes.Index(out, []byte("init github.com/Andrew-Girgis/stratachisel/internal/noquery "))
	bubbletea := bytes.Index(out, []byte("init github.com/charmbracelet/bubbletea "))
	if guard < 0 || bubbletea < 0 || guard > bubbletea {
		t.Errorf("noquery must be initialized before Bubble Tea (positions %d and %d):\n%s", guard, bubbletea, out)
	}
}

// The commands must keep working together with a real MCP client.
var _ strata.ToolCaller = (*mcp.Client)(nil)

func TestFindLocalIgnoresOtherTypes(t *testing.T) {
	h := newHarness(t, questionPayload(analyticalQuestion))
	h.open("2005")
	_, meta, err := workspace.FindByID(h.workspace, 2005)
	if err != nil {
		t.Fatal(err)
	}
	pr, err := newProblem(2005, "dir", meta, variantFlags{qtype: "algorithm"}, config.Default())
	if err != nil || pr.dir != "" || pr.meta != nil || pr.codeType != strata.CodeTypePython {
		t.Errorf("problem = %+v, %v", pr, err)
	}
}
