package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/auth"
	"github.com/Andrew-Girgis/stratachisel/internal/config"
	"github.com/Andrew-Girgis/stratachisel/internal/editor"
	"github.com/Andrew-Girgis/stratachisel/internal/mcp"
	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/Andrew-Girgis/stratachisel/internal/workspace"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	maxRows  = 200 // of a result; more are slow to render and tedious to scroll
	moreRows = "see them with `stratachisel run --all`"
)

// operation is work in the background, such as an API call.
type operation struct {
	id    int
	label string
}

// operationDone carries the result of an operation. Results that nobody waits
// for anymore are recognized by their ID and dropped.
type operationDone struct {
	id  int
	msg tea.Msg
}

type (
	userLoaded struct {
		user *strata.User
		err  error
	}
	catalogLoaded struct {
		list  *strata.QuestionList
		local map[int]string
		err   error
	}
	localLoaded struct {
		local map[int]string
		err   error
	}
	questionOpened struct {
		session  session
		solution solution
		err      error
	}
	progressLoaded struct {
		progress    *strata.Progress
		attempts    *strata.AttemptList
		params      strata.GetMyAttemptsParams
		err         error
		attemptsErr error
	}
	editorReady struct {
		solution solution
		err      error
	}
	editorClosed struct{ err error }
	// codeChecked is the result of running or grading a solution.
	codeChecked struct {
		solution solution
		output   func(*render.Printer)
		err      error
	}
	languageSwitched struct {
		session  session
		solution solution
		err      error
	}
	solutionReset struct {
		solution solution
		err      error
	}
	authorLoaded struct {
		question *strata.Question
		err      error
	}
)

// start runs fn in the background, with label beside the spinner until it is done.
func (m *Model) start(label string, fn func(context.Context) tea.Msg) (id int, cmd tea.Cmd) {
	m.lastOperation++
	id = m.lastOperation
	m.operations = append(m.operations[:len(m.operations):len(m.operations)], operation{id, label})
	cmd = func() tea.Msg { return operationDone{id, fn(context.Background())} }
	if len(m.operations) == 1 {
		cmd = tea.Batch(cmd, m.spinner.Tick)
	}
	return id, cmd
}

// session is a question and the version of it that the user works on.
type session struct {
	root     string
	question *strata.Question
	variant  render.Variant
}

// solution is the user's code, or the starter code if there is no folder yet.
type solution struct {
	dir  string                 // "" if there is no folder
	meta *workspace.ProblemMeta // nil if there is no code to write
	code string
	// variantChanged reports that the code was written for another language,
	// framework or mode than the folder is now set to.
	variantChanged bool
}

func (s solution) path() string { return filepath.Join(s.dir, s.meta.SolutionFile) }

func (s session) options() workspace.ScaffoldOptions {
	return workspace.ScaffoldOptions{CodeType: s.variant.CodeType, QuestionType: s.variant.QuestionType, Framework: s.variant.Framework}
}

// findLocal returns the folder of a question, or a nil meta if there is none.
func findLocal(root string, id int, qtype string) (dir string, meta *workspace.ProblemMeta, err error) {
	dir, meta, err = workspace.FindByID(root, id)
	if errors.Is(err, os.ErrNotExist) || err == nil && meta.QuestionType != qtype {
		return "", nil, nil
	}
	return dir, meta, err
}

// read returns the user's solution without changing anything.
func (s session) read() (solution, error) {
	dir, meta, err := findLocal(s.root, s.question.ID, s.variant.QuestionType)
	if err != nil {
		return solution{}, err
	}
	if meta == nil {
		code, meta, err := workspace.Preview(s.root, s.question, s.options())
		return solution{meta: meta, code: code}, err
	}
	code, err := workspace.ReadSolution(dir, meta)
	if errors.Is(err, os.ErrNotExist) {
		err = nil // it is created again when it is needed
	}
	return solution{dir: dir, meta: meta, code: code}, err
}

// scaffold creates or refreshes the question's folder, keeping existing code.
func (s session) scaffold() (solution, error) {
	res, err := workspace.Scaffold(s.root, s.question, s.options())
	if err != nil {
		return solution{}, err
	}
	code, err := workspace.ReadSolution(res.ProblemDir, res.Meta)
	return solution{dir: res.ProblemDir, meta: res.Meta, code: code, variantChanged: res.VariantChanged}, err
}

// ensure is read, but creates what is missing. It leaves a folder that is
// complete alone, as rewriting problem.md would disturb editors that show it.
func (s session) ensure() (solution, error) {
	sol, err := s.read()
	if err != nil {
		return sol, err
	}
	if sol.dir != "" && sol.meta.CodeType == s.variant.CodeType &&
		sol.meta.Framework == s.variant.Framework && sol.meta.Mode == s.question.Mode {
		if _, err := os.Stat(sol.path()); err == nil {
			return sol, nil
		}
	}
	return s.scaffold()
}

func fetch(ctx context.Context, client *strata.Client, id int, v render.Variant, withSolution bool) (*strata.Question, error) {
	params := strata.GetQuestionParams{
		QuestionID:      id,
		QuestionType:    v.QuestionType,
		IncludeSolution: withSolution,
		Mode:            v.Mode,
		Framework:       v.Framework,
	}
	if !strata.IsFunctionType(v.QuestionType) && v.QuestionType != strata.QuestionTypeTechnical {
		params.CodeType = v.CodeType
	}
	return client.GetQuestion(ctx, params)
}

// openQuestion fetches a question in the version that its folder is set to, or
// else the one that the configuration and mode ask for.
func openQuestion(ctx context.Context, client *strata.Client, cfg config.Config, root string, id int, qtype, mode string) tea.Msg {
	dir, meta, err := findLocal(root, id, qtype)
	if err != nil {
		return questionOpened{err: err}
	}
	v := render.Variant{QuestionType: qtype, CodeType: strata.CodeTypePython, Mode: mode}
	if qtype == strata.QuestionTypeEducational {
		if v.CodeType, err = strata.ParseCodeType(cfg.DefaultLanguage); err != nil {
			return questionOpened{err: fmt.Errorf("default_language: %w", err)}
		}
	}
	if dir != "" {
		v.CodeType = meta.CodeType
		v.Framework = meta.Framework
		if v.Mode == "" {
			v.Mode = meta.Mode
		}
	}

	q, err := fetch(ctx, client, id, v, false)
	if err != nil {
		return questionOpened{err: err}
	}
	if q.Mode != "" {
		v.Mode = q.Mode
	}
	s := session{root: root, question: q, variant: v}
	if qtype == strata.QuestionTypeEducational && !q.Supports(v.CodeType) {
		if s, err = s.withLanguage(ctx, client, languages(q)[0]); err != nil {
			return questionOpened{err: err}
		}
	}
	sol, err := s.read()
	if qtype == strata.QuestionTypeTechnical {
		err = nil // there is no code to write, but plenty to read
	}
	if sol.meta != nil && s.variant.Framework == "" {
		s.variant.Framework = sol.meta.Framework
	}
	return questionOpened{session: s, solution: sol, err: err}
}

// languages returns the languages that an analytical question can be solved in.
func languages(q *strata.Question) []strata.CodeType {
	var list []strata.CodeType
	for _, name := range q.SupportedLanguages {
		if ct, err := strata.ParseCodeType(name); err == nil {
			list = append(list, ct)
		}
	}
	if len(list) == 0 {
		for ct := strata.CodeTypeSQL; ct <= strata.CodeTypePolars; ct++ {
			list = append(list, ct)
		}
	}
	return list
}

// withLanguage returns the session with another language, in which the columns of
// the datasets have other types.
func (s session) withLanguage(ctx context.Context, client *strata.Client, ct strata.CodeType) (session, error) {
	schema, err := client.GetDatasetSchema(ctx, s.question.ID, ct)
	if err != nil {
		return s, err
	}
	q := *s.question
	q.Datasets = schema.Datasets
	s.question, s.variant.CodeType = &q, ct
	return s, nil
}

func (s session) switchLanguage(ctx context.Context, client *strata.Client, ct strata.CodeType) tea.Msg {
	s, err := s.withLanguage(ctx, client, ct)
	if err != nil {
		return languageSwitched{err: err}
	}
	sol, err := s.read()
	if err == nil && sol.dir != "" {
		sol, err = s.scaffold()
	}
	return languageSwitched{session: s, solution: sol, err: err}
}

// codeToSend returns the solution to send to StrataScratch, creating it if needed.
func (s session) codeToSend() (solution, error) {
	sol, err := s.ensure()
	if err == nil && strings.TrimSpace(sol.code) == "" {
		err = fmt.Errorf("%s is empty; press e to edit it", sol.meta.SolutionFile)
	}
	return sol, err
}

// run runs the solution without grading it. test is the index of the sample test
// to use for function-style questions.
func (s session) run(ctx context.Context, client *strata.Client, test int) tea.Msg {
	sol, err := s.codeToSend()
	if err != nil {
		return codeChecked{solution: sol, err: err}
	}
	done := codeChecked{solution: sol}
	q := s.question
	if !strata.IsFunctionType(s.variant.QuestionType) {
		res, err := client.RunCode(ctx, q.ID, sol.code, s.variant.CodeType)
		done.err = err
		done.output = func(p *render.Printer) { p.RunResult(res, maxRows, moreRows) }
		return done
	}
	t := q.Tests[test]
	res, err := client.RunFunctionTests(ctx, strata.RunFunctionTestsParams{
		QuestionID: q.ID, QuestionType: s.variant.QuestionType, Code: sol.code, TestID: &t.ID,
		Framework: s.variant.Framework, Mode: s.variant.Mode,
	})
	done.err = err
	done.output = func(p *render.Printer) {
		p.TestResult(res, fmt.Sprintf("Test %d/%d", test+1, len(q.Tests)), t.NamedInput)
	}
	return done
}

// check grades the solution. Only code written by the user is recorded in their
// solve history.
func (s session) check(ctx context.Context, client *strata.Client, writtenBy string) tea.Msg {
	sol, err := s.codeToSend()
	if err != nil {
		return codeChecked{solution: sol, err: err}
	}
	title := "Submission"
	if writtenBy == strata.WrittenByAssistant {
		title = "Dry check as assistant, not in your solve history"
	}
	done := codeChecked{solution: sol}
	q := s.question
	if !strata.IsFunctionType(s.variant.QuestionType) {
		res, err := client.CheckSolution(ctx, strata.CheckSolutionParams{
			QuestionID: q.ID, Code: sol.code, CodeType: s.variant.CodeType, WrittenBy: writtenBy,
		})
		done.err = err
		done.output = func(p *render.Printer) { p.CheckResult(res, title, writtenBy, maxRows, moreRows) }
		return done
	}
	res, err := client.CheckFunctionSolution(ctx, strata.CheckFunctionSolutionParams{
		QuestionID: q.ID, QuestionType: s.variant.QuestionType, Code: sol.code, WrittenBy: writtenBy,
		Framework: s.variant.Framework, Mode: s.variant.Mode,
	})
	done.err = err
	done.output = func(p *render.Printer) { p.FunctionCheckResult(res, q.Tests, title, writtenBy) }
	return done
}

func (s session) reset(dir string) tea.Msg {
	if _, err := workspace.ResetSolution(dir, s.question, s.options()); err != nil {
		return solutionReset{err: err}
	}
	sol, err := s.read()
	return solutionReset{solution: sol, err: err}
}

// buildEditorCmd is the default for Dependencies.BuildEditorCmd.
func buildEditorCmd(cfg config.Config, target editor.OpenTarget) (*exec.Cmd, error) {
	spec, err := editor.Resolve("", cfg)
	if err != nil {
		return nil, err
	}
	return editor.BuildCommand(spec, target)
}

// errorText words an error for the user.
func errorText(err error) string {
	switch {
	case errors.Is(err, auth.ErrNotLoggedIn):
		return auth.ErrNotLoggedIn.Error()
	case errors.Is(err, mcp.ErrUnauthorized):
		return "StrataScratch did not accept your saved login; quit and run `stratachisel login`"
	}
	return render.Printable(err.Error())
}
