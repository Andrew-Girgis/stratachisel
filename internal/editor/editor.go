// Package editor finds the user's editor and opens problems in it.
package editor

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/config"
)

// commonEditors are the editors looked for on PATH, in order of preference.
var commonEditors = []string{"nvim", "vim", "hx", "code", "cursor", "zed", "zeditor", "nano"}

// CommandSpec is an editor command: an executable and the arguments that come
// before any file names.
type CommandSpec struct {
	Name string
	Args []string
}

// OpenTarget is a problem to open.
type OpenTarget struct {
	ProblemDir     string // defaults to the folder of SolutionPath
	SolutionPath   string
	ProblemDocPath string
	// SplitProblem also opens ProblemDocPath, beside the solution if the editor
	// can do that from the command line.
	SplitProblem bool
}

// Resolve picks the editor: override, then the configured default, $VISUAL,
// $EDITOR, and finally the first common editor on PATH. An editor that was asked
// for but is not installed is an error rather than a reason to try the next one.
func Resolve(override string, cfg config.Config) (CommandSpec, error) {
	for _, c := range []struct{ source, command string }{
		{"--editor", override},
		{"default_editor", cfg.DefaultEditor},
		{"$VISUAL", os.Getenv("VISUAL")},
		{"$EDITOR", os.Getenv("EDITOR")},
	} {
		if strings.TrimSpace(c.command) == "" {
			continue
		}
		spec, err := parseCommand(c.command)
		if err != nil {
			return CommandSpec{}, fmt.Errorf("editor %q (from %s): %w", c.command, c.source, err)
		}
		return spec, nil
	}
	for _, name := range append(slices.Clone(commonEditors), "vi") {
		if onPath(name) {
			return CommandSpec{Name: name}, nil
		}
	}
	return CommandSpec{}, errors.New("no editor found: set default_editor in config.toml, or $VISUAL or $EDITOR")
}

// DetectInstalled returns the common editors that are on PATH.
func DetectInstalled() []string {
	var found []string
	for _, name := range commonEditors {
		if onPath(name) {
			found = append(found, name)
		}
	}
	return found
}

// BuildCommand returns the command that opens target, attached to the terminal.
func BuildCommand(spec CommandSpec, target OpenTarget) (*exec.Cmd, error) {
	if spec.Name == "" {
		return nil, errors.New("no editor command given")
	}
	if target.SolutionPath == "" {
		return nil, errors.New("no solution file to open")
	}
	if target.ProblemDir == "" {
		target.ProblemDir = filepath.Dir(target.SolutionPath)
	}
	// The editor runs in ProblemDir, where relative paths would not resolve.
	for _, path := range []*string{&target.ProblemDir, &target.SolutionPath, &target.ProblemDocPath} {
		if *path == "" {
			continue
		}
		abs, err := filepath.Abs(*path)
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", *path, err)
		}
		*path = abs
	}

	cmd := exec.Command(spec.Name, slices.Concat(spec.Args, targetArgs(spec.Name, target))...)
	cmd.Dir = target.ProblemDir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd, nil
}

// Open opens target and waits for the editor command to exit.
func Open(spec CommandSpec, target OpenTarget) error {
	cmd, err := BuildCommand(spec, target)
	if err != nil {
		return err
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("run editor %s: %w", spec.Name, err)
	}
	return nil
}

func targetArgs(name string, t OpenTarget) []string {
	split := t.SplitProblem && t.ProblemDocPath != ""
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".exe") {
	case "nvim", "vim", "vi":
		if split {
			return []string{"-O", t.SolutionPath, t.ProblemDocPath}
		}
	case "hx", "helix":
		if split {
			return []string{"--vsplit", t.SolutionPath, t.ProblemDocPath}
		}
	case "code", "cursor", "windsurf", "codium", "zed", "zeditor": // Arch packages Zed as zeditor
		args := []string{t.ProblemDir, t.SolutionPath}
		if split {
			args = append(args, t.ProblemDocPath)
		}
		return args
	}
	return []string{t.SolutionPath}
}

// parseCommand splits an editor command and checks that its executable exists.
func parseCommand(command string) (CommandSpec, error) {
	words, err := splitWords(command)
	if err != nil {
		return CommandSpec{}, err
	}
	name, err := config.ExpandPath(words[0]) // no shell is involved to expand "~/bin/nvim"
	if err != nil {
		return CommandSpec{}, err
	}
	if _, err := exec.LookPath(name); err != nil {
		return CommandSpec{}, err
	}
	if filepath.Base(name) != name {
		// The editor runs in another folder, where a relative path would not resolve.
		if name, err = filepath.Abs(name); err != nil {
			return CommandSpec{}, err
		}
	}
	return CommandSpec{Name: name, Args: words[1:]}, nil
}

// splitWords splits a non-blank command on whitespace, keeping quoted text
// together. A backslash escapes whitespace, quotes and backslashes; before
// anything else it is literal, as in a Windows path.
func splitWords(s string) ([]string, error) {
	var (
		words  []string
		word   strings.Builder
		inWord bool
		quote  rune
	)
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == '\\' && quote != '\'' && i+1 < len(runes) && strings.ContainsRune(" \t\"'\\", runes[i+1]):
			i++
			word.WriteRune(runes[i])
			inWord = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			inWord = true
		case strings.ContainsRune(" \t\r\n", r):
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("missing closing %c", quote)
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}

func onPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}
