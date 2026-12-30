package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/editor"
	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/Andrew-Girgis/stratachisel/internal/workspace"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// workTab is what the right pane shows.
type workTab int

const (
	tabSolution workTab = iota
	tabOutput
	tabHints
	tabAuthor // only offered once the user has asked for the author's solution
)

var workTabLabels = []string{"Solution", "Output", "Hints", "Author"}

// workView is the workspace of one question.
type workView struct {
	session
	solution solution
	busy     int // the operation in progress, or 0; there is one at a time

	test   int                   // index of the sample test to run
	output func(*render.Printer) // nil before the first run
	hints  int                   // how many have been revealed
	author *strata.Question      // nil until it has been revealed

	tab         workTab
	rightFocus  bool // or else keys scroll the problem
	left, right viewport.Model
	picker      *languagePicker // nil unless it is open
}

type languagePicker struct {
	languages []strata.CodeType
	cursor    int
}

func (w *workView) isFunction() bool { return strata.IsFunctionType(w.variant.QuestionType) }

func (m *Model) questionOpened(msg questionOpened) {
	if msg.err != nil {
		if _, ok := errors.AsType[*strata.UpgradeRequiredError](msg.err); ok {
			m.showNotice("Upgrade required", errorText(msg.err))
			return
		}
		m.fail("Could not open the question", msg.err)
		return
	}
	m.input, m.confirm = nil, nil
	m.problem = &workView{session: msg.session, solution: msg.solution}
	m.layoutProblem()
}

// splitPanes reports whether both panes are visible.
func (m *Model) splitPanes() bool { return m.width >= splitWidth }

// paneAt returns the pane in a column of the screen.
func (m *Model) paneAt(x int) *viewport.Model {
	w := m.problem
	right := w.rightFocus
	if m.splitPanes() {
		right = x >= m.width/2
	}
	if right {
		return &w.right
	}
	return &w.left
}

func scroll(v *viewport.Model, lines int) { v.SetYOffset(v.YOffset + lines) }

// setContent replaces the text of a pane, keeping the scroll position if it can.
func setContent(v *viewport.Model, text string, width, height int) {
	v.Width, v.Height = width, height
	v.SetContent(text)
	v.SetYOffset(v.YOffset)
}

// layoutProblem renders the panes for the current size and state.
func (m *Model) layoutProblem() {
	w := m.problem
	if w == nil || m.width < minWidth || m.height < minHeight {
		return
	}
	leftWidth, rightWidth := m.width, m.width
	if m.splitPanes() {
		leftWidth = m.width / 2
		rightWidth = m.width - leftWidth
	}
	leftWidth, rightWidth = leftWidth-boxFrame, rightWidth-boxFrame
	height := m.height - 4 - 2 - 1 // header and footer, border, and tabs
	setContent(&w.left, m.content(leftWidth, m.printProblem), leftWidth, height)
	setContent(&w.right, m.content(rightWidth, m.printRight), rightWidth, height)
}

// show switches the right pane to a tab, from its top.
func (m *Model) show(tab workTab) {
	m.problem.tab, m.problem.rightFocus = tab, true
	m.problem.right.SetYOffset(0)
	m.layoutProblem()
}

func (m *Model) printProblem(p *render.Printer) {
	w := m.problem
	p.Question(w.question, w.variant.Framework)
	if n := len(w.question.Hints); n > 0 {
		p.Blank()
		p.Line(render.Dim, render.Plural(n, "hint")+" available — press h")
	}
}

func (m *Model) printRight(p *render.Printer) {
	w := m.problem
	switch w.tab {
	case tabSolution:
		m.printSolution(p)
	case tabOutput:
		if w.output == nil {
			p.Line(render.Dim, "No output yet. Press r to run your solution, s to submit it, or a to check it without recording it.")
			return
		}
		w.output(p)
	case tabHints:
		m.printHints(p)
	case tabAuthor:
		if w.author != nil {
			p.Solution(w.author, w.variant, "press l")
		}
	}
}

func (m *Model) printSolution(p *render.Printer) {
	w := m.problem
	switch {
	case w.solution.meta == nil:
		p.Line(render.Dim, "This is a concept question: think about your answer, then press v to compare it with the author's.")
		return
	case w.solution.dir == "":
		p.Line(render.Dim, "Starter code. Press e to save it and open your editor.")
	default:
		p.Line(render.Dim, shortPath(w.solution.path()))
	}
	p.Blank()
	for line := range strings.SplitSeq(strings.TrimRight(render.Printable(w.solution.code), "\n"), "\n") {
		style := render.Plain
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "--") || strings.HasPrefix(trimmed, "#") {
			style = render.Dim
		}
		p.Line(style, line)
	}
}

// shortPath abbreviates the home folder, like shells do.
func shortPath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
			return filepath.Join("~", rel)
		}
	}
	return path
}

func (m *Model) printHints(p *render.Printer) {
	w := m.problem
	total := len(w.question.Hints)
	switch {
	case total == 0:
		p.Line(render.Dim, "StrataScratch has no hints for this question.")
		return
	case w.hints == 0:
		p.Line(render.Dim, render.Plural(total, "hint")+" available. Press h to reveal the first.")
		return
	}
	for i, hint := range w.question.Hints[:w.hints] {
		if i > 0 {
			p.Blank()
		}
		p.Line(render.Bold, hintTitle(i+1, total))
		p.Markdown(hint)
	}
	if w.hints < total {
		p.Blank()
		p.Line(render.Dim, "Press h for the next hint.")
	}
}

func (m *Model) problemKey(key string) tea.Cmd {
	w := m.problem
	pane := &w.left
	if w.rightFocus {
		pane = &w.right
	}
	switch key {
	case "esc", "q":
		m.problem = nil
		return m.loadLocal()
	case "tab", "shift+tab":
		w.rightFocus = !w.rightFocus
	case "j", "down":
		scroll(pane, 1)
	case "k", "up":
		scroll(pane, -1)
	case "pgdown", "ctrl+f", " ":
		scroll(pane, pane.Height)
	case "pgup", "ctrl+b":
		scroll(pane, -pane.Height)
	case "ctrl+d":
		scroll(pane, pane.Height/2)
	case "ctrl+u":
		scroll(pane, -pane.Height/2)
	case "g", "home":
		pane.GotoTop()
	case "G", "end":
		pane.GotoBottom()
	case "1":
		m.reloadSolution()
		m.show(tabSolution)
	case "2":
		m.show(tabOutput)
	case "3":
		m.show(tabHints)
	case "4":
		if w.author != nil {
			m.show(tabAuthor)
		}
	case "[", "]":
		m.selectTest(map[string]int{"[": -1, "]": 1}[key])
	case "h":
		m.nextHint()
	case "e", "r", "s", "a", "l", "v", "R":
		if w.busy != 0 {
			m.warn("Wait for the current action to finish")
			return nil
		}
		return m.act(key)
	}
	return nil
}

// act handles the keys that work in the background.
func (m *Model) act(key string) tea.Cmd {
	w := m.problem
	client, s := m.deps.Client, w.session
	switch key {
	case "e":
		return m.work("Preparing files", func(context.Context) tea.Msg {
			sol, err := s.scaffold()
			return editorReady{sol, err}
		})
	case "r":
		if !m.canRun() {
			return nil
		}
		test := w.test
		return m.work("Running", func(ctx context.Context) tea.Msg { return s.run(ctx, client, test) })
	case "s":
		if !m.canRun() {
			return nil
		}
		if w.solution.dir == "" {
			// It would put a wrong answer in the user's solve history.
			m.warn("There is nothing to submit yet; press e to write a solution")
			return nil
		}
		return m.work("Submitting", func(ctx context.Context) tea.Msg { return s.check(ctx, client, strata.WrittenByUser) })
	case "a":
		if !m.canRun() {
			return nil
		}
		return m.work("Checking", func(ctx context.Context) tea.Msg { return s.check(ctx, client, strata.WrittenByAssistant) })
	case "l":
		m.openPicker()
	case "v":
		if w.author != nil {
			m.show(tabAuthor)
			return nil
		}
		m.ask("Show the author's complete solution?", func(m *Model) tea.Cmd {
			return m.work("Loading the solution", func(ctx context.Context) tea.Msg {
				q, err := fetch(ctx, client, s.question.ID, s.variant, true)
				return authorLoaded{q, err}
			})
		})
	case "R":
		if w.solution.dir == "" {
			m.say("There is nothing to reset; the question has no folder yet")
			return nil
		}
		dir := w.solution.dir
		m.ask(fmt.Sprintf("Replace %s with starter code? Your code will be lost.", w.solution.meta.SolutionFile), func(m *Model) tea.Cmd {
			return m.work("Resetting", func(context.Context) tea.Msg { return s.reset(dir) })
		})
	}
	return nil
}

func (m *Model) work(label string, fn func(context.Context) tea.Msg) tea.Cmd {
	id, cmd := m.start(label, fn)
	m.problem.busy = id
	return cmd
}

func (m *Model) ask(question string, yes func(*Model) tea.Cmd) {
	m.confirm = &confirmation{question, yes}
}

// canRun explains why a question cannot be run or graded, if that is so.
func (m *Model) canRun() bool {
	w := m.problem
	switch w.variant.QuestionType {
	case strata.QuestionTypeTechnical, strata.QuestionTypeVisual:
		m.warn(fmt.Sprintf("%s questions can only be checked on the StrataScratch website", render.TypeLabels[w.variant.QuestionType]))
		return false
	}
	if w.isFunction() && len(w.question.Tests) == 0 {
		m.warn("StrataScratch has no sample tests for this question")
		return false
	}
	return true
}

func (m *Model) selectTest(by int) {
	w := m.problem
	n := len(w.question.Tests)
	if !w.isFunction() || n == 0 {
		m.say("This question has no sample tests to choose from")
		return
	}
	w.test = (w.test + by + n) % n
	m.say(fmt.Sprintf("Press r to run test %d", w.test+1))
}

func hintTitle(n, total int) string { return fmt.Sprintf("Hint %d of %d", n, total) }

// nextHint reveals one more hint, asking first if it is the last of several.
func (m *Model) nextHint() {
	w := m.problem
	total := len(w.question.Hints)
	reveal := func(m *Model) tea.Cmd {
		w := m.problem
		w.hints++
		m.show(tabHints)
		// Scroll to the start of the new hint.
		title := hintTitle(w.hints, total)
		for i, line := range strings.Split(m.content(w.right.Width, m.printRight), "\n") {
			if ansi.Strip(line) == title {
				w.right.SetYOffset(i)
			}
		}
		return nil
	}
	switch {
	case total == 0:
		m.say("StrataScratch has no hints for this question")
	case w.hints == total:
		m.show(tabHints)
		m.say("You have seen all hints")
	case w.hints == total-1 && total > 1:
		m.ask("Final hint often contains the full solution. Reveal?", reveal)
	default:
		reveal(m)
	}
}

func (m *Model) openPicker() {
	w := m.problem
	if w.variant.QuestionType != strata.QuestionTypeEducational {
		m.say("Only analytical questions have several languages")
		return
	}
	list := languages(w.question)
	w.picker = &languagePicker{list, max(slices.Index(list, w.variant.CodeType), 0)}
}

func (m *Model) pickerKey(key string) tea.Cmd {
	w := m.problem
	n := len(w.picker.languages)
	switch key {
	case "esc", "q":
		w.picker = nil
	case "right", "down", "l", "j", "tab":
		w.picker.cursor = (w.picker.cursor + 1) % n
	case "left", "up", "h", "k", "shift+tab":
		w.picker.cursor = (w.picker.cursor + n - 1) % n
	case "enter":
		ct := w.picker.languages[w.picker.cursor]
		w.picker = nil
		if ct == w.variant.CodeType {
			return nil
		}
		client, s := m.deps.Client, w.session
		return m.work("Switching to "+ct.String(), func(ctx context.Context) tea.Msg { return s.switchLanguage(ctx, client, ct) })
	}
	return nil
}

func (m *Model) pickerView() string {
	picker := m.problem.picker
	var labels []string
	for _, ct := range picker.languages {
		labels = append(labels, ct.String())
	}
	return m.paint(render.Bold, "Language:") + " " + m.tabs(labels, picker.cursor)
}

// workFinished handles the result of an action in the workspace.
func (m *Model) workFinished(msg tea.Msg) tea.Cmd {
	w := m.problem
	switch msg := msg.(type) {
	case editorReady:
		if msg.err != nil {
			m.fail("Could not create the files", msg.err)
			return nil
		}
		m.setSolution(msg.solution)
		return m.openEditor()
	case codeChecked:
		if msg.solution.meta != nil {
			m.setSolution(msg.solution)
		}
		if msg.err != nil {
			m.fail("Could not run your solution", msg.err)
			return nil
		}
		w.output = msg.output
		m.show(tabOutput)
	case languageSwitched:
		if msg.err != nil {
			m.fail("Could not switch the language", msg.err)
			return nil
		}
		w.session = msg.session
		m.setSolution(msg.solution)
		m.show(tabSolution)
		if !msg.solution.variantChanged {
			m.say("Switched to " + w.variant.CodeType.String())
		}
	case authorLoaded:
		if msg.err != nil {
			m.fail("Could not load the solution", msg.err)
			return nil
		}
		w.author = msg.question
		m.show(tabAuthor)
	case solutionReset:
		if msg.err != nil {
			m.fail("Could not reset the solution", msg.err)
			return nil
		}
		m.setSolution(msg.solution)
		m.show(tabSolution)
		m.say("Your solution is back to the starter code")
	}
	return nil
}

func (m *Model) setSolution(sol solution) {
	w := m.problem
	w.solution = sol
	m.layoutProblem()
	if sol.variantChanged {
		m.warn(fmt.Sprintf("Kept your code in %s, now set to %s; press R to start fresh",
			sol.meta.SolutionFile, firstNonEmpty(sol.meta.Framework, sol.meta.Language)))
	}
}

func (m *Model) openEditor() tea.Cmd {
	sol := m.problem.solution
	cmd, err := m.deps.BuildEditorCmd(m.deps.Config, editor.OpenTarget{
		ProblemDir:     sol.dir,
		SolutionPath:   sol.path(),
		ProblemDocPath: filepath.Join(sol.dir, workspace.ProblemFile),
		SplitProblem:   m.deps.Config.SplitProblem,
	})
	if err != nil {
		m.fail("Could not open your editor", err)
		return nil
	}
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return editorClosed{err} })
}

func (m *Model) editorClosed(err error) {
	if m.problem == nil {
		return
	}
	m.reloadSolution()
	m.show(tabSolution)
	if err != nil {
		m.fail("Editor", fmt.Errorf("the editor failed: %w", err))
		return
	}
	if m.status.text != "" {
		return // the solution could not be read
	}
	switch m.problem.variant.QuestionType {
	case strata.QuestionTypeVisual:
		m.say("Editor closed — check your solution on the StrataScratch website")
	default:
		m.say("Editor closed — press r to run or s to submit")
	}
}

// reloadSolution picks up changes made to the solution in an editor.
func (m *Model) reloadSolution() {
	w := m.problem
	if w.solution.dir == "" {
		return
	}
	sol, err := w.read()
	if err != nil {
		m.fail("Could not read your solution", err)
		return
	}
	m.setSolution(sol)
}

func (m *Model) problemView() string {
	w := m.problem
	p := &render.Printer{Color: m.color}
	saved := m.paint(render.Dim, "not scaffolded yet")
	switch {
	case w.solution.dir != "":
		saved = m.paint(render.Green, "saved locally")
	case w.solution.meta == nil:
		saved = "" // there is nothing to save
	}
	var body string
	width, height := m.width, m.height-4
	labels := workTabLabels[:tabAuthor]
	if w.author != nil {
		labels = workTabLabels
	}
	if m.splitPanes() {
		left := m.tabs([]string{"Problem"}, map[bool]int{false: 0, true: -1}[w.rightFocus])
		leftBox := m.box(left+"\n"+w.left.View(), width/2, height, !w.rightFocus)
		rightBox := m.box(m.tabs(labels, int(w.tab))+"\n"+w.right.View(), width-width/2, height, w.rightFocus)
		body = lipgloss.JoinHorizontal(lipgloss.Top, leftBox, rightBox)
	} else {
		pane, active := &w.left, 0
		if w.rightFocus {
			pane, active = &w.right, int(w.tab)+1
		}
		tabs := m.tabs(append([]string{"Problem"}, labels...), active)
		body = m.box(tabs+"\n"+pane.View(), width, height, true)
	}

	position := ""
	if w.isFunction() && len(w.question.Tests) > 0 {
		position = fmt.Sprintf("Test %d/%d", w.test+1, len(w.question.Tests))
	}
	keys := []string{"e", "edit", "r", "run", "s", "submit", "a", "dry check", "h", "hint", "Tab", "pane", "?", "help", "q", "back"}
	if w.solution.meta == nil {
		keys = []string{"v", "author's answer", "Tab", "pane", "?", "help", "q", "back"}
	}
	if w.picker != nil {
		keys = []string{"←→", "choose", "↵", "switch", "esc", "cancel"}
	}
	return m.line(m.paint(render.Bold, render.OneLine(w.question.DisplayTitle())), m.activity()) + "\n" +
		m.line(p.Facts(w.question, w.variant), saved) + "\n" +
		body + "\n" + m.footer(position, keys)
}
