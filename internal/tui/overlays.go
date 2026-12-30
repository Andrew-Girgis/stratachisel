package tui

import (
	"context"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	maxOverlayWidth = 90
	recentAttempts  = 8
)

// overlay is a box in the middle of the screen that takes all keys until it is
// closed.
type overlay struct {
	title    string
	key      string // closes it too, besides the usual keys
	print    func(*render.Printer)
	loading  int // the operation that loads its content, or 0
	viewport viewport.Model
}

func (m *Model) showOverlay(o *overlay) {
	m.overlay = o
	m.layoutOverlay()
}

func (m *Model) showNotice(title, text string) {
	m.showOverlay(&overlay{title: title, print: func(p *render.Printer) { p.Markdown(text) }})
}

func (m *Model) layoutOverlay() {
	o := m.overlay
	if o == nil || m.width < minWidth || m.height < minHeight {
		return
	}
	width := min(m.width-2, maxOverlayWidth) - boxFrame
	text := m.content(width, o.print)
	const chrome = 2 + 4 // border, and the title and keys with a blank line each
	setContent(&o.viewport, text, width, min(strings.Count(text, "\n")+1, m.height-chrome))
}

func (m *Model) overlayKey(key string) {
	o := m.overlay
	switch key {
	case "esc", "q", "enter", o.key:
		m.overlay = nil
	case "j", "down":
		scroll(&o.viewport, 1)
	case "k", "up":
		scroll(&o.viewport, -1)
	case "pgdown", "ctrl+d", " ":
		scroll(&o.viewport, o.viewport.Height)
	case "pgup", "ctrl+u":
		scroll(&o.viewport, -o.viewport.Height)
	case "g", "home":
		o.viewport.GotoTop()
	case "G", "end":
		o.viewport.GotoBottom()
	}
}

func (m *Model) overlayView() string {
	o := m.overlay
	width := o.viewport.Width
	keys := "esc close"
	if o.viewport.TotalLineCount() > o.viewport.Height {
		keys += "  ↑↓ scroll"
	}
	text := spread(m.paint(activeStyle, o.title), m.activity(), width) + "\n\n" + o.viewport.View() + "\n\n" + m.paint(render.Dim, keys)
	box := m.box(text, width+boxFrame, strings.Count(text, "\n")+1+2, true)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

// showProgress loads what the user has solved, and their latest attempts at the
// type of question they are looking at.
func (m *Model) showProgress() tea.Cmd {
	client := m.deps.Client
	params := strata.GetMyAttemptsParams{QuestionType: m.catalog.filter.QuestionType, Limit: recentAttempts}
	id, cmd := m.start("Loading", func(ctx context.Context) tea.Msg {
		msg := progressLoaded{params: params}
		if msg.progress, msg.err = client.GetMyProgress(ctx, ""); msg.err == nil {
			msg.attempts, msg.attemptsErr = client.GetMyAttempts(ctx, params)
		}
		return msg
	})
	m.showOverlay(&overlay{title: "Progress", key: "P", loading: id, print: func(p *render.Printer) {
		p.Line(render.Dim, "Loading your progress…")
	}})
	return cmd
}

func (m *Model) progressLoaded(msg progressLoaded) {
	m.overlay.loading = 0
	m.overlay.print = func(p *render.Printer) {
		if msg.err != nil {
			p.Line(errorStyle, errorText(msg.err))
			return
		}
		p.Progress(msg.progress, "")
		p.Blank()
		if msg.attemptsErr != nil {
			p.Line(errorStyle, "Recent attempts: "+errorText(msg.attemptsErr))
			return
		}
		p.Attempts(msg.attempts, msg.params)
	}
	m.layoutOverlay()
}

type keyHelp struct{ keys, action string }

var catalogHelp = []keyHelp{
	{"↵", "Open the question"},
	{"j k ↑ ↓", "Move"},
	{"g G PgUp PgDn", "Go to the top, the bottom, or by page"},
	{"1–6 Tab Shift+Tab", "Switch the question type"},
	{"/", "Search the questions on this page by title or ID"},
	{"d", "Filter by difficulty"},
	{"f", "Filter by access: free or premium"},
	{"c", "Filter by company"},
	{"m", "ML and Stats Coding: filter by solve or debug mode"},
	{"] [ or n p", "Next or previous page"},
	{"r", "Reload"},
	{"P", "Your progress and recent attempts"},
	{"q Ctrl+C", "Quit"},
}

var problemHelp = []keyHelp{
	{"e", "Open your solution and the problem in your editor"},
	{"r", "Run your solution without grading it"},
	{"s", "Submit it, which records it in your solve history"},
	{"a", "Dry check: grade it without recording it"},
	{"[ ]", "Function questions: choose the sample test to run"},
	{"l", "Analytical questions: switch the language"},
	{"h", "Reveal the next hint"},
	{"v", "Show the author's solution"},
	{"R", "Reset your solution to the starter code"},
	{"Tab", "Switch between the problem and your solution"},
	{"1 2 3 4", "Show your solution, output, hints, or the author's solution"},
	{"j k g G PgUp PgDn", "Scroll the active pane"},
	{"P", "Your progress and recent attempts"},
	{"q Esc", "Back to the catalog"},
	{"Ctrl+C", "Quit"},
}

func (m *Model) showHelp() {
	title, help := "Keys in the catalog", catalogHelp
	if m.problem != nil {
		title, help = "Keys in the workspace", problemHelp
	}
	m.showOverlay(&overlay{title: title, key: "?", print: func(p *render.Printer) {
		const keyWidth = 19
		for _, k := range help {
			pad := strings.Repeat(" ", keyWidth-render.DisplayWidth(k.keys))
			for i, line := range render.Wrap(k.action, p.Width-keyWidth) {
				if i == 0 {
					p.Printf("%s%s%s\n", p.Paint(render.Bold, k.keys), pad, line)
				} else {
					p.Printf("%s%s\n", strings.Repeat(" ", keyWidth), line)
				}
			}
		}
	}})
}
