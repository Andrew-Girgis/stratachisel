package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Andrew-Girgis/stratachisel/internal/config"
	"github.com/Andrew-Girgis/stratachisel/internal/editor"
	"github.com/Andrew-Girgis/stratachisel/internal/mcp"
	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type toolCall struct {
	name string
	args map[string]any
}

// fakeCaller answers each tool with a canned payload. A payload for
// "tool:question_type" or "tool:question_id" goes before one for "tool".
type fakeCaller struct {
	payloads map[string]string
	errs     map[string]error
	calls    []toolCall
}

func (f *fakeCaller) CallTool(_ context.Context, name string, args map[string]any) (*mcp.CallToolResult, error) {
	f.calls = append(f.calls, toolCall{name, args})
	if err := f.errs[name]; err != nil {
		return nil, err
	}
	for _, key := range []string{fmt.Sprintf("%s:%v", name, args["question_id"]), fmt.Sprintf("%s:%v", name, args["question_type"]), name} {
		if payload, ok := f.payloads[key]; ok {
			return &mcp.CallToolResult{Content: []mcp.ContentItem{{Type: "text", Text: payload}}}, nil
		}
	}
	return nil, fmt.Errorf("unexpected call of %s %v", name, args)
}

const (
	catalogPayload = `{"question_type":"educational","count":250,"limit":100,"offset":0,"questions":[
		{"id":2005,"slug":"2005-share-of-active-users","question_short":"Share of Active Users","difficulty":2,"is_freemium":true,"locked":false},
		{"id":514,"slug":"514-marketing-campaign","question_short":"Marketing Campaign","difficulty":3,"is_freemium":false,"locked":true},
		{"id":99,"slug":"99-hotel-stays","question_short":"Hotel Stays","difficulty":1,"is_freemium":false,"locked":false}]}`
	algorithmCatalog = `{"question_type":"algorithm","count":1,"questions":[
		{"id":10395,"slug":"10395-rearrange","question_short":"Rearrange","difficulty":3,"is_freemium":true,"locked":false}]}`
	statsCatalog = `{"question_type":"stats_coding","count":1,"questions":[
		{"id":10662,"slug":"10662-z-test","question_short":"z-Test","difficulty":1,"is_freemium":true,"locked":false}]}`
	conceptCatalog = `{"question_type":"technical","count":1,"questions":[
		{"id":"10759","slug":"10759-ride-comfort","question_short":"Ride Comfort","difficulty":2,"is_freemium":true,"locked":false}]}`

	analyticalQuestion = `{"id":2005,"slug":"2005-share-of-active-users","question_short":"Share of Active Users",
		"difficulty":2,"is_freemium":true,"question":"-- Calculate the share.","tables":["fb_active_users"],
		"datasets":[{"name":"fb_active_users","columns":[{"name":"user_id","type":"bigint"},{"name":"status","type":"text"}]}],
		"supported_languages":["sql","python","polars"],"solutions":{"sql":"SELECT AUTHOR_SQL","python":"AUTHOR_PYTHON"}}`
	algorithmQuestion = `{"id":10395,"slug":"10395-rearrange","question_type":"algorithm","title":"Rearrange","difficulty":3,
		"is_freemium":true,"function_name":"modify_array","constraints":"- ints only","language":"python",
		"question":"Rearrange the array.","default_code":"def modify_array(arr):\r\n    pass",
		"tests":[{"id":7,"input":"[2, 1]","output":"[1, 2]"},{"id":8,"input":"[]","output":"[]"},{"id":9,"input":"[5]","output":"[5]"}],
		"hints":["SPOILER-ONE","SPOILER-TWO","SPOILER-LAST"],"solution":"AUTHOR_CODE"}`
	statsQuestion = `{"id":10662,"slug":"10662-z-test","question_type":"stats_coding","title":"z-Test","difficulty":1,
		"is_freemium":true,"modes":["solve","debug"],"function_name":"z_test","mode":"debug","frameworks":["numpy"],
		"question":"Test it.","buggy_code":{"numpy":"def z_test(x1):\n    return 1"},
		"tests":[{"id":3,"input":"1","named_input":"x1 = 1","output":"[0]"}],"hints":["SPOILER-ONLY"]}`
	conceptQuestion = `{"id":"10759","slug":"10759-ride-comfort","question_short":"Ride Comfort","difficulty":2,"is_freemium":true,
		"question":"How would you measure comfort?","solution":"AUTHOR_ANSWER"}`
	upgradePayload = `{"error":"upgrade_required","message":"This question is part of Premium.","upgrade_url":"https://example.com/pricing"}`
)

// harness drives the model like Bubble Tea does, but one command at a time.
type harness struct {
	t      *testing.T
	model  Model
	fake   *fakeCaller
	root   string
	opened []editor.OpenTarget
	// edit is called with the solution's path when the editor is started.
	edit    func(path string)
	editErr error
	quit    bool
}

func newHarness(t *testing.T, filter FilterState) *harness {
	t.Helper()
	h := &harness{t: t, root: filepath.Join(t.TempDir(), "workspace"), fake: &fakeCaller{
		payloads: map[string]string{
			"whoami":                      `{"id":1,"username":"andrew","plan":{"name":"Free"}}`,
			"list_questions":              catalogPayload,
			"list_questions:algorithm":    algorithmCatalog,
			"list_questions:stats_coding": statsCatalog,
			"list_questions:technical":    conceptCatalog,
			"get_question:2005":           analyticalQuestion,
			"get_question:10395":          algorithmQuestion,
			"get_question:10662":          statsQuestion,
			"get_question:10759":          conceptQuestion,
			"get_question:514":            upgradePayload,
			"get_dataset_schema":          `{"question_id":2005,"datasets":[{"name":"fb_active_users","columns":[{"name":"user_id","type":"int64"}]}]}`,
		},
		errs: map[string]error{},
	}}
	h.model = New(Dependencies{
		Client:        strata.NewClient(h.fake),
		Config:        config.Default(),
		WorkspaceRoot: h.root,
		InitialFilter: filter,
		BuildEditorCmd: func(cfg config.Config, target editor.OpenTarget) (*exec.Cmd, error) {
			h.opened = append(h.opened, target)
			return exec.Command("editor"), h.editErr
		},
	})
	h.send(tea.WindowSizeMsg{Width: 130, Height: 36})
	h.do(h.model.Init())
	return h
}

func (h *harness) send(msg tea.Msg) {
	h.t.Helper()
	model, cmd := h.model.Update(msg)
	h.model = model.(Model)
	h.do(cmd)
}

func (h *harness) do(cmd tea.Cmd) {
	h.t.Helper()
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case nil, spinner.TickMsg:
	case tea.BatchMsg:
		for _, c := range msg {
			h.do(c)
		}
	case tea.QuitMsg:
		h.quit = true
	default:
		if fmt.Sprintf("%T", msg) == "tea.execMsg" {
			if h.edit != nil {
				h.edit(h.opened[len(h.opened)-1].SolutionPath)
			}
			h.send(editorClosed{})
			return
		}
		h.send(msg)
	}
}

func key(name string) tea.KeyMsg {
	if t, ok := map[string]tea.KeyType{
		"enter": tea.KeyEnter, "esc": tea.KeyEsc, "tab": tea.KeyTab, "shift+tab": tea.KeyShiftTab, "up": tea.KeyUp,
		"down": tea.KeyDown, "right": tea.KeyRight, "pgdown": tea.KeyPgDown, "pgup": tea.KeyPgUp, "ctrl+c": tea.KeyCtrlC,
	}[name]; ok {
		return tea.KeyMsg{Type: t}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
}

// press sends keys one after another. Each is a name or a single character.
func (h *harness) press(names ...string) {
	h.t.Helper()
	for _, name := range names {
		h.send(key(name))
		h.checkLayout()
	}
}

// checkLayout checks that the screen is exactly as large as the terminal.
func (h *harness) checkLayout() {
	h.t.Helper()
	lines := strings.Split(h.model.View(), "\n")
	if len(lines) != h.model.height {
		h.t.Errorf("the screen has %d lines, want %d:\n%s", len(lines), h.model.height, h.model.View())
	}
	for _, line := range lines {
		if w := ansi.StringWidth(line); w > h.model.width {
			h.t.Errorf("line is %d wide, want at most %d: %q", w, h.model.width, line)
		}
	}
}

func (h *harness) shows(wants ...string) {
	h.t.Helper()
	view := h.model.View()
	for _, want := range wants {
		if !strings.Contains(view, want) {
			h.t.Errorf("missing %q in:\n%s", want, view)
		}
	}
}

func (h *harness) hides(unwanted ...string) {
	h.t.Helper()
	view := h.model.View()
	for _, text := range unwanted {
		if strings.Contains(view, text) {
			h.t.Errorf("unexpected %q in:\n%s", text, view)
		}
	}
}

// last returns the arguments of the latest call of a tool.
func (h *harness) last(name string) map[string]any {
	h.t.Helper()
	for _, call := range slices.Backward(h.fake.calls) {
		if call.name == name {
			return call.args
		}
	}
	h.t.Fatalf("%s was not called", name)
	return nil
}

func (h *harness) count(name string) int {
	n := 0
	for _, call := range h.fake.calls {
		if call.name == name {
			n++
		}
	}
	return n
}

func (h *harness) wantArgs(tool string, want map[string]any) {
	h.t.Helper()
	got := h.last(tool)
	for name, value := range want {
		if fmt.Sprint(got[name]) != fmt.Sprint(value) {
			h.t.Errorf("%s: %s = %v, want %v", tool, name, got[name], value)
		}
	}
}

func (h *harness) file(parts ...string) string {
	h.t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{h.root}, parts...)...))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(data)
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	analyticalDir = "2005-share-of-active-users"
	algorithmDir  = "10395-rearrange"
)

func openAlgorithm(t *testing.T) *harness {
	h := newHarness(t, FilterState{QuestionType: strata.QuestionTypeAlgorithm})
	h.press("enter")
	return h
}

func TestCatalogLoads(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.checkLayout()
	h.shows("stratachisel", "andrew · Free", "[1:Analytical]", "›    2005  Medium  Free     Share of Active Users",
		"514  Hard    Locked   Marketing Campaign", "99  Easy    Premium  Hotel Stays", "1–3 of 250")
	h.wantArgs("list_questions", map[string]any{"question_type": "educational", "limit": 100})
	if args := h.last("list_questions"); len(args) != 2 {
		t.Errorf("unexpected filters: %v", args)
	}
	if len(h.model.operations) != 0 {
		t.Errorf("still busy with %v", h.model.operations)
	}
}

func TestInitialFilter(t *testing.T) {
	h := newHarness(t, FilterState{QuestionType: "stats_coding", Difficulty: 1, Access: AccessPremium, Company: "Google", Mode: "debug"})
	h.wantArgs("list_questions", map[string]any{"question_type": "stats_coding", "difficulty": 1, "is_freemium": false, "company_name": "Google", "mode": "debug"})
	h.shows("[4:Stats Coding]", "Difficulty: Easy", "Access: Premium", "Company: Google", "Mode: debug")
}

func TestCatalogTypes(t *testing.T) {
	h := newHarness(t, FilterState{})
	for _, tc := range []struct{ key, want string }{
		{"2", "algorithm"}, {"3", "ml_coding"}, {"4", "stats_coding"}, {"5", "visual"}, {"6", "technical"}, {"1", "educational"},
		{"tab", "algorithm"}, {"shift+tab", "educational"}, {"shift+tab", "technical"}, {"tab", "educational"},
	} {
		h.press(tc.key)
		if got := h.last("list_questions")["question_type"]; got != tc.want {
			t.Errorf("%s loaded %v, want %s", tc.key, got, tc.want)
		}
	}
	n := h.count("list_questions")
	h.press("1")
	if h.count("list_questions") != n {
		t.Error("choosing the current type loaded it again")
	}
}

func TestCatalogFilters(t *testing.T) {
	h := newHarness(t, FilterState{})
	for _, want := range []any{1, 2, 3, nil} {
		h.press("d")
		if got := h.last("list_questions")["difficulty"]; got != want {
			t.Errorf("difficulty = %v, want %v", got, want)
		}
	}
	for _, want := range []any{true, false, nil} {
		h.press("f")
		if got := h.last("list_questions")["is_freemium"]; got != want {
			t.Errorf("is_freemium = %v, want %v", got, want)
		}
	}

	h.press("c", "q", "d") // which are not commands while typing
	h.shows("Company: qd")
	n := h.count("list_questions")
	h.press("esc")
	h.shows("Company: All")
	if h.count("list_questions") != n {
		t.Error("cancelling the company filter loaded the catalog")
	}
	h.press("c", "M", "e", "t", "a", "enter")
	h.wantArgs("list_questions", map[string]any{"company_name": "Meta"})
	h.shows("Company: Meta")
	h.model.input = newTextInput("Company: ", "", true)
	h.press("enter")
	if _, ok := h.last("list_questions")["company_name"]; ok {
		t.Error("an empty company should clear the filter")
	}

	h.press("m")
	h.shows("Only ML Coding and Stats Coding questions have modes")
	h.press("4")
	for _, want := range []any{"solve", "debug", nil} {
		h.press("m")
		if got := h.last("list_questions")["mode"]; got != want {
			t.Errorf("mode = %v, want %v", got, want)
		}
	}
	h.press("m", "2")
	if _, ok := h.last("list_questions")["mode"]; ok {
		t.Error("the mode was sent for a type without modes")
	}
}

func TestCatalogSearch(t *testing.T) {
	h := newHarness(t, FilterState{})
	n := h.count("list_questions")
	h.press("/", "h", "o", "t")
	h.shows("Search: hot", "Hotel Stays", "1 found")
	h.hides("Share of Active Users")
	h.press("enter")
	h.shows("Search: hot", "Hotel Stays")
	h.hides("Marketing")
	h.press("esc")
	h.shows("Share of Active Users", "Marketing")

	h.press("/", "5", "1", "4")
	h.shows("Marketing")
	h.hides("Hotel")
	h.press("esc")
	h.shows("Hotel")
	h.press("/", "z", "z")
	h.shows("Nothing on this page matches", "Try another page")
	h.press("enter", "enter")
	if h.model.problem != nil || h.count("list_questions") != n {
		t.Error("the search should not open or load anything")
	}

	// Terminals can deliver quick typing as one message.
	h.press("esc", "/hotel")
	h.shows("Search: hotel", "Hotel Stays")
}

func TestCatalogPages(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.press("[")
	h.shows("This is the first page")
	h.press("]")
	h.wantArgs("list_questions", map[string]any{"offset": 100})
	h.shows("101–103 of 250")
	h.press("n")
	h.wantArgs("list_questions", map[string]any{"offset": 200})
	n := h.count("list_questions")
	h.press("]")
	h.shows("This is the last page")
	if h.count("list_questions") != n {
		t.Error("a page after the last was loaded")
	}
	h.press("p")
	h.wantArgs("list_questions", map[string]any{"offset": 100})
	h.press("d")
	if _, ok := h.last("list_questions")["offset"]; ok {
		t.Error("a new filter should start at the first page")
	}
}

func TestCatalogMoves(t *testing.T) {
	h := newHarness(t, FilterState{})
	var questions []string
	for i := range 60 {
		questions = append(questions, fmt.Sprintf(`{"id":%d,"slug":"q","question_short":"Question %d","difficulty":1}`, i+1, i+1))
	}
	h.fake.payloads["list_questions"] = `{"count":60,"questions":[` + strings.Join(questions, ",") + `]}`
	h.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	h.press("r")
	for _, tc := range []struct {
		key    string
		cursor int
	}{
		{"j", 1}, {"down", 2}, {"k", 1}, {"up", 0}, {"k", 0}, {"pgdown", 17}, {"pgup", 0}, {"G", 59}, {"j", 59}, {"g", 0}, {"jjj", 3},
	} {
		h.press(tc.key)
		if h.model.catalog.cursor != tc.cursor {
			t.Errorf("%s: cursor = %d, want %d", tc.key, h.model.catalog.cursor, tc.cursor)
		}
		h.shows(fmt.Sprintf("Question %d", tc.cursor+1))
	}
	h.press("g")
	h.send(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	if h.model.catalog.cursor != wheelLines {
		t.Errorf("the wheel moved to %d", h.model.catalog.cursor)
	}
}

func TestCatalogErrors(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.fake.errs["list_questions"] = fmt.Errorf("MCP tools/call: %w", mcp.ErrUnauthorized)
	h.press("r")
	h.shows("did not accept your saved login", "Press r to try again")
	h.press("j", "enter", "/", "x", "esc") // nothing to act on, and no panic
	delete(h.fake.errs, "list_questions")
	h.press("r")
	h.shows("Share of Active Users")
}

// Only the latest of several requests counts, in whatever order they arrive.
func TestStaleResultsAreDropped(t *testing.T) {
	h := newHarness(t, FilterState{})
	first := h.model.loadCatalog()
	h.model.catalog.filter.QuestionType = strata.QuestionTypeAlgorithm
	second := h.model.loadCatalog()
	h.do(second)
	h.do(first)
	h.shows("Rearrange")
	h.hides("Share of Active Users")

	h = newHarness(t, FilterState{})
	open := h.model.open()
	h.press("esc")
	h.do(open)
	if h.model.problem != nil {
		t.Error("a cancelled question was opened")
	}

	h.press("enter")
	check := h.model.problemKey("e")
	h.press("q")
	h.do(check)
	if h.model.problem != nil || len(h.opened) != 0 {
		t.Error("an action outlived its workspace")
	}
}

func TestLockedQuestion(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.press("j", "enter")
	h.shows("Upgrade required", "This question is part of Premium.", "https://example.com/pricing")
	if h.model.problem != nil {
		t.Error("a locked question was opened")
	}
	h.press("esc")
	h.shows("›     514", "Marketing Campaign")
	h.hides("Upgrade required")
}

func TestOpenAnalytical(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.press("enter")
	h.wantArgs("get_question", map[string]any{"question_id": 2005, "question_type": "educational", "code_type": 1})
	if _, ok := h.last("get_question")["include_solution"]; ok {
		t.Error("the solution was requested")
	}
	h.shows("Share of Active Users", "#2005 · Medium · Analytical · sql · Free", "not scaffolded yet", "Calculate the share.",
		"fb_active_users", "bigint", "[Problem]", "[Solution]", "-- Tables: fb_active_users")
	h.hides("AUTHOR")
	if _, err := os.Stat(h.root); !errors.Is(err, os.ErrNotExist) {
		t.Error("looking at a question created files")
	}
	h.press("h")
	h.shows("no hints for this question")
}

func TestOpenAlgorithmHasNoSpoilers(t *testing.T) {
	h := openAlgorithm(t)
	h.shows("#10395 · Hard · Algorithm · python · Free", "Rearrange the array.", "- ints only", "def modify_array(arr)",
		"Input: [2, 1]", "3 hints available — press h", "Test 1/3")
	h.press("3")
	h.shows("3 hints available. Press h to reveal the first.")
	h.hides("SPOILER", "AUTHOR")
}

func TestOpenUnsupportedLanguage(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.model.deps.Config.DefaultLanguage = "r"
	h.press("enter")
	h.wantArgs("get_dataset_schema", map[string]any{"code_type": 1})
	h.shows("Analytical · sql", "int64")
}

func TestReturnToCatalog(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.press("f", "/", "a", "enter", "enter", "e")
	n := h.count("list_questions")
	h.press("esc")
	h.shows("›●   2005", "Access: Free", "Search: a")
	if h.count("list_questions") != n {
		t.Error("going back loaded the catalog again")
	}
	h.press("q")
	if !h.quit {
		t.Error("q did not quit")
	}
}

func TestEditor(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.edit = func(path string) { write(t, path, "SELECT my_answer") }
	h.press("enter", "e")

	dir := filepath.Join(h.root, analyticalDir)
	want := editor.OpenTarget{
		ProblemDir: dir, SolutionPath: filepath.Join(dir, "solution.sql"), ProblemDocPath: filepath.Join(dir, "problem.md"), SplitProblem: true,
	}
	if len(h.opened) != 1 || h.opened[0] != want {
		t.Errorf("opened %+v, want %+v", h.opened, want)
	}
	for _, name := range []string{"problem.md", "AGENTS.md", "CLAUDE.md", ".stratachisel/problem.json"} {
		if h.file(analyticalDir, name) == "" {
			t.Errorf("%s is empty", name)
		}
	}
	if !strings.Contains(h.file("AGENTS.md"), "Socratic") {
		t.Error("the workspace has no tutor instructions")
	}
	h.shows("SELECT my_answer", "saved locally", "Editor closed — press r to run or s to submit")

	h.edit = nil
	h.press("e")
	if got := h.file(analyticalDir, "solution.sql"); got != "SELECT my_answer" {
		t.Errorf("the solution was overwritten: %q", got)
	}

	h.editErr = errors.New("no editor found")
	h.press("e")
	h.shows("no editor found")
	h.send(editorClosed{errors.New("exit status 1")})
	h.shows("the editor failed: exit status 1")
}

// TestEditorProcess runs a real program and a real process, which the harness
// cannot do.
func TestEditorProcess(t *testing.T) {
	if path := os.Getenv("STRATACHISEL_TEST_EDIT"); path != "" {
		write(t, path, "SELECT from_process")
		return
	}
	h := newHarness(t, FilterState{})
	h.press("enter")
	h.model.deps.BuildEditorCmd = func(_ config.Config, target editor.OpenTarget) (*exec.Cmd, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestEditorProcess$")
		cmd.Env = append(os.Environ(), "STRATACHISEL_TEST_EDIT="+target.SolutionPath)
		cmd.Stdin, cmd.Stdout = strings.NewReader(""), io.Discard // the program's input never ends
		return cmd, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	input, _ := io.Pipe() // which never has anything to read
	program := tea.NewProgram(quitAfterEdit{h.model}, tea.WithContext(ctx), tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutSignalHandler())
	go program.Send(key("e"))
	final, err := program.Run()
	if err != nil {
		t.Fatal(err)
	}
	h.model = final.(quitAfterEdit).Model
	h.shows("SELECT from_process", "Editor closed")
}

type quitAfterEdit struct{ Model }

func (quitAfterEdit) Init() tea.Cmd { return nil }

func (q quitAfterEdit) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := q.Model.Update(msg)
	if _, ok := msg.(editorClosed); ok {
		cmd = tea.Quit
	}
	return quitAfterEdit{model.(Model)}, cmd
}

const failedCheck = `{"is_correct":false,"recorded_as_user_solution":true,
	"user_results":{"results":{"index":[0,1],"columns":["n"],"data":[[1],[2]]},"execution_time":0.0125},
	"results_diff":{"missing_author_rows_ids":[1],"missing_user_rows_ids":[0,1,2]}}`

func TestRunAnalytical(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.fake.payloads["run_code"] = `{"user_results":{"results":{"index":[0],"columns":["share"],"data":[[0.5]]},"execution_time":0.0125}}`
	h.press("enter")
	if h.count("run_code") != 0 {
		t.Fatal("code ran without being asked to")
	}
	h.press("r")
	h.wantArgs("run_code", map[string]any{"question_id": 2005, "code_type": 1, "code": h.file(analyticalDir, "solution.sql")})
	h.shows("[Output]", "Ran in 12.5 ms", "share", "0.5", "1 row", "saved locally")

	h.fake.payloads["run_code"] = `{"user_results":{"results":42,"execution_time":0.0125}}`
	h.press("r")
	h.shows("42")
	h.fake.payloads["run_code"] = `{"user_results":{"error":"relation \"x\" does not exist"}}`
	h.press("r")
	h.shows("ERROR", `relation "x" does not exist`)

	h.fake.errs["run_code"] = errors.New("connection refused")
	h.press("r")
	h.shows("connection refused")
	if h.model.problem.busy != 0 {
		t.Error("still busy after an error")
	}
	write(t, filepath.Join(h.root, analyticalDir, "solution.sql"), " \n")
	h.press("r")
	h.shows("solution.sql is empty")
}

func TestSubmitAnalytical(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.fake.payloads["check_solution"] = failedCheck
	h.press("enter", "s")
	h.shows("nothing to submit yet")
	if h.count("check_solution") != 0 {
		t.Fatal("untouched starter code was submitted")
	}

	h.edit = func(path string) { write(t, path, "SELECT 1") }
	h.press("e", "s")
	h.wantArgs("check_solution", map[string]any{"question_id": 2005, "code": "SELECT 1", "code_type": 1, "written_by": "user"})
	h.shows("FAIL  Submission", "Recorded: yes (user)", "Time: 12.5 ms",
		"Missing rows: 3 expected, not in your output", "Extra rows: 1 in your output, not expected (#1)")

	// The solution is read again each time, as editors can stay open.
	write(t, filepath.Join(h.root, analyticalDir, "solution.sql"), "SELECT 2")
	h.fake.payloads["check_solution"] = `{"is_correct":true,"recorded_as_user_solution":false,"user_results":{"results":7}}`
	h.press("a")
	h.wantArgs("check_solution", map[string]any{"code": "SELECT 2", "written_by": "assistant"})
	h.shows("PASS  Dry check as assistant", "Recorded: no (assistant)")
	h.press("1")
	h.shows("SELECT 2")
}

func TestFunctionQuestion(t *testing.T) {
	h := openAlgorithm(t)
	h.fake.payloads["run_function_tests"] = `{"passed":true,"input":"[2, 1]","expected_output":"[1, 2]","user_output":"[1, 2]"}`
	h.press("r")
	h.wantArgs("run_function_tests", map[string]any{"question_id": 10395, "question_type": "algorithm", "test_id": 7})
	h.shows("PASS  Test 1/3", "Expected: [1, 2]", "Actual: [1, 2]")
	h.press("]", "]")
	h.shows("Test 3/3")
	h.press("r")
	h.wantArgs("run_function_tests", map[string]any{"test_id": 9})
	h.press("]")
	h.shows("Test 1/3")
	h.press("[")
	h.shows("Test 3/3")

	h.fake.payloads["check_function_solution"] = `{"is_correct":false,"tests_passed":1,"tests_total":3,"recorded_as_user_solution":true,
		"failed_tests":[{"id":8,"input":"[]","expected_output":"[]","user_output":"\"NameError: x\\n\""}]}`
	h.press("s")
	h.wantArgs("check_function_solution", map[string]any{"written_by": "user", "question_type": "algorithm"})
	h.shows("FAIL  Submission", "Failed: 1/3 tests passed", "Recorded: yes (user)", "Test 8", "NameError: x")
	h.fake.payloads["check_function_solution"] = `{"is_correct":true,"tests_passed":3,"tests_total":3}`
	h.press("a")
	h.wantArgs("check_function_solution", map[string]any{"written_by": "assistant"})
	h.shows("PASS  Dry check as assistant", "Passed 3/3 tests", "Recorded: no (assistant)")

	h.press("l")
	h.shows("Only analytical questions have several languages")
}

func TestDebugMode(t *testing.T) {
	h := newHarness(t, FilterState{QuestionType: "stats_coding", Mode: "debug"})
	h.press("enter")
	h.wantArgs("get_question", map[string]any{"mode": "debug"})
	h.shows("python (numpy), debug mode", "def z_test(x1):")
	h.fake.payloads["run_function_tests"] = `{"passed":false,"error":"Boom"}`
	h.press("r")
	h.wantArgs("run_function_tests", map[string]any{"framework": "numpy", "mode": "debug", "test_id": 3})
	h.shows("Input: x1 = 1", "Boom")
	h.press("h") // the only hint does not need a confirmation
	h.shows("Hint 1 of 1", "SPOILER-ONLY")
}

func TestBusy(t *testing.T) {
	h := openAlgorithm(t)
	h.fake.payloads["check_function_solution"] = `{"is_correct":true}`
	h.press("e")
	cmd := h.model.problemKey("s")
	h.shows("Submitting…")
	h.press("s")
	h.shows("Wait for the current action to finish")
	h.do(cmd)
	if n := h.count("check_function_solution"); n != 1 {
		t.Errorf("submitted %d times", n)
	}
}

func TestHints(t *testing.T) {
	h := openAlgorithm(t)
	h.press("h")
	h.shows("[Hints]", "Hint 1 of 3", "SPOILER-ONE")
	h.hides("SPOILER-TWO")
	h.press("h")
	h.shows("Hint 2 of 3", "SPOILER-TWO")
	h.hides("SPOILER-LAST")
	for _, answer := range []string{"n", "esc", "enter", "h"} {
		h.press("h")
		h.shows("Final hint often contains the full solution. Reveal? [y/N]")
		h.press(answer)
		h.shows("Cancelled")
		h.hides("SPOILER-LAST", "[y/N]")
	}
	h.press("h", "y")
	h.shows("Hint 3 of 3", "SPOILER-LAST")
	h.press("h")
	h.shows("You have seen all hints")
}

func TestAuthorSolution(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.press("enter", "v")
	h.shows("Show the author's complete solution? [y/N]")
	h.press("n")
	if h.count("get_question") != 1 {
		t.Fatal("the solution was requested without a confirmation")
	}
	h.press("4")
	h.hides("AUTHOR", "Author")
	h.press("v", "y")
	h.wantArgs("get_question", map[string]any{"question_id": 2005, "include_solution": true})
	h.shows("[Author]", "SELECT AUTHOR_SQL", "Other languages (press l): python")

	// The solution must not end up in the user's files.
	h.press("e")
	if strings.Contains(h.file(analyticalDir, "problem.md")+h.file(analyticalDir, ".stratachisel/problem.json"), "AUTHOR") {
		t.Error("the author's solution was saved")
	}
}

func TestReset(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.press("enter", "R")
	h.shows("nothing to reset")
	h.edit = func(path string) { write(t, path, "SELECT mine") }
	h.press("e", "R")
	h.shows("Replace solution.sql with starter code? Your code will be lost. [y/N]")
	h.press("n")
	if got := h.file(analyticalDir, "solution.sql"); got != "SELECT mine" {
		t.Fatalf("the solution was reset without a confirmation: %q", got)
	}
	h.press("R", "y")
	h.shows("back to the starter code", "-- Tables: fb_active_users")
	if got := h.file(analyticalDir, "solution.sql"); strings.Contains(got, "mine") {
		t.Errorf("solution = %q", got)
	}
}

func TestLanguage(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.press("enter", "l")
	h.shows("Language: [sql] python  polars")
	h.press("esc", "l", "enter") // cancelled, and unchanged
	if h.count("get_dataset_schema") != 0 {
		t.Error("the schema was loaded without a change")
	}
	h.press("l", "right", "enter")
	h.wantArgs("get_dataset_schema", map[string]any{"question_id": 2005, "code_type": 2})
	h.shows("Analytical · python", "int64", "import pandas as pd", "Switched to python")
	if _, err := os.Stat(h.root); !errors.Is(err, os.ErrNotExist) {
		t.Error("switching the language created a folder")
	}

	h.edit = func(path string) { write(t, path, "import pandas") }
	h.press("e", "l", "j", "enter")
	h.shows("Analytical · polars", "import pandas", "Kept your code in solution.py, now set to polars; press R to start fresh")
	h.press("R", "y")
	h.shows("import polars as pl")

	// The folder remembers the language.
	h.press("q", "enter")
	h.shows("Analytical · polars", "saved locally")
}

func TestConceptQuestion(t *testing.T) {
	h := newHarness(t, FilterState{QuestionType: "technical"})
	h.press("enter")
	h.shows("How would you measure comfort?", "This is a concept question")
	h.hides("AUTHOR", "scaffolded")
	h.press("e")
	h.shows("concept question, which has no code to write")
	for _, k := range []string{"r", "s", "a"} {
		h.press(k)
		h.shows("Concept questions can only be checked on the StrataScratch website")
	}
	h.press("v", "y")
	h.shows("AUTHOR_ANSWER")
}

func TestProgress(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.fake.payloads["get_my_progress"] = `{"user":{"username":"andrew","plan":{"name":"Free"}},"educational":{"total_attempts":9,"questions_attempted":3,"questions_solved":2}}`
	h.fake.payloads["get_my_attempts"] = `{"count":1,"attempts":[{"id":1,"question_id":2005,"created":"2026-01-02T03:04:05Z","code_type":1,"is_correct":true,"is_solution_submission":true}]}`
	h.press("P")
	h.wantArgs("get_my_attempts", map[string]any{"question_type": "educational", "limit": recentAttempts})
	h.shows("Progress", "andrew · Free plan", "Analytical", "Analytical attempts", "2005", "PASS")
	for _, k := range []string{"P", "q", "esc"} {
		h.press(k)
		h.shows("Share of Active Users")
		if h.quit {
			t.Fatalf("%s quit instead of closing the overlay", k)
		}
		h.press("P")
	}
	h.press("esc", "enter", "P")
	h.shows("Analytical attempts")
	h.press("esc")
	h.shows("Calculate the share.")

	h.fake.errs["get_my_attempts"] = errors.New("attempts are down")
	h.press("P")
	h.shows("andrew · Free plan", "attempts are down")
	h.fake.errs["get_my_progress"] = errors.New("progress is down")
	h.press("P", "P")
	h.shows("progress is down")
}

func TestHelp(t *testing.T) {
	h := newHarness(t, FilterState{})
	h.press("?")
	h.shows("Keys in the catalog", "Filter by difficulty")
	h.press("?", "enter", "?")
	h.shows("Keys in the workspace", "Reveal the next hint")
	h.press("q")
	h.shows("Calculate the share.")
}

func TestSizes(t *testing.T) {
	h := openAlgorithm(t)
	h.fake.payloads["run_function_tests"] = `{"passed":false,"input":"[2, 1]","expected_output":"[1, 2]","user_output":"` + strings.Repeat("long ", 60) + `"}`
	h.fake.payloads["get_my_progress"] = `{"user":{"username":"andrew","plan":{"name":"Free"}}}`
	h.fake.payloads["get_my_attempts"] = `{"attempts":[]}`

	h.press("tab", "tab")
	h.shows("[Problem]", "[Solution]") // both panes
	h.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	h.checkLayout()
	h.shows("[Problem] Solution", "Rearrange the array.")
	h.hides("Starter code")
	h.press("tab")
	h.shows("[Solution]", "Starter code")
	h.hides("Rearrange the array.")
	h.press("tab", "r")
	h.shows("[Output]", "FAIL  Test 1/3") // the result is brought into view

	for _, size := range [][2]int{{130, 36}, {100, 24}, {99, 30}, {80, 24}, {41, 13}, {minWidth, minHeight}, {20, 5}, {0, 0}, {250, 80}} {
		h.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if size[0] < minWidth {
			_ = h.model.View()
			continue
		}
		h.press("tab", "j", "G", "g", "pgdown", "k", "1", "2", "3", "?", "j", "esc", "P", "esc", "l", "[", "]")
		h.press("q", "?", "esc", "j", "/", "x", "esc", "enter")
	}
}

func TestScrolling(t *testing.T) {
	h := openAlgorithm(t)
	h.send(tea.WindowSizeMsg{Width: 120, Height: 16})
	h.press("j")
	if h.model.problem.left.YOffset != 1 || h.model.problem.right.YOffset != 0 {
		t.Errorf("offsets = %d, %d", h.model.problem.left.YOffset, h.model.problem.right.YOffset)
	}
	h.press("G")
	h.shows("3 hints available — press h")
	h.press("g")
	wheel := tea.MouseMsg{X: 10, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress}
	h.send(wheel)
	if got := h.model.problem.left.YOffset; got != wheelLines {
		t.Errorf("the wheel scrolled to %d", got)
	}
	wheel.X = 100 // over the other pane, which fits
	h.send(wheel)
	if h.model.problem.left.YOffset != wheelLines || h.model.problem.right.YOffset != 0 {
		t.Error("the wheel scrolled the wrong pane")
	}
}

func TestPasteIsNotCommands(t *testing.T) {
	h := openAlgorithm(t)
	h.press("e")
	n := len(h.fake.calls)
	h.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("sar"), Paste: true})
	if len(h.fake.calls) != n {
		t.Errorf("pasted text ran %v", h.fake.calls[n:])
	}
}

func TestCtrlCAlwaysQuits(t *testing.T) {
	for _, keys := range [][]string{{}, {"/"}, {"?"}, {"enter"}, {"enter", "v"}, {"enter", "l"}} {
		h := newHarness(t, FilterState{})
		h.press(keys...)
		h.press("ctrl+c")
		if !h.quit {
			t.Errorf("Ctrl+C did not quit after %v", keys)
		}
	}
}

func TestFitLines(t *testing.T) {
	m := Model{color: true}
	red, reset := "\x1b[31m", "\x1b[0m"
	got := m.content(6, func(p *render.Printer) {
		p.Line(render.Red, "one two\nthree")
		p.Line(render.Plain, "    x")
	})
	want := red + "one" + reset + "\n" + red + "two" + reset + "\n" + red + "three" + reset + "\n    x"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := spread("left side", "right", 10); got != "lef… right" {
		t.Errorf("spread = %q", got)
	}
}
