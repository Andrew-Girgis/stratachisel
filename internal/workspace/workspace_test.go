package workspace

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Andrew-Girgis/stratachisel/internal/strata"
)

func mustNot(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func check(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, want %#v", what, got, want)
	}
}

func read(t *testing.T, path ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(path...))
	mustNot(t, err)
	return string(data)
}

func write(t *testing.T, content string, path ...string) {
	t.Helper()
	file := filepath.Join(path...)
	mustNot(t, os.MkdirAll(filepath.Dir(file), 0o755))
	mustNot(t, os.WriteFile(file, []byte(content), 0o644))
}

func scaffold(t *testing.T, root string, q *strata.Question, opts ScaffoldOptions) *ScaffoldResult {
	t.Helper()
	res, err := Scaffold(root, q, opts)
	mustNot(t, err)
	return res
}

func assertContains(t *testing.T, what, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s is missing %q:\n%s", what, want, text)
		}
	}
}

func assertExcludes(t *testing.T, what, text string, unwanted ...string) {
	t.Helper()
	for _, s := range unwanted {
		if strings.Contains(text, s) {
			t.Errorf("%s must not contain %q:\n%s", what, s, text)
		}
	}
}

// The questions below have the shape that the API returned on 2026-12-29.

func analytical() *strata.Question {
	return &strata.Question{
		ID: 2005, Slug: "2005-share-of-active-users", QuestionShort: "Share of Active Users",
		Difficulty: strata.DifficultyMedium, IsFreemium: true,
		Question: "Calculate the percentage of users.",
		Tables:   []string{"fb_active_users"},
		Datasets: []strata.Dataset{{Name: "fb_active_users", Columns: []strata.Column{
			{Name: "user_id", Type: "bigint"}, {Name: "a|b", Type: "text"},
		}}},
		Solutions:   json.RawMessage(`{"sql":"SPOILER"}`),
		Solution:    json.RawMessage(`"SPOILER"`),
		Walkthrough: json.RawMessage(`"SPOILER"`),
	}
}

func algorithm() *strata.Question {
	return &strata.Question{
		ID: 10395, Slug: "10395-alternate-min-max", QuestionType: "algorithm", Title: "Alternate Min-Max",
		Difficulty: strata.DifficultyMedium, FunctionName: "modify_array", Language: "python",
		Question:    "Modify a given array.\r\nReturn it.",
		Constraints: "- `arr` is a list.\r\n- Any length.",
		DefaultCode: strata.StarterCode{Raw: "def modify_array(arr):\r\n    pass"},
		Tests:       []strata.FunctionTest{{ID: 7, Input: "[13, 7]", Output: "[7, 13]", Description: "A mix.\r\nOf integers.", Public: true}},
		Hints:       []string{"SPOILER: sort it.", "SPOILER:\r\ndef modify_array(arr): ..."},
	}
}

func mlCoding(mode string) *strata.Question {
	q := &strata.Question{
		ID: 10738, Slug: "10738-kv-cache", QuestionType: "ml_coding", Title: "KV Cache",
		Difficulty: strata.DifficultyMedium, FunctionName: "decode", Mode: mode, Frameworks: []string{"jax", "numpy"},
		Question: "Implement attention.",
		Tests:    []strata.FunctionTest{{ID: 1, Input: "[[1.0]], 2", NamedInput: "x = [[1.0]], k = 2", Output: "[[2.0]]"}},
	}
	code := func(prefix string) strata.StarterCode {
		return strata.StarterCode{ByFramework: map[string]string{
			"numpy": "import numpy as np\r\n# " + prefix, "jax": "import jax\n# " + prefix + "\n\n",
		}}
	}
	if mode == strata.ModeDebug {
		q.BuggyCode = code("buggy")
	} else {
		q.DefaultCode = code("default")
	}
	return q
}

func TestInitRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "new", "StrataScratch")
	res, err := InitRoot(root, false)
	mustNot(t, err)
	check(t, "first result", res, InitResult{Root: root, Agents: Created, Claude: Created})
	check(t, "CLAUDE.md", read(t, root, "CLAUDE.md"), "@AGENTS.md\n")
	original := read(t, root, "AGENTS.md")
	assertContains(t, "AGENTS.md", original,
		"Socratic coding tutor", "explicitly", ".stratachisel/problem.json", "complete solution",
		"--assistant", "problem.md", "solution.<ext>",
		"stratachisel show", "stratachisel run", "stratachisel submit", "stratachisel hint", "stratachisel reset")
	assertExcludes(t, "AGENTS.md", original, "{{", "<no value>", "\n\n\n")

	write(t, "mine", root, "AGENTS.md")
	res, err = InitRoot(root, false)
	mustNot(t, err)
	check(t, "second result", res, InitResult{Root: root, Agents: Preserved, Claude: Preserved})
	check(t, "edited AGENTS.md", read(t, root, "AGENTS.md"), "mine")

	res, err = InitRoot(root, true)
	mustNot(t, err)
	check(t, "forced result", res, InitResult{Root: root, Agents: Overwritten, Claude: Overwritten})
	check(t, "forced AGENTS.md", read(t, root, "AGENTS.md"), original)

	if _, err := InitRoot("", false); err == nil {
		t.Error("an empty root should be rejected")
	}
}

func TestScaffoldAnalytical(t *testing.T) {
	const title = " Share of Active Users\n"
	hash := "#" + title + "# StrataScratch question 2005\n# Tables: fb_active_users\n"
	dashes := strings.ReplaceAll(hash, "#", "--")
	for codeType, want := range map[strata.CodeType]struct{ file, starter string }{
		0:                      {"solution.sql", dashes},
		strata.CodeTypeSQL:     {"solution.sql", dashes},
		strata.CodeTypeMySQL:   {"solution.sql", dashes},
		strata.CodeTypeMSSQL:   {"solution.sql", dashes},
		strata.CodeTypeOracle:  {"solution.sql", dashes},
		strata.CodeTypePython:  {"solution.py", hash + "\nimport pandas as pd\n"},
		strata.CodeTypePolars:  {"solution.py", hash + "\nimport polars as pl\n"},
		strata.CodeTypePySpark: {"solution.py", hash},
		strata.CodeTypeR:       {"solution.r", hash},
	} {
		t.Run(codeType.String(), func(t *testing.T) {
			root := t.TempDir()
			res := scaffold(t, root, analytical(), ScaffoldOptions{CodeType: codeType})
			dir := filepath.Join(root, "2005-share-of-active-users")
			check(t, "dir", res.ProblemDir, dir)
			check(t, "problem path", res.ProblemPath, filepath.Join(dir, "problem.md"))
			check(t, "solution path", res.SolutionPath, filepath.Join(dir, want.file))
			check(t, "solution status", res.Solution, Created)
			check(t, "root", res.Root, InitResult{Root: root, Agents: Created, Claude: Created})
			check(t, "starter", read(t, res.SolutionPath), want.starter)

			language := max(codeType, strata.CodeTypeSQL)
			_, meta, err := Discover(dir)
			mustNot(t, err)
			check(t, "saved metadata", meta, res.Meta)
			if meta.UpdatedAt.IsZero() {
				t.Error("UpdatedAt not set")
			}
			q := analytical()
			check(t, "metadata", *meta, ProblemMeta{
				QuestionID: 2005, Slug: q.Slug, Title: "Share of Active Users", QuestionType: "educational",
				Difficulty: strata.DifficultyMedium, CodeType: language, Language: language.String(),
				SolutionFile: want.file, Datasets: q.Datasets, UpdatedAt: meta.UpdatedAt,
			})

			doc := read(t, res.ProblemPath)
			assertContains(t, "problem.md", doc,
				"# Share of Active Users\n", "**ID:** 2005", "**Type:** Analytical", "**Difficulty:** Medium",
				"**Language:** "+language.String(), "**Access:** Free", "## Problem\n\nCalculate",
				"## Datasets\n\n### fb_active_users\n\n| Column | Type |\n| --- | --- |\n| user_id | bigint |\n| a\\|b | text |\n",
				"stratachisel run", "stratachisel submit", "stratachisel hint")
			assertExcludes(t, "problem.md", doc, "SPOILER", "## Constraints", "## Sample Tests", "Framework", "Mode")
			assertExcludes(t, "problem.json", read(t, dir, ".stratachisel", "problem.json"), "SPOILER")

			check(t, "local CLAUDE.md", read(t, dir, "CLAUDE.md"), "@AGENTS.md\n")
			agents := read(t, dir, "AGENTS.md")
			assertContains(t, "local AGENTS.md", agents, "# Share of Active Users\n", "2005", "Type: Analytical",
				"Language: "+language.String()+"\n", "problem.md", want.file, "Socratic coding tutor", "--assistant")
			assertExcludes(t, "local AGENTS.md", agents, "{{", "<no value>", "debugging question", "\n\n\n")
		})
	}
}

func TestScaffoldAlgorithm(t *testing.T) {
	root := t.TempDir()
	q := algorithm()
	res := scaffold(t, root, q, ScaffoldOptions{CodeType: strata.CodeTypeSQL, Framework: "numpy"}) // neither applies
	check(t, "starter", read(t, res.SolutionPath), "def modify_array(arr):\n    pass\n")
	check(t, "solution file", res.Meta.SolutionFile, "solution.py")
	check(t, "language", []any{res.Meta.CodeType, res.Meta.Language, res.Meta.Framework}, []any{strata.CodeTypePython, "python", ""})
	check(t, "hints", res.Meta.Hints, []string{"SPOILER: sort it.", "SPOILER:\ndef modify_array(arr): ..."})
	check(t, "test ID", res.Meta.Tests[0].ID, 7)

	doc := read(t, res.ProblemPath)
	assertContains(t, "problem.md", doc, "**Type:** Algorithm", "**Access:** Premium",
		"## Problem\n\nModify a given array.\nReturn it.\n", "## Constraints\n\n- `arr` is a list.\n- Any length.\n",
		"## Sample Tests\n\n### Test 7\n\nA mix.\nOf integers.\n\nInput:\n\n```text\n[13, 7]\n```\n\nExpected output:\n\n```text\n[7, 13]\n```\n")
	assertExcludes(t, "problem.md", doc, "SPOILER", "\r", "## Datasets")
	assertExcludes(t, "local AGENTS.md", read(t, res.ProblemDir, "AGENTS.md"), "SPOILER")

	check(t, "caller's question", q, algorithm()) // normalizing must not modify it

	q.DefaultCode = strata.StarterCode{Raw: " \r\n"}
	path, err := ResetSolution(res.ProblemDir, q, ScaffoldOptions{})
	mustNot(t, err)
	check(t, "generated starter", read(t, path), "# Alternate Min-Max\n# StrataScratch question 10395\n# Function: modify_array\n")
}

func TestScaffoldMLCoding(t *testing.T) {
	tests := map[string]struct {
		mode, framework            string
		wantFramework, wantStarter string
	}{
		"solve":         {"solve", "", "numpy", "import numpy as np\n# default\n"},
		"solve in jax":  {"solve", "JAX", "jax", "import jax\n# default\n"},
		"debug":         {"debug", "", "numpy", "import numpy as np\n# buggy\n"},
		"unknown":       {"solve", "torch", "torch", "# KV Cache\n# StrataScratch question 10738\n# Function: decode\n"},
		"debug in jax":  {"debug", "jax", "jax", "import jax\n# buggy\n"},
		"mode not sent": {"", "", "numpy", "import numpy as np\n# default\n"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			res := scaffold(t, t.TempDir(), mlCoding(tc.mode), ScaffoldOptions{Framework: tc.framework})
			check(t, "starter", read(t, res.SolutionPath), tc.wantStarter)
			check(t, "variant", []string{res.Meta.Mode, res.Meta.Framework, res.Meta.SolutionFile}, []string{tc.mode, tc.wantFramework, "solution.py"})
			doc := read(t, res.ProblemPath)
			assertContains(t, "problem.md", doc, "**Type:** ML Coding", "**Framework:** "+tc.wantFramework, "x = [[1.0]], k = 2")
			assertExcludes(t, "problem.md", doc, "```text\n[[1.0]], 2") // named_input is preferred
			if tc.mode != "" {
				assertContains(t, "problem.md", doc, "**Mode:** "+tc.mode)
			}
			agents := read(t, res.ProblemDir, "AGENTS.md")
			check(t, "debug note", strings.Contains(agents, "debugging question"), tc.mode == "debug")
			assertContains(t, "local AGENTS.md", agents, "python ("+tc.wantFramework+")")
		})
	}
}

func TestRescaffold(t *testing.T) {
	root := t.TempDir()
	first := scaffold(t, root, analytical(), ScaffoldOptions{CodeType: strata.CodeTypePython})
	dir := first.ProblemDir
	starter, agents := read(t, first.SolutionPath), read(t, dir, "AGENTS.md")
	edited := map[string]string{
		first.SolutionPath:               "my solution",
		filepath.Join(dir, "AGENTS.md"):  "my agents",
		filepath.Join(dir, "CLAUDE.md"):  "my claude",
		filepath.Join(root, "AGENTS.md"): "my root agents",
	}
	for path, content := range edited {
		write(t, content, path)
	}
	write(t, "stale", dir, "problem.md")

	// Without a language, the folder keeps the one it has.
	res := scaffold(t, root, analytical(), ScaffoldOptions{})
	check(t, "language", res.Meta.CodeType, strata.CodeTypePython)
	check(t, "status", []any{res.Solution, res.VariantChanged}, []any{Preserved, false})
	for path, content := range edited {
		check(t, path, read(t, path), content)
	}
	assertContains(t, "refreshed problem.md", read(t, dir, "problem.md"), "# Share of Active Users")

	// Polars shares solution.py with pandas, so the old code stays but is reported.
	res = scaffold(t, root, analytical(), ScaffoldOptions{CodeType: strata.CodeTypePolars})
	check(t, "status", []any{res.Solution, res.VariantChanged}, []any{Preserved, true})
	check(t, "solution", read(t, res.SolutionPath), "my solution")

	// SQL has its own file.
	res = scaffold(t, root, analytical(), ScaffoldOptions{CodeType: strata.CodeTypeSQL})
	check(t, "status", []any{res.Solution, res.VariantChanged}, []any{Created, false})
	check(t, "python solution", read(t, first.SolutionPath), "my solution")

	res = scaffold(t, root, analytical(), ScaffoldOptions{CodeType: strata.CodeTypePython, Force: true})
	check(t, "status", []any{res.Solution, res.VariantChanged}, []any{Overwritten, false})
	check(t, "forced solution", read(t, res.SolutionPath), starter)
	check(t, "forced AGENTS.md", read(t, dir, "AGENTS.md"), agents)
	check(t, "forced CLAUDE.md", read(t, dir, "CLAUDE.md"), "@AGENTS.md\n")
	check(t, "root AGENTS.md", read(t, root, "AGENTS.md"), "my root agents")
}

func TestScaffoldRejects(t *testing.T) {
	with := func(edit func(*strata.Question)) *strata.Question {
		q := analytical()
		edit(q)
		return q
	}
	for name, tc := range map[string]struct {
		q    *strata.Question
		opts ScaffoldOptions
	}{
		"nil question":     {nil, ScaffoldOptions{}},
		"no ID":            {with(func(q *strata.Question) { q.ID = 0 }), ScaffoldOptions{}},
		"bad code type":    {analytical(), ScaffoldOptions{CodeType: 9}},
		"bad type":         {analytical(), ScaffoldOptions{QuestionType: "bogus"}},
		"concept question": {analytical(), ScaffoldOptions{QuestionType: "concept"}},
	} {
		root := filepath.Join(t.TempDir(), "ws")
		if _, err := Scaffold(root, tc.q, tc.opts); err == nil {
			t.Errorf("%s: expected an error", name)
		}
		if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: files were written", name)
		}
	}

	root := t.TempDir()
	scaffold(t, root, analytical(), ScaffoldOptions{})
	other := with(func(q *strata.Question) { q.ID = 1 })
	if _, err := Scaffold(root, other, ScaffoldOptions{Force: true}); err == nil {
		t.Error("a folder that holds another question must not be reused")
	}
}

func TestResetSolution(t *testing.T) {
	root := t.TempDir()
	res := scaffold(t, root, analytical(), ScaffoldOptions{CodeType: strata.CodeTypePolars})
	starter := read(t, res.SolutionPath)
	write(t, "my solution", res.SolutionPath)
	write(t, "my agents", res.ProblemDir, "AGENTS.md")

	path, err := ResetSolution(res.ProblemDir, analytical(), ScaffoldOptions{}) // keeps Polars
	mustNot(t, err)
	check(t, "path", path, res.SolutionPath)
	check(t, "solution", read(t, path), starter)
	check(t, "AGENTS.md", read(t, res.ProblemDir, "AGENTS.md"), "my agents")

	// Metadata follows a reset to another language.
	path, err = ResetSolution(res.ProblemDir, analytical(), ScaffoldOptions{CodeType: strata.CodeTypePython})
	mustNot(t, err)
	assertContains(t, "solution", read(t, path), "import pandas as pd")
	_, meta, err := Discover(res.ProblemDir)
	mustNot(t, err)
	check(t, "code type", meta.CodeType, strata.CodeTypePython)

	if _, err := ResetSolution(res.ProblemDir, algorithm(), ScaffoldOptions{}); err == nil {
		t.Error("resetting with another question should fail")
	}
	if _, err := ResetSolution(res.ProblemDir, nil, ScaffoldOptions{}); err == nil {
		t.Error("resetting without a question should fail")
	}
}

// A dotfiles-style symlink is written through, not replaced.
func TestForceFollowsSymlinks(t *testing.T) {
	root, target := t.TempDir(), filepath.Join(t.TempDir(), "agents.md")
	write(t, "mine", target)
	if err := os.Symlink(target, filepath.Join(root, "AGENTS.md")); err != nil {
		t.Skip(err)
	}
	_, err := InitRoot(root, true)
	mustNot(t, err)
	check(t, "target", read(t, target), read(t, root, "AGENTS.md"))
	assertContains(t, "target", read(t, target), "Socratic")
}

func TestDiscover(t *testing.T) {
	root := t.TempDir()
	res := scaffold(t, root, algorithm(), ScaffoldOptions{})
	nested := filepath.Join(res.ProblemDir, "scratch", "deep")
	mustNot(t, os.MkdirAll(nested, 0o755))

	for _, start := range []string{res.ProblemDir, nested} {
		dir, meta, err := Discover(start)
		mustNot(t, err)
		check(t, "dir", dir, res.ProblemDir)
		check(t, "meta", meta, res.Meta)
	}
	t.Chdir(nested)
	dir, _, err := Discover(".")
	mustNot(t, err)
	check(t, "relative ID", filepath.Base(dir), "10395-alternate-min-max")

	for _, start := range []string{root, filepath.Join(root, "missing")} {
		if _, meta, err := Discover(start); !errors.Is(err, ErrNotInProblem) || meta != nil {
			t.Errorf("Discover(%s) = %v, %v; want ErrNotInProblem", start, meta, err)
		}
	}

	for name, content := range map[string]string{
		"not JSON":        "{",
		"no question":     "{}",
		"escaping":        `{"question_id":1,"solution_file":"../../secret"}`,
		"no solution":     `{"question_id":1}`,
		"solution is dir": `{"question_id":1,"solution_file":"."}`,
	} {
		write(t, content, res.ProblemDir, ".stratachisel", "problem.json")
		if _, _, err := Discover(nested); err == nil || errors.Is(err, ErrNotInProblem) {
			t.Errorf("%s: error = %v, want a parse error", name, err)
		}
	}
}

func TestFindByIDAndListLocal(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ws")
	list, err := ListLocal(root)
	mustNot(t, err)
	check(t, "missing root", list, map[int]string{})
	if _, _, err := FindByID(root, 2005); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("FindByID in a missing root: %v, want os.ErrNotExist", err)
	}

	a := scaffold(t, root, analytical(), ScaffoldOptions{})
	b := scaffold(t, root, algorithm(), ScaffoldOptions{})
	write(t, "{", root, "damaged", ".stratachisel", "problem.json")
	write(t, "x", root, "unrelated", "notes.md")

	list, err = ListLocal(root)
	mustNot(t, err)
	check(t, "list", list, map[int]string{2005: a.ProblemDir, 10395: b.ProblemDir})

	dir, meta, err := FindByID(root, 10395)
	mustNot(t, err)
	check(t, "dir", dir, b.ProblemDir)
	check(t, "meta", meta, b.Meta)
	if _, _, err := FindByID(root, 1); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("FindByID(1): %v, want os.ErrNotExist", err)
	}

	// Scaffolding again repairs damaged metadata and keeps the solution.
	write(t, "my solution", a.SolutionPath)
	write(t, "{", a.ProblemDir, ".stratachisel", "problem.json")
	check(t, "status", scaffold(t, root, analytical(), ScaffoldOptions{}).Solution, Preserved)
	_, _, err = FindByID(root, 2005)
	mustNot(t, err)
}

func TestReadSolution(t *testing.T) {
	res := scaffold(t, t.TempDir(), analytical(), ScaffoldOptions{})
	write(t, "SELECT 1", res.SolutionPath)
	got, err := ReadSolution(res.ProblemDir, res.Meta)
	mustNot(t, err)
	check(t, "solution", got, "SELECT 1")

	mustNot(t, os.Remove(res.SolutionPath))
	if _, err := ReadSolution(res.ProblemDir, res.Meta); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing solution: %v, want os.ErrNotExist", err)
	}
	write(t, "secret", filepath.Dir(res.ProblemDir), "secret")
	for _, meta := range []*ProblemMeta{nil, {}, {SolutionFile: "../secret"}, {SolutionFile: "/etc/hostname"}} {
		if got, err := ReadSolution(res.ProblemDir, meta); err == nil {
			t.Errorf("ReadSolution(%+v) = %q, want an error", meta, got)
		}
	}
}

func TestDirName(t *testing.T) {
	for _, tc := range []struct{ slug, title, want string }{
		{"2005-share-of-active-users", "T", "2005-share-of-active-users"},
		{"../../etc/passwd", "T", "etc-passwd"},
		{`..\..\Windows`, "T", "windows"},
		{"/abs/path", "T", "abs-path"},
		{"a..b\x00c\nd:e", "T", "a-b-c-d-e"},
		{"snake_case", "T", "snake_case"},
		{"..", "Top 5% (Hard)!", "5-top-5-hard"},
		{"", "Share of  Active Users", "5-share-of-active-users"},
		{"", "../up", "5-up"},
		{"", "数据", "5"},
		{"", "", "5"},
		{strings.Repeat("a", 99) + "-" + strings.Repeat("b", 300), "T", strings.Repeat("a", 99)},
	} {
		if got := dirName(&strata.Question{ID: 5, Slug: tc.slug, Title: tc.title}); got != tc.want {
			t.Errorf("dirName(%q, %q) = %q, want %q", tc.slug, tc.title, got, tc.want)
		}
	}

	root := t.TempDir()
	q := analytical()
	q.Slug = "../../escape"
	check(t, "scaffolded dir", scaffold(t, root, q, ScaffoldOptions{}).ProblemDir, filepath.Join(root, "escape"))
}

// Text from the API must not break out of the structure around it.
func TestRenderEscaping(t *testing.T) {
	q := analytical()
	q.QuestionShort = "Title\r\nDROP TABLE x"
	q.Datasets[0].Name = "t\nSELECT 1"
	q.Tests = []strata.FunctionTest{{ID: 1, Input: "a ```` b", Output: "c"}}
	res := scaffold(t, t.TempDir(), q, ScaffoldOptions{})
	for line := range strings.Lines(read(t, res.SolutionPath)) {
		if !strings.HasPrefix(line, "-- ") {
			t.Errorf("uncommented starter line %q", line)
		}
	}
	assertContains(t, "problem.md", read(t, res.ProblemPath), "# Title DROP TABLE x\n", "`````text\na ```` b\n`````\n")
}
