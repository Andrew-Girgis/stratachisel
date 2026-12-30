package tui

import (
	"regexp"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

const (
	activeStyle  render.Style = "1;36"
	warningStyle              = render.Yellow
	errorStyle                = render.Red
	reset                     = "\x1b[0m"
)

// useColor reports whether output is styled. Lip Gloss takes NO_COLOR and TERM
// into account.
func useColor() bool { return lipgloss.ColorProfile() != termenv.Ascii }

// content renders text for a pane that is width cells wide. No line of it is
// wider, and each can be shown without the ones around it.
func (m *Model) content(width int, fn func(*render.Printer)) string {
	var b strings.Builder
	fn(&render.Printer{W: &b, Width: width, Color: m.color})
	return fitLines(b.String(), width)
}

func (m *Model) paint(s render.Style, text string) string {
	return (&render.Printer{Color: m.color}).Paint(s, text)
}

var styleSequence = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// fitLines wraps lines that are wider than width. A style that spans several
// lines is ended and started again at each line break, as otherwise it would
// spill into the border and the pane beside it.
func fitLines(s string, width int) string {
	wrapped := ansi.Wrap(strings.Trim(s, "\n"), max(width, 1), "")
	lines := strings.Split(wrapped, "\n")
	active := ""
	for i, line := range lines {
		lines[i] = active + line
		for _, seq := range styleSequence.FindAllString(line, -1) {
			if active = seq; seq == reset {
				active = ""
			}
		}
		if active != "" {
			lines[i] += reset
		}
	}
	return strings.Join(lines, "\n")
}

// truncate cuts a styled line to width cells.
func truncate(s string, width int) string { return ansi.Truncate(s, max(width, 0), "…") }

// spread puts left and right at the ends of a line. If there is not enough room,
// left is cut.
func spread(left, right string, width int) string {
	right = truncate(right, width)
	rightWidth := ansi.StringWidth(right)
	if rightWidth == 0 {
		return truncate(left, width)
	}
	left = truncate(left, width-rightWidth-1)
	return left + strings.Repeat(" ", max(width-ansi.StringWidth(left)-rightWidth, 0)) + right
}

// tabs renders a row of labels, with brackets around the active one so that it
// can be told apart without color.
func (m *Model) tabs(labels []string, active int) string {
	var b strings.Builder
	for i, label := range labels {
		if i == active {
			b.WriteString(m.paint(activeStyle, "["+label+"]"))
		} else {
			b.WriteString(m.paint(render.Dim, " "+label+" "))
		}
	}
	return b.String()
}

// boxFrame is the number of cells that a box adds to the width of its content;
// it adds two to the height.
const boxFrame = 4

// box draws a border around content. width and height include the border.
func (m *Model) box(content string, width, height int, focused bool) string {
	color := lipgloss.Color("8")
	if focused {
		color = lipgloss.Color("6")
	}
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).BorderForeground(color).
		Padding(0, 1).
		Width(width - 2).Height(height - 2).MaxHeight(height).
		Render(content)
}
