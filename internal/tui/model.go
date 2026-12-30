// Package tui is the interactive interface: a catalog of questions, and a
// workspace in which to solve one of them beside the user's own editor.
package tui

import (
	"context"
	"os/exec"
	"slices"

	"github.com/Andrew-Girgis/stratachisel/internal/config"
	"github.com/Andrew-Girgis/stratachisel/internal/editor"
	_ "github.com/Andrew-Girgis/stratachisel/internal/noquery" // before Bubble Tea
	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const (
	minWidth, minHeight = 40, 12
	splitWidth          = 100 // from here on, the workspace shows both panes
	wheelLines          = 3
)

// Dependencies is what the interface needs from the outside world.
type Dependencies struct {
	Client        *strata.Client
	Config        config.Config
	WorkspaceRoot string
	InitialFilter FilterState
	// BuildEditorCmd returns the command that opens a problem in the user's
	// editor. It defaults to resolving the editor like the open command does.
	BuildEditorCmd func(cfg config.Config, target editor.OpenTarget) (*exec.Cmd, error)
}

// Model is the Bubble Tea model of the whole interface.
type Model struct {
	deps          Dependencies
	color         bool
	width, height int

	user          *strata.User
	spinner       spinner.Model
	operations    []operation // in progress, oldest first
	lastOperation int

	catalog catalog
	opening int        // the operation that opens a question, or 0
	problem *workView  // nil while in the catalog
	input   *textInput // nil unless the user is typing
	overlay *overlay   // nil unless one is shown
	confirm *confirmation
	status  status
}

// status is a message that is shown until the next key press.
type status struct {
	text  string
	style render.Style
}

// confirmation is a question that is answered with y, or anything else for no.
type confirmation struct {
	question string
	yes      func(*Model) tea.Cmd
}

// textInput is a line of text being typed in the catalog.
type textInput struct {
	textinput.Model
	company bool // or else it is the search
}

func newTextInput(prompt, value string, company bool) *textInput {
	in := textinput.New()
	in.Prompt = prompt
	in.SetValue(value)
	in.Cursor.SetMode(cursor.CursorStatic)
	in.Focus()
	return &textInput{Model: in, company: company}
}

// New returns a model that shows the catalog.
func New(deps Dependencies) Model {
	if deps.BuildEditorCmd == nil {
		deps.BuildEditorCmd = buildEditorCmd
	}
	if deps.InitialFilter.QuestionType == "" {
		deps.InitialFilter.QuestionType = strata.QuestionTypeEducational
	}
	return Model{
		deps:    deps,
		color:   useColor(),
		spinner: spinner.New(spinner.WithSpinner(spinner.MiniDot)),
		catalog: catalog{filter: deps.InitialFilter},
	}
}

// startMsg makes the first Update load everything, because Init cannot change the
// model.
type startMsg struct{}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd { return func() tea.Msg { return startMsg{} } }

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	return m, cmd
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case startMsg:
		return tea.Batch(m.loadUser(), m.loadCatalog())
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
	case spinner.TickMsg:
		if len(m.operations) == 0 {
			return nil // which stops the spinner until the next operation
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return cmd
	case operationDone:
		m.operations = slices.DeleteFunc(slices.Clone(m.operations), func(op operation) bool { return op.id == msg.id })
		return m.finish(msg.id, msg.msg)
	case localLoaded:
		m.setLocal(msg.local, msg.err)
	case editorClosed:
		m.editorClosed(msg.err)
	case tea.KeyMsg:
		return m.keys(msg)
	case tea.MouseMsg:
		m.mouse(msg)
	}
	return nil
}

func (m *Model) loadUser() tea.Cmd {
	client := m.deps.Client
	_, cmd := m.start("Connecting", func(ctx context.Context) tea.Msg {
		user, err := client.WhoAmI(ctx)
		return userLoaded{user, err}
	})
	return cmd
}

// finish handles the result of an operation.
func (m *Model) finish(id int, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case userLoaded:
		if msg.err == nil {
			m.user = msg.user
		} // else the catalog fails to load too, and says why
	case catalogLoaded:
		if id == m.catalog.loading {
			m.catalogLoaded(msg)
		}
	case questionOpened:
		if id == m.opening {
			m.opening = 0
			m.questionOpened(msg)
		}
	case progressLoaded:
		if m.overlay != nil && id == m.overlay.loading {
			m.progressLoaded(msg)
		}
	default:
		if m.problem != nil && id == m.problem.busy {
			m.problem.busy = 0
			return m.workFinished(msg)
		}
	}
	return nil
}

func (m *Model) keys(msg tea.KeyMsg) tea.Cmd {
	if msg.String() == "ctrl+c" {
		return tea.Quit
	}
	if m.input == nil && msg.Type == tea.KeyRunes {
		if msg.Paste {
			return nil // text pasted by accident must not trigger actions
		}
		if len(msg.Runes) > 1 && !msg.Alt {
			// Keys that are pressed quickly can arrive together.
			var cmds []tea.Cmd
			for i, r := range msg.Runes {
				cmds = append(cmds, m.keys(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}))
				if m.input != nil {
					rest := tea.KeyMsg{Type: tea.KeyRunes, Runes: msg.Runes[i+1:]}
					if len(rest.Runes) > 0 {
						cmds = append(cmds, m.keys(rest))
					}
					break
				}
			}
			return tea.Batch(cmds...)
		}
	}

	m.status = status{}
	key := msg.String()
	switch {
	case m.confirm != nil:
		confirm := m.confirm
		m.confirm = nil
		if key == "y" || key == "Y" {
			return confirm.yes(m)
		}
		m.say("Cancelled")
		return nil
	case m.overlay != nil:
		m.overlayKey(key)
		return nil
	case m.input != nil:
		return m.inputKey(msg)
	case m.problem != nil && m.problem.picker != nil:
		return m.pickerKey(key)
	}

	switch key {
	case "?":
		m.showHelp()
		return nil
	case "P":
		return m.showProgress()
	}
	if m.problem != nil {
		return m.problemKey(key)
	}
	return m.catalogKey(key)
}

func (m *Model) mouse(msg tea.MouseMsg) {
	lines := 0
	switch {
	case msg.Action != tea.MouseActionPress:
	case msg.Button == tea.MouseButtonWheelUp:
		lines = -wheelLines
	case msg.Button == tea.MouseButtonWheelDown:
		lines = wheelLines
	}
	if lines == 0 {
		return
	}
	switch {
	case m.overlay != nil:
		scroll(&m.overlay.viewport, lines)
	case m.problem != nil:
		scroll(m.paneAt(msg.X), lines)
	default:
		m.catalog.move(lines)
		m.catalog.follow(m.catalogRows())
	}
}

// layout adapts everything to the size of the terminal.
func (m *Model) layout() {
	m.catalog.follow(m.catalogRows())
	m.layoutProblem()
	m.layoutOverlay()
}

func (m *Model) say(text string)  { m.status = status{text: text} }
func (m *Model) warn(text string) { m.status = status{text, warningStyle} }

// fail reports an error in the status line, or in an overlay if it is too long.
func (m *Model) fail(title string, err error) {
	text := errorText(err)
	if one := render.OneLine(text); one == text && render.DisplayWidth(text)+2 <= m.width {
		m.status = status{text, errorStyle}
		return
	}
	m.showNotice(title, text)
}

// View implements tea.Model.
func (m Model) View() string {
	switch {
	case m.width == 0:
		return ""
	case m.width < minWidth || m.height < minHeight:
		return truncate("The terminal is too small", m.width)
	case m.overlay != nil:
		return m.overlayView()
	case m.problem != nil:
		return m.problemView()
	}
	return m.catalogView()
}

// line returns a full line of the screen, with a margin on both sides.
func (m *Model) line(left, right string) string {
	return " " + spread(left, right, m.width-2)
}

// activity says what is going on in the background.
func (m *Model) activity() string {
	if len(m.operations) == 0 {
		return ""
	}
	return m.paint(activeStyle, m.spinner.View()) + " " + m.operations[len(m.operations)-1].label + "…"
}

// footer returns the last two lines of the screen: a message, with right at its
// end, and the most important keys.
func (m *Model) footer(right string, keys []string) string {
	message := m.paint(m.status.style, m.status.text)
	switch {
	case m.confirm != nil:
		message, right = m.paint("1;33", m.confirm.question+" [y/N]"), ""
	case m.problem != nil && m.problem.picker != nil:
		message, right = m.pickerView(), ""
	case m.status.text != "" && ansi.StringWidth(message)+ansi.StringWidth(right)+3 > m.width:
		right = "" // the message matters more
	}
	help := ""
	for i := 0; i+1 < len(keys); i += 2 {
		item := m.paint(render.Bold, keys[i]) + " " + m.paint(render.Dim, keys[i+1])
		if help != "" {
			item = help + "  " + item
		}
		if ansi.StringWidth(item) > m.width-2 {
			break
		}
		help = item
	}
	return m.line(message, m.paint(render.Dim, right)) + "\n" + m.line(help, "")
}
