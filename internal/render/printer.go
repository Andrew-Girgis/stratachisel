// Package render formats questions, results and account data for a terminal. The
// commands and the TUI share it.
package render

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Andrew-Girgis/stratachisel/internal/strata"
)

const (
	maxProseWidth = 100 // longer lines are tiring to read
	MinProseWidth = 20
	minCellWidth  = 6 // how far a flexible column can shrink
	ColumnGap     = "  "
	MissingValue  = "—"
)

// Style is a set of ANSI SGR codes. The colors are the terminal's own.
type Style string

const (
	Plain       Style = ""
	Bold        Style = "1"
	Dim         Style = "2"
	Red         Style = "31"
	Green       Style = "32"
	Yellow      Style = "33"
	Cyan        Style = "36"
	PassStyle   Style = "1;32"
	FailStyle   Style = "1;31"
	HeaderStyle Style = "1;2"
)

// Printer writes human-readable output to W. Width is 0 if output is not going to
// a terminal, in which case nothing is wrapped or truncated.
type Printer struct {
	W     io.Writer
	Width int
	Color bool
}

// Paint styles text, if the printer uses color.
func (p *Printer) Paint(s Style, text string) string {
	if !p.Color || s == Plain || text == "" {
		return text
	}
	return "\x1b[" + string(s) + "m" + text + "\x1b[0m"
}

// Printf prints formatted text.
func (p *Printer) Printf(format string, args ...any) {
	fmt.Fprintf(p.W, format, args...)
}

// Line prints text on a line of its own.
func (p *Printer) Line(s Style, text string) {
	fmt.Fprintln(p.W, p.Paint(s, text))
}

// Blank prints an empty line.
func (p *Printer) Blank() { fmt.Fprintln(p.W) }

// Heading starts a section.
func (p *Printer) Heading(text string) {
	p.Blank()
	p.Line(Bold, text)
}

// Field prints a labelled value, putting one with several lines in a block.
func (p *Printer) Field(label, value string) {
	value = strings.Trim(Printable(value), "\n")
	if value == "" {
		value = p.Paint(Dim, "(empty)")
	}
	if strings.Contains(value, "\n") {
		p.Printf("%s\n%s\n", p.Paint(Dim, label+":"), indent(value, "  "))
		return
	}
	p.Printf("%s %s\n", p.Paint(Dim, label+":"), value)
}

func (p *Printer) proseWidth() int {
	if p.Width == 0 {
		return 0
	}
	return max(min(p.Width, maxProseWidth), MinProseWidth)
}

// Difficulty returns a cell with a difficulty in its color.
func Difficulty(d strata.Difficulty) Cell {
	switch d {
	case strata.DifficultyEasy:
		return Cell{d.String(), Green}
	case strata.DifficultyMedium:
		return Cell{d.String(), Yellow}
	case strata.DifficultyHard:
		return Cell{d.String(), Red}
	}
	return Cell{MissingValue, Dim}
}

// Access returns a cell saying whether the user can open a question.
func Access(q strata.QuestionSummary) Cell {
	switch {
	case q.Locked:
		return Cell{"Locked", Dim}
	case q.IsFreemium:
		return Cell{"Free", Green}
	}
	return Cell{"Premium", Cyan}
}

// Column describes a column of a table.
type Column struct {
	Title string
	Right bool
	Flex  bool // may be truncated to fit the terminal
	Extra bool // may be left out to fit the terminal
}

// Cell is one value in a table.
type Cell struct {
	Text  string
	Style Style
}

// Text returns a cell without a style.
func Text(s string) Cell { return Cell{Text: s} }

// Table prints aligned columns that fit the terminal. It returns the titles of
// the columns that did not fit, other than those marked extra.
func (p *Printer) Table(cols []Column, rows [][]Cell) (omitted []string) {
	shown := make([]int, len(cols))
	natural := make([]int, len(cols))
	for i, c := range cols {
		shown[i] = i
		natural[i] = DisplayWidth(c.Title)
		for _, row := range rows {
			natural[i] = max(natural[i], DisplayWidth(OneLine(row[i].Text)))
		}
	}

	var widths []int
	for {
		var ok bool
		if widths, ok = fitColumns(cols, natural, shown, p.Width); ok || len(shown) == 1 {
			break
		}
		drop := len(shown) - 1
		for i := drop; i >= 0; i-- {
			if cols[shown[i]].Extra {
				drop = i
				break
			}
		}
		if col := cols[shown[drop]]; !col.Extra {
			omitted = append([]string{col.Title}, omitted...)
		}
		shown = append(shown[:drop:drop], shown[drop+1:]...)
	}

	printRow := func(get func(col int) Cell) {
		var b strings.Builder
		for i, col := range shown {
			c := get(col)
			text := TruncateWidth(OneLine(c.Text), widths[i])
			pad := strings.Repeat(" ", widths[i]-DisplayWidth(text))
			last := i == len(shown)-1
			switch {
			case cols[col].Right:
				b.WriteString(pad + p.Paint(c.Style, text))
			case last:
				b.WriteString(p.Paint(c.Style, text))
			default:
				b.WriteString(p.Paint(c.Style, text) + pad)
			}
			if !last {
				b.WriteString(ColumnGap)
			}
		}
		fmt.Fprintln(p.W, strings.TrimRight(b.String(), " "))
	}
	printRow(func(col int) Cell { return Cell{cols[col].Title, HeaderStyle} })
	for _, row := range rows {
		printRow(func(col int) Cell { return row[col] })
	}
	return omitted
}

// fitColumns shrinks the widest flexible columns until the shown ones fit in
// limit, and reports whether they do. A limit of 0 fits everything.
func fitColumns(cols []Column, natural, shown []int, limit int) (widths []int, ok bool) {
	total := len(ColumnGap) * (len(shown) - 1)
	for _, col := range shown {
		widths = append(widths, natural[col])
		total += natural[col]
	}
	for limit > 0 && total > limit {
		widest := -1
		for i, col := range shown {
			if cols[col].Flex && widths[i] > minCellWidth && (widest < 0 || widths[i] > widths[widest]) {
				widest = i
			}
		}
		if widest < 0 {
			return widths, false
		}
		widths[widest]--
		total--
	}
	return widths, true
}

var listMarker = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+`)

// Markdown prints StrataScratch's Markdown for reading in a terminal: wrapped,
// with headings and code set apart.
func (p *Printer) Markdown(text string) {
	width := p.proseWidth()
	inCode := false
	for line := range strings.SplitSeq(strings.Trim(Printable(text), "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "```"):
			inCode = !inCode
		case inCode:
			p.Printf("%s\n", strings.TrimRight("    "+p.Paint(Cyan, line), " "))
		case strings.HasPrefix(trimmed, "#") && strings.HasPrefix(strings.TrimLeft(trimmed, "#"), " "):
			p.Line(Bold, strings.TrimSpace(strings.TrimLeft(trimmed, "#")))
		default:
			// Many questions are written as SQL comments, and a trailing backslash
			// is a hard line break.
			line = strings.TrimSuffix(strings.TrimPrefix(line, "-- "), `\`)
			for _, wrapped := range Wrap(line, width) {
				p.Printf("%s\n", wrapped)
			}
		}
	}
}

// Wrap breaks a line between words so that it fits in width, if width is not 0.
// Continuation lines keep the indentation of the line or its list marker.
func Wrap(line string, width int) []string {
	line = strings.TrimRight(line, " \t")
	if width == 0 || DisplayWidth(line) <= width {
		return []string{line}
	}
	lead := listMarker.FindString(line)
	if lead == "" {
		lead = line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	}
	hang := strings.Repeat(" ", min(DisplayWidth(lead), width/2))

	var lines []string
	current, empty := lead, true
	for word := range strings.FieldsSeq(line[len(lead):]) {
		if !empty && DisplayWidth(current)+1+DisplayWidth(word) > width {
			lines = append(lines, current)
			current, empty = hang, true
		}
		if !empty {
			current += " "
		}
		current += word
		empty = false
	}
	return append(lines, current)
}

// Printable normalizes line endings and tabs, and drops the other control
// characters, so that text from a server or a program cannot drive the terminal.
func Printable(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "    ").Replace(s)
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// OneLine shows s on a single line.
func OneLine(s string) string {
	return strings.ReplaceAll(strings.Trim(Printable(s), "\n"), "\n", "⏎")
}

func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(prefix+line, " ")
	}
	return strings.Join(lines, "\n")
}

// DisplayWidth returns the number of terminal cells s takes up.
func DisplayWidth(s string) int {
	width := 0
	for _, r := range s {
		width += runeWidth(r)
	}
	return width
}

func runeWidth(r rune) int {
	switch {
	case r < utf8.RuneSelf:
		return 1
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	case r >= 0x1100 && r <= 0x115f, // Hangul Jamo
		r >= 0x2e80 && r <= 0xa4cf && r != 0x303f, // CJK, kana
		r >= 0xac00 && r <= 0xd7a3,                // Hangul syllables
		r >= 0xf900 && r <= 0xfaff,                // CJK compatibility
		r >= 0xfe30 && r <= 0xfe6f,
		r >= 0xff00 && r <= 0xff60, r >= 0xffe0 && r <= 0xffe6, // fullwidth forms
		r >= 0x1f300 && r <= 0x1f64f, r >= 0x1f680 && r <= 0x1f6ff, r >= 0x1f900 && r <= 0x1faff, // emoji
		r >= 0x20000 && r <= 0x3fffd:
		return 2
	}
	return 1
}

// TruncateWidth shortens s to at most width cells, marking the cut with an ellipsis.
func TruncateWidth(s string, width int) string {
	if DisplayWidth(s) <= width {
		return s
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		if used+runeWidth(r) > width-1 {
			break
		}
		b.WriteRune(r)
		used += runeWidth(r)
	}
	return b.String() + "…"
}

// Plural returns n followed by noun in the right number.
func Plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
