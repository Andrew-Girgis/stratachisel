package editor

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Andrew-Girgis/stratachisel/internal/config"
)

// isolate clears the editor variables and makes PATH a folder that holds only
// the named fake executables.
func isolate(t *testing.T, executables ...string) (binDir string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range executables {
		script(t, filepath.Join(dir, name), "exit 0")
	}
	t.Setenv("PATH", dir)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	return dir
}

func script(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestResolvePrecedence(t *testing.T) {
	isolate(t, "flag", "cfg", "visual", "editor", "nano", "vim")
	cfg := config.Config{DefaultEditor: "cfg"}
	expect := func(override, want string) {
		t.Helper()
		spec, err := Resolve(override, cfg)
		if err != nil || spec.Name != want || len(spec.Args) != 0 {
			t.Errorf("Resolve(%q) = %+v, %v; want %s", override, spec, err, want)
		}
	}
	t.Setenv("VISUAL", "visual")
	t.Setenv("EDITOR", "editor")
	expect("flag", "flag")
	expect("", "cfg")
	cfg.DefaultEditor = "  "
	expect("", "visual")
	t.Setenv("VISUAL", "")
	expect("", "editor")
	t.Setenv("EDITOR", "")
	expect("", "vim") // preferred over nano
}

func TestResolveFallback(t *testing.T) {
	order := []string{"nvim", "vim", "hx", "code", "cursor", "zed", "zeditor", "nano", "vi"}
	for i, want := range order {
		isolate(t, order[i:]...)
		spec, err := Resolve("", config.Config{})
		if err != nil || spec.Name != want {
			t.Errorf("with %v: got %+v, %v; want %s", order[i:], spec, err, want)
		}
	}

	isolate(t)
	if _, err := Resolve("", config.Config{}); err == nil || !strings.Contains(err.Error(), "no editor found") {
		t.Errorf("error = %v, want no editor found", err)
	}
}

func TestResolveNotInstalled(t *testing.T) {
	isolate(t, "nvim")
	for name, tc := range map[string]struct{ override, configured, visual, wantSource string }{
		"override": {"missing --wait", "nvim", "nvim", "--editor"},
		"config":   {"", "missing", "nvim", "default_editor"},
		"env":      {"", "", "missing", "$VISUAL"},
	} {
		t.Setenv("VISUAL", tc.visual)
		_, err := Resolve(tc.override, config.Config{DefaultEditor: tc.configured})
		if err == nil || !strings.Contains(err.Error(), "missing") || !strings.Contains(err.Error(), tc.wantSource) {
			t.Errorf("%s: error = %v, want one naming the editor and %s", name, err, tc.wantSource)
		}
	}
	for _, bad := range []string{`nvim "unclosed`, `""`} {
		if spec, err := Resolve(bad, config.Config{}); err == nil {
			t.Errorf("Resolve(%q) = %+v, want an error", bad, spec)
		}
	}
}

func TestResolvePaths(t *testing.T) {
	dir := isolate(t)
	t.Setenv("HOME", dir)
	want := filepath.Join(dir, "my editor")
	script(t, want, "exit 0")
	t.Chdir(dir)
	for _, command := range []string{`"` + want + `" -x`, `'./my editor' -x`, `~/my\ editor -x`} {
		spec, err := Resolve(command, config.Config{})
		if err != nil || !reflect.DeepEqual(spec, CommandSpec{Name: want, Args: []string{"-x"}}) {
			t.Errorf("Resolve(%s) = %+v, %v; want %s", command, spec, err, want)
		}
	}
}

func TestSplitWords(t *testing.T) {
	for in, want := range map[string][]string{
		"code --wait":                 {"code", "--wait"},
		"  nvim\t-u  NONE ":           {"nvim", "-u", "NONE"},
		`nvim -c "set nu"`:            {"nvim", "-c", "set nu"},
		`nvim -c 'echo "hi"'`:         {"nvim", "-c", `echo "hi"`},
		`nvim --cmd="set nu" ''`:      {"nvim", "--cmd=set nu", ""},
		`/opt/My\ Editor/ed`:          {"/opt/My Editor/ed"},
		`ed "a \"b\" c" 'd\'`:         {"ed", `a "b" c`, `d\`},
		`"C:\Program Files\ed.exe" x`: {`C:\Program Files\ed.exe`, "x"},
		`ed \`:                        {"ed", `\`},
	} {
		got, err := splitWords(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("splitWords(%s) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{`ed "a`, `ed 'a`, `ed "a\"`} {
		if got, err := splitWords(in); err == nil {
			t.Errorf("splitWords(%s) = %q, want an error", in, got)
		}
	}
}

func TestDetectInstalled(t *testing.T) {
	isolate(t, "zed", "vi", "nvim", "emacs")
	if got, want := DetectInstalled(), []string{"nvim", "zed"}; !reflect.DeepEqual(got, want) {
		t.Errorf("DetectInstalled() = %v, want %v", got, want)
	}
}

func TestBuildCommand(t *testing.T) {
	dir := t.TempDir()
	sol, doc := filepath.Join(dir, "solution.sql"), filepath.Join(dir, "problem.md")
	split := OpenTarget{ProblemDir: dir, SolutionPath: sol, ProblemDocPath: doc, SplitProblem: true}
	single := split
	single.SplitProblem = false
	noDoc := split
	noDoc.ProblemDocPath = ""

	for _, tc := range []struct {
		name   string
		args   []string
		target OpenTarget
		want   []string
	}{
		{"nvim", nil, split, []string{"-O", sol, doc}},
		{"nvim", nil, single, []string{sol}},
		{"nvim", nil, noDoc, []string{sol}},
		{"nvim", []string{"-u", "NONE"}, split, []string{"-u", "NONE", "-O", sol, doc}},
		{"/usr/bin/vim", nil, split, []string{"-O", sol, doc}},
		{"vi", nil, split, []string{"-O", sol, doc}},
		{"hx", nil, split, []string{"--vsplit", sol, doc}},
		{"helix", nil, single, []string{sol}},
		{"code", []string{"--wait"}, split, []string{"--wait", dir, sol, doc}},
		{"Code.exe", nil, single, []string{dir, sol}},
		{"cursor", nil, noDoc, []string{dir, sol}},
		{"windsurf", nil, single, []string{dir, sol}},
		{"codium", nil, single, []string{dir, sol}},
		{"zed", nil, split, []string{dir, sol, doc}},
		{"zeditor", nil, single, []string{dir, sol}},
		{"nano", nil, split, []string{sol}},
		{"emacs", []string{"-nw"}, split, []string{"-nw", sol}},
	} {
		cmd, err := BuildCommand(CommandSpec{Name: tc.name, Args: tc.args}, tc.target)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if want := append([]string{tc.name}, tc.want...); !reflect.DeepEqual(cmd.Args, want) {
			t.Errorf("%s (split %t): args = %q, want %q", tc.name, tc.target.SplitProblem, cmd.Args, want)
		}
		if cmd.Dir != dir || cmd.Stdin != os.Stdin || cmd.Stdout != os.Stdout || cmd.Stderr != os.Stderr {
			t.Errorf("%s: not attached to the terminal in the problem folder: %+v", tc.name, cmd)
		}
	}

	if _, err := BuildCommand(CommandSpec{}, split); err == nil {
		t.Error("an empty command should be rejected")
	}
	if _, err := BuildCommand(CommandSpec{Name: "nvim"}, OpenTarget{ProblemDir: dir}); err == nil {
		t.Error("an empty target should be rejected")
	}
}

func TestOpen(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	if err := os.Mkdir("problem", 0o755); err != nil {
		t.Fatal(err)
	}
	ed := filepath.Join(work, "ed")
	script(t, ed, `printf '%s|' "$PWD" "$@" > log`)

	// Relative paths still work although the editor runs in the problem folder.
	target := OpenTarget{SolutionPath: filepath.Join("problem", "solution.py")}
	if err := Open(CommandSpec{Name: ed, Args: []string{"a b"}}, target); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("problem", "log"))
	dir := filepath.Join(work, "problem")
	if want := dir + "|a b|" + filepath.Join(dir, "solution.py") + "|"; err != nil || string(got) != want {
		t.Errorf("editor saw %q, %v; want %q", got, err, want)
	}

	script(t, ed, "exit 3")
	if err := Open(CommandSpec{Name: ed}, target); err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("error = %v, want exit status 3", err)
	}
}
