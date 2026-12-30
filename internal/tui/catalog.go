package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/Andrew-Girgis/stratachisel/internal/workspace"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const (
	// pageSize is the most that the server allows. The search is instant because
	// it only looks at the current page, so a large one makes it more useful.
	pageSize      = 100
	catalogChrome = 7 // lines around the questions
)

// questionTypes are the tabs, in the order of their number keys.
var questionTypes = []string{
	strata.QuestionTypeEducational,
	strata.QuestionTypeAlgorithm,
	strata.QuestionTypeMLCoding,
	strata.QuestionTypeStatsCoding,
	strata.QuestionTypeVisual,
	strata.QuestionTypeTechnical,
}

// Access filters questions by whether they are free.
type Access int

const (
	AccessAll Access = iota
	AccessFree
	AccessPremium
)

func (a Access) String() string { return [...]string{"All", "Free", "Premium"}[a] }

// FilterState selects the questions in the catalog. Zero values do not filter.
type FilterState struct {
	QuestionType string // default analytical
	Difficulty   strata.Difficulty
	Access       Access
	Company      string
	Mode         string // ML and Stats Coding only
}

func (f FilterState) hasModes() bool {
	return f.QuestionType == strata.QuestionTypeMLCoding || f.QuestionType == strata.QuestionTypeStatsCoding
}

func (f FilterState) params(offset int) strata.ListQuestionsParams {
	params := strata.ListQuestionsParams{
		QuestionType: f.QuestionType,
		Difficulty:   f.Difficulty,
		CompanyName:  f.Company,
		Mode:         f.Mode,
		Limit:        pageSize,
		Offset:       offset,
	}
	if f.Access != AccessAll {
		free := f.Access == AccessFree
		params.IsFreemium = &free
	}
	return params
}

type catalog struct {
	filter  FilterState
	search  string
	offset  int
	loading int // the operation that loads the page, or 0

	questions []strata.QuestionSummary
	total     int
	err       error
	local     map[int]string // folders by question ID

	cursor int // in visible()
	top    int // the first question on the screen
}

// visible returns the loaded questions that match the search: every word of it
// must be in the title, slug or ID.
func (c *catalog) visible() []strata.QuestionSummary {
	words := strings.Fields(strings.ToLower(c.search))
	if len(words) == 0 {
		return c.questions
	}
	var found []strata.QuestionSummary
	for _, q := range c.questions {
		text := strings.ToLower(q.DisplayTitle() + " " + q.Slug + " " + strconv.Itoa(q.ID))
		if !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) }) {
			found = append(found, q)
		}
	}
	return found
}

func (c *catalog) move(lines int) {
	c.cursor = max(min(c.cursor+lines, len(c.visible())-1), 0)
}

// follow scrolls so that the cursor is one of the rows on the screen.
func (c *catalog) follow(rows int) {
	c.move(0)
	c.top = min(c.top, c.cursor, max(len(c.visible())-rows, 0))
	c.top = max(c.top, c.cursor-rows+1, 0)
}

func (m *Model) catalogRows() int { return max(m.height-catalogChrome, 1) }

// loadCatalog loads the current page. A page that is still loading is ignored
// when it arrives.
func (m *Model) loadCatalog() tea.Cmd {
	client, root, params := m.deps.Client, m.deps.WorkspaceRoot, m.catalog.filter.params(m.catalog.offset)
	id, cmd := m.start("Loading questions", func(ctx context.Context) tea.Msg {
		local, localErr := workspace.ListLocal(root)
		list, err := client.ListQuestions(ctx, params)
		if err == nil {
			err = localErr
		}
		return catalogLoaded{list, local, err}
	})
	m.catalog.loading = id
	return cmd
}

func (m *Model) catalogLoaded(msg catalogLoaded) {
	c := &m.catalog
	c.loading, c.err = 0, msg.err
	c.questions, c.total = nil, 0
	if msg.list != nil {
		c.questions, c.total = msg.list.Questions, msg.list.Count
	}
	c.local = msg.local
	c.follow(m.catalogRows())
}

func (m *Model) loadLocal() tea.Cmd {
	root := m.deps.WorkspaceRoot
	return func() tea.Msg {
		local, err := workspace.ListLocal(root)
		return localLoaded{local, err}
	}
}

func (m *Model) setLocal(local map[int]string, err error) {
	if err != nil {
		m.fail("Workspace", err)
		return
	}
	m.catalog.local = local
}

// refilter loads the first page after a change to the filter.
func (m *Model) refilter() tea.Cmd {
	m.catalog.offset, m.catalog.cursor, m.catalog.top = 0, 0, 0
	return m.loadCatalog()
}

func (m *Model) setType(index int) tea.Cmd {
	c := &m.catalog
	qtype := questionTypes[(index+len(questionTypes))%len(questionTypes)]
	if qtype == c.filter.QuestionType {
		return nil
	}
	c.filter.QuestionType = qtype
	if !c.filter.hasModes() {
		c.filter.Mode = ""
	}
	// Opening one of the old questions as if it were of the new type would fail.
	c.questions, c.total, c.err = nil, 0, nil
	return m.refilter()
}

func (m *Model) catalogKey(key string) tea.Cmd {
	c := &m.catalog
	rows := m.catalogRows()
	switch key {
	case "q":
		return tea.Quit
	case "esc":
		m.opening = 0
		c.search = ""
	case "j", "down":
		c.move(1)
	case "k", "up":
		c.move(-1)
	case "g", "home":
		c.cursor = 0
	case "G", "end":
		c.move(len(c.questions))
	case "pgdown", "ctrl+f":
		c.move(rows)
	case "pgup", "ctrl+b":
		c.move(-rows)
	case "ctrl+d":
		c.move(rows / 2)
	case "ctrl+u":
		c.move(-rows / 2)
	case "enter":
		return m.open()
	case "1", "2", "3", "4", "5", "6":
		return m.setType(int(key[0] - '1'))
	case "tab":
		return m.setType(slices.Index(questionTypes, c.filter.QuestionType) + 1)
	case "shift+tab":
		return m.setType(slices.Index(questionTypes, c.filter.QuestionType) - 1)
	case "/":
		m.input = newTextInput("Search: ", c.search, false)
	case "c":
		m.input = newTextInput("Company: ", c.filter.Company, true)
	case "d":
		c.filter.Difficulty = (c.filter.Difficulty + 1) % (strata.DifficultyHard + 1)
		return m.refilter()
	case "f":
		c.filter.Access = (c.filter.Access + 1) % (AccessPremium + 1)
		return m.refilter()
	case "m":
		if !c.filter.hasModes() {
			m.say("Only ML Coding and Stats Coding questions have modes")
			return nil
		}
		c.filter.Mode = map[string]string{"": strata.ModeSolve, strata.ModeSolve: strata.ModeDebug}[c.filter.Mode]
		return m.refilter()
	case "]", "n":
		if c.offset+pageSize >= c.total {
			m.say("This is the last page")
			return nil
		}
		return m.turnPage(pageSize)
	case "[", "p":
		if c.offset == 0 {
			m.say("This is the first page")
			return nil
		}
		return m.turnPage(-pageSize)
	case "r":
		cmd := m.loadCatalog()
		if m.user == nil {
			cmd = tea.Batch(m.loadUser(), cmd)
		}
		return cmd
	}
	c.follow(rows)
	return nil
}

func (m *Model) turnPage(by int) tea.Cmd {
	if m.catalog.loading != 0 {
		return nil // the total may be about to change
	}
	m.catalog.offset = max(m.catalog.offset+by, 0)
	m.catalog.cursor, m.catalog.top = 0, 0
	return m.loadCatalog()
}

func (m *Model) inputKey(msg tea.KeyMsg) tea.Cmd {
	in, c := m.input, &m.catalog
	switch msg.String() {
	case "esc":
		m.input = nil
		if !in.company {
			c.search = ""
			c.follow(m.catalogRows())
		}
		return nil
	case "enter":
		m.input = nil
		if company := strings.TrimSpace(in.Value()); in.company && company != c.filter.Company {
			c.filter.Company = company
			return m.refilter()
		}
		return nil
	case "up", "down", "pgup", "pgdown":
		if !in.company {
			return m.catalogKey(msg.String())
		}
	}
	var cmd tea.Cmd
	in.Model, cmd = in.Update(msg)
	if !in.company && in.Value() != c.search {
		c.search, c.cursor, c.top = in.Value(), 0, 0
	}
	return cmd
}

func (m *Model) open() tea.Cmd {
	c := &m.catalog
	visible := c.visible()
	if len(visible) == 0 {
		return nil
	}
	q := visible[c.cursor]
	client, cfg, root, qtype, mode := m.deps.Client, m.deps.Config, m.deps.WorkspaceRoot, c.filter.QuestionType, c.filter.Mode
	id, cmd := m.start(fmt.Sprintf("Opening #%d", q.ID), func(ctx context.Context) tea.Msg {
		// Locked questions are requested too, for the server's message about how to
		// unlock them.
		return openQuestion(ctx, client, cfg, root, q.ID, qtype, mode)
	})
	m.opening = id
	return cmd
}

func (m *Model) catalogView() string {
	c := &m.catalog
	account := "not connected"
	if m.user != nil {
		account = render.OneLine(m.user.Username + " · " + m.user.Plan.Name)
	} else if len(m.operations) > 0 {
		account = "connecting"
	}
	var labels []string
	for i, qtype := range questionTypes {
		labels = append(labels, fmt.Sprintf("%d:%s", i+1, render.TypeLabels[qtype]))
	}
	columns := m.row("  ", "ID", "DIFF", "ACCESS", "TITLE", func(_ int, s string) string { return m.paint(render.HeaderStyle, s) })

	lines := []string{
		m.line(m.paint(activeStyle, "stratachisel")+"  "+account, m.activity()),
		m.line(m.tabs(labels, slices.Index(questionTypes, c.filter.QuestionType)), ""),
		m.line(m.filterLine(), ""),
		"",
		columns,
	}
	lines = append(lines, m.catalogBody()...)

	keys := []string{"↵", "open", "/", "search", "d", "difficulty", "f", "access", "c", "company", "[ ]", "page", "P", "progress", "?", "help", "q", "quit"}
	if c.filter.hasModes() {
		keys = slices.Insert(keys, 10, "m", "mode")
	}
	if m.input != nil {
		keys = []string{"↵", "apply", "esc", "cancel"}
		if !m.input.company {
			keys = []string{"↵", "keep", "esc", "clear", "↑↓", "move"}
		}
	}
	return strings.Join(lines, "\n") + "\n" + m.footer(m.pageInfo(), keys)
}

// filterLine shows the input while the user is typing, and else the filters.
func (m *Model) filterLine() string {
	if m.input != nil {
		m.input.Width = max(m.width-ansi.StringWidth(m.input.Prompt)-4, 1)
		return m.input.View()
	}
	f := m.catalog.filter
	difficulty := "All"
	if f.Difficulty != 0 {
		difficulty = f.Difficulty.String()
	}
	filters := []struct {
		name, value string
	}{{"Difficulty", difficulty}, {"Access", f.Access.String()}, {"Company", firstNonEmpty(f.Company, "All")}}
	if f.hasModes() {
		filters = append(filters, struct{ name, value string }{"Mode", firstNonEmpty(f.Mode, "All")})
	}
	if m.catalog.search != "" {
		filters = append(filters, struct{ name, value string }{"Search", m.catalog.search})
	}
	var chips []string
	for _, filter := range filters {
		style := activeStyle
		if filter.value == "All" {
			style = render.Dim
		}
		chips = append(chips, m.paint(render.Dim, filter.name+":")+" "+m.paint(style, render.OneLine(filter.value)))
	}
	return " " + strings.Join(chips, "  ")
}

// row lays out the columns of the table; style is given each with its index.
func (m *Model) row(marker, id, difficulty, access, title string, style func(int, string) string) string {
	titleWidth := m.width - 2 - 27
	return " " + marker + "  " + style(0, fmt.Sprintf("%5s", id)) + "  " + style(1, fmt.Sprintf("%-6s", difficulty)) +
		"  " + style(2, fmt.Sprintf("%-7s", access)) + "  " + style(3, truncate(render.OneLine(title), titleWidth))
}

// catalogBody returns exactly as many lines as there is room for.
func (m *Model) catalogBody() []string {
	c := &m.catalog
	rows := m.catalogRows()
	visible := c.visible()
	lines := make([]string, 0, rows)
	message := func(text string, style render.Style) {
		for line := range strings.SplitSeq(fitLines(m.paint(style, text), m.width-4), "\n") {
			lines = append(lines, "  "+line)
		}
	}
	switch {
	case c.err != nil:
		message(errorText(c.err), errorStyle)
		message("Press r to try again.", render.Dim)
	case len(visible) > 0:
		for i := c.top; i < min(c.top+rows, len(visible)); i++ {
			lines = append(lines, m.questionRow(visible[i], i == c.cursor))
		}
	case c.loading != 0:
	case len(c.questions) > 0:
		text := "Nothing on this page matches the search."
		if c.total > pageSize {
			text += " Try another page with ] or [."
		}
		message(text, render.Dim)
	default:
		message("No questions match these filters.", render.Dim)
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}
	return lines[:rows]
}

func (m *Model) questionRow(q strata.QuestionSummary, selected bool) string {
	difficulty, access := render.Difficulty(q.Difficulty), render.Access(q)
	marker := " "
	if selected {
		marker = m.paint(activeStyle, "›")
	}
	if _, ok := m.catalog.local[q.ID]; ok {
		marker += m.paint(render.Cyan, "●")
	} else {
		marker += " "
	}
	return m.row(marker, strconv.Itoa(q.ID), difficulty.Text, access.Text, q.DisplayTitle(), func(column int, s string) string {
		style := render.Plain
		switch {
		case column == 1:
			style = difficulty.Style
		case column == 2:
			style = access.Style
		case selected:
			style = activeStyle
		case q.Locked:
			style = render.Dim
		}
		return m.paint(style, s)
	})
}

func (m *Model) pageInfo() string {
	c := &m.catalog
	if len(c.questions) == 0 {
		return ""
	}
	info := fmt.Sprintf("%d–%d of %d", c.offset+1, c.offset+len(c.questions), c.total)
	if c.search != "" {
		info = fmt.Sprintf("%d found in %s", len(c.visible()), info)
	}
	return info
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
