package render

import (
	"slices"
	"strings"
	"testing"
)

func TestEncodedException(t *testing.T) {
	for in, want := range map[string]string{
		`"NameError: x\n"`: "NameError: x\n",
		`"  File \"a\"\n\nSyntaxError: '(' was never closed\n"`: "  File \"a\"\n\nSyntaxError: '(' was never closed\n",
		`"KeyboardInterrupt\n"`:                                 "KeyboardInterrupt\n",
		`"line one\nline two"`:                                  "",
		`"ValueError: a string that was returned"`:              "",
		`[1, 2]`: "",
		`null`:   "",
	} {
		if got := encodedException(in); got != want {
			t.Errorf("encodedException(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestTableFitsTerminal(t *testing.T) {
	cols := []Column{{Title: "ID", Right: true}, {Title: "ACCESS", Extra: true}, {Title: "TITLE", Flex: true}, {Title: "NOTE", Flex: true}}
	rows := [][]Cell{{{"1", Plain}, {"Locked", Plain}, {"日本語のタイトルです", Plain}, {"line one\nline two", Plain}}}
	for _, tc := range []struct {
		width   int
		want    string
		omitted []string
	}{
		{0, "ID  ACCESS  TITLE                 NOTE\n 1  Locked  日本語のタイトルです  line one⏎line two\n", nil},
		{40, "ID  ACCESS  TITLE          NOTE\n 1  Locked  日本語のタイ…  line one⏎lin…\n", nil},
		{20, "ID  TITLE    NOTE\n 1  日本語…  line o…\n", nil},
		{14, "ID  TITLE\n 1  日本語の…\n", []string{"NOTE"}},
	} {
		var b strings.Builder
		omitted := (&Printer{W: &b, Width: tc.width}).Table(cols, rows)
		if !slices.Equal(omitted, tc.omitted) {
			t.Errorf("width %d: omitted %v, want %v", tc.width, omitted, tc.omitted)
		}
		for line := range strings.Lines(b.String()) {
			if got := DisplayWidth(strings.TrimSuffix(line, "\n")); tc.width > 0 && got > tc.width {
				t.Errorf("width %d: line is %d wide: %s", tc.width, got, line)
			}
		}
		if b.String() != tc.want {
			t.Errorf("width %d:\n%s\nwant:\n%s", tc.width, b.String(), tc.want)
		}
	}
}

func TestMarkdown(t *testing.T) {
	var b strings.Builder
	p := &Printer{W: &b, Width: 24}
	p.Markdown("-- ## not a heading\r\n## Heading\r\n- a list item that is long enough to wrap\r\nbreak\\\r\n```python\r\nx = 'a line of code is never wrapped'\r\n```\r\n\x1b[2Jend")
	want := `## not a heading
Heading
- a list item that is
  long enough to wrap
break
    x = 'a line of code is never wrapped'
[2Jend
`
	if b.String() != want {
		t.Errorf("markdown printed:\n%s\nwant:\n%s", b.String(), want)
	}
}
