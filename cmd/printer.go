package cmd

import (
	"encoding/json"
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
	minProseWidth = 20
	minCellWidth  = 6 // how far a flexible column can shrink
	columnGap     = "  "
	missingValue  = "—"
)

// style is a set of ANSI SGR codes.
type style string

const (
	plain       style = ""
	bold        style = "1"
	dim         style = "2"
	red         style = "31"
	green       style = "32"
	yellow      style = "33"
	cyan        style = "36"
	passStyle   style = "1;32"
	failStyle   style = "1;31"
	headerStyle style = "1;2"
)

// printer writes human-readable output. Its width is 0 if output is not going to
// a terminal, in which case nothing is wrapped or truncated.
type printer struct {
	w     io.Writer
	width int
	color bool
}

func (p *printer) paint(s style, text string) string {
	if !p.color || s == plain || text == "" {
		return text
	}
	return "\x1b[" + string(s) + "m" + text + "\x1b[0m"
}

func (p *printer) printf(format string, args ...any) {
	fmt.Fprintf(p.w, format, args...)
}

func (p *printer) line(s style, text string) {
	fmt.Fprintln(p.w, p.paint(s, text))
}

func (p *printer) blank() { fmt.Fprintln(p.w) }

func (p *printer) heading(text string) {
	p.blank()
	p.line(bold, text)
}

// field prints a labelled value, putting one with several lines in a block.
func (p *printer) field(label, value string) {
	value = strings.Trim(printable(value), "\n")
	if value == "" {
		value = p.paint(dim, "(empty)")
	}
	if strings.Contains(value, "\n") {
		p.printf("%s\n%s\n", p.paint(dim, label+":"), indent(value, "  "))
		return
	}
	p.printf("%s %s\n", p.paint(dim, label+":"), value)
}

func (p *printer) proseWidth() int {
	if p.width == 0 {
		return 0
	}
	return max(min(p.width, maxProseWidth), minProseWidth)
}

func (p *printer) difficulty(d strata.Difficulty) cell {
	switch d {
	case strata.DifficultyEasy:
		return cell{d.String(), green}
	case strata.DifficultyMedium:
		return cell{d.String(), yellow}
	case strata.DifficultyHard:
		return cell{d.String(), red}
	}
	return cell{missingValue, dim}
}

type column struct {
	title string
	right bool
	flex  bool // may be truncated to fit the terminal
	extra bool // may be left out to fit the terminal
}

type cell struct {
	text  string
	style style
}

// table prints aligned columns that fit the terminal. It returns the titles of
// the columns that did not fit, other than those marked extra.
func (p *printer) table(cols []column, rows [][]cell) (omitted []string) {
	shown := make([]int, len(cols))
	natural := make([]int, len(cols))
	for i, c := range cols {
		shown[i] = i
		natural[i] = displayWidth(c.title)
		for _, row := range rows {
			natural[i] = max(natural[i], displayWidth(oneLine(row[i].text)))
		}
	}

	var widths []int
	for {
		var ok bool
		if widths, ok = fitColumns(cols, natural, shown, p.width); ok || len(shown) == 1 {
			break
		}
		drop := len(shown) - 1
		for i := drop; i >= 0; i-- {
			if cols[shown[i]].extra {
				drop = i
				break
			}
		}
		if col := cols[shown[drop]]; !col.extra {
			omitted = append([]string{col.title}, omitted...)
		}
		shown = append(shown[:drop:drop], shown[drop+1:]...)
	}

	printRow := func(get func(col int) cell) {
		var b strings.Builder
		for i, col := range shown {
			c := get(col)
			text := truncateWidth(oneLine(c.text), widths[i])
			pad := strings.Repeat(" ", widths[i]-displayWidth(text))
			last := i == len(shown)-1
			switch {
			case cols[col].right:
				b.WriteString(pad + p.paint(c.style, text))
			case last:
				b.WriteString(p.paint(c.style, text))
			default:
				b.WriteString(p.paint(c.style, text) + pad)
			}
			if !last {
				b.WriteString(columnGap)
			}
		}
		fmt.Fprintln(p.w, strings.TrimRight(b.String(), " "))
	}
	printRow(func(col int) cell { return cell{cols[col].title, headerStyle} })
	for _, row := range rows {
		printRow(func(col int) cell { return row[col] })
	}
	return omitted
}

// fitColumns shrinks the widest flexible columns until the shown ones fit in
// limit, and reports whether they do. A limit of 0 fits everything.
func fitColumns(cols []column, natural, shown []int, limit int) (widths []int, ok bool) {
	total := len(columnGap) * (len(shown) - 1)
	for _, col := range shown {
		widths = append(widths, natural[col])
		total += natural[col]
	}
	for limit > 0 && total > limit {
		widest := -1
		for i, col := range shown {
			if cols[col].flex && widths[i] > minCellWidth && (widest < 0 || widths[i] > widths[widest]) {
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

// markdown prints StrataScratch's Markdown for reading in a terminal: wrapped,
// with headings and code set apart.
func (p *printer) markdown(text string) {
	width := p.proseWidth()
	inCode := false
	for line := range strings.SplitSeq(strings.Trim(printable(text), "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "```"):
			inCode = !inCode
		case inCode:
			p.printf("%s\n", strings.TrimRight("    "+p.paint(cyan, line), " "))
		case strings.HasPrefix(trimmed, "#") && strings.HasPrefix(strings.TrimLeft(trimmed, "#"), " "):
			p.line(bold, strings.TrimSpace(strings.TrimLeft(trimmed, "#")))
		default:
			// Many questions are written as SQL comments, and a trailing backslash
			// is a hard line break.
			line = strings.TrimSuffix(strings.TrimPrefix(line, "-- "), `\`)
			for _, wrapped := range wrap(line, width) {
				p.printf("%s\n", wrapped)
			}
		}
	}
}

// wrap breaks a line between words so that it fits in width, if width is not 0.
// Continuation lines keep the indentation of the line or its list marker.
func wrap(line string, width int) []string {
	line = strings.TrimRight(line, " \t")
	if width == 0 || displayWidth(line) <= width {
		return []string{line}
	}
	lead := listMarker.FindString(line)
	if lead == "" {
		lead = line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	}
	hang := strings.Repeat(" ", min(displayWidth(lead), width/2))

	var lines []string
	current, empty := lead, true
	for word := range strings.FieldsSeq(line[len(lead):]) {
		if !empty && displayWidth(current)+1+displayWidth(word) > width {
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

// printable normalizes line endings and tabs, and drops the other control
// characters, so that text from a server or a program cannot drive the terminal.
func printable(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "    ").Replace(s)
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func oneLine(s string) string {
	return strings.ReplaceAll(strings.Trim(printable(s), "\n"), "\n", "⏎")
}

func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(prefix+line, " ")
	}
	return strings.Join(lines, "\n")
}

// displayWidth returns the number of terminal cells s takes up.
func displayWidth(s string) int {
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

// truncateWidth shortens s to at most width cells, marking the cut with an ellipsis.
func truncateWidth(s string, width int) string {
	if displayWidth(s) <= width {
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

// printJSON writes v, or v as it is if it is already JSON, indented.
func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
