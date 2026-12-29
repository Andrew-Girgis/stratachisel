// Package config loads and saves user preferences from config.toml.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Andrew-Girgis/stratachisel/internal/auth"
)

const (
	FileName = "config.toml"

	EnvWorkspace = "STRATACHISEL_WORKSPACE"
	EnvEditor    = "STRATACHISEL_EDITOR"
	EnvLang      = "STRATACHISEL_LANG"

	defaultWorkspacePath = "~/StrataScratch"
	defaultLanguage      = "sql"
)

const (
	keyWorkspacePath   = "workspace_path"
	keyDefaultEditor   = "default_editor"
	keyDefaultLanguage = "default_language"
	keySplitProblem    = "split_problem"
)

// Config holds user preferences.
type Config struct {
	// WorkspacePath is where solution files live, exactly as the user wrote it
	// (it may contain "~/" or "$VAR"). Use Workspace for a path to open.
	WorkspacePath string
	// DefaultEditor is the editor command. Empty means auto-detect via
	// $VISUAL, then $EDITOR, then common editors.
	DefaultEditor string
	// DefaultLanguage is the language used when none is given.
	DefaultLanguage string
	// SplitProblem opens problem.md beside the solution in editors that support it.
	SplitProblem bool
}

// Workspace returns WorkspacePath with "~/" and environment variables expanded.
func (c Config) Workspace() (string, error) {
	return ExpandPath(c.WorkspacePath)
}

// ParseError describes a malformed line in a config file.
type ParseError struct {
	Path string
	Line int
	Msg  string
}

func (e *ParseError) Error() string {
	return fmt.Sprintf("parse config %s:%d: %s", e.Path, e.Line, e.Msg)
}

// Default returns the built-in configuration.
func Default() Config {
	return Config{
		WorkspacePath:   defaultWorkspacePath,
		DefaultLanguage: defaultLanguage,
		SplitProblem:    true,
	}
}

// ConfigPath returns the path of config.toml in the application config directory.
func ConfigPath() (string, error) {
	dir, err := auth.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, FileName), nil
}

// Load returns the effective configuration: defaults, overridden by config.toml
// (if it exists), overridden by STRATACHISEL_* environment variables.
func Load() (Config, error) {
	path, err := ConfigPath()
	if err != nil {
		return Default(), err
	}
	cfg, err := LoadFrom(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Default(), err
	}
	applyEnv(&cfg)
	return cfg, nil
}

// LoadFrom reads the config file at path over the defaults. It does not apply
// environment overrides, so its result can be edited and passed to Save without
// writing a temporary override to disk. A missing file returns the defaults and
// an error matching os.ErrNotExist.
func LoadFrom(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Default(), fmt.Errorf("read config: %w", err)
	}
	cfg, err := parse(path, string(data))
	if err != nil {
		return Default(), err
	}
	return cfg, nil
}

// Save writes cfg to path, replacing the whole file (including any comments or
// unknown keys the user added).
func Save(path string, cfg Config) error {
	var b strings.Builder
	b.WriteString("# stratachisel configuration\n")
	for _, f := range []struct{ comment, key, value string }{
		{"Where solution files are stored. Supports ~/ and $VAR.", keyWorkspacePath, cfg.WorkspacePath},
		{`Editor command. Empty means auto-detect ($VISUAL, then $EDITOR).`, keyDefaultEditor, cfg.DefaultEditor},
		{"Language used when none is given.", keyDefaultLanguage, cfg.DefaultLanguage},
	} {
		if !utf8.ValidString(f.value) {
			return fmt.Errorf("save config: %s is not valid UTF-8", f.key)
		}
		fmt.Fprintf(&b, "\n# %s\n%s = %s\n", f.comment, f.key, quote(f.value))
	}
	fmt.Fprintf(&b, "\n# Open problem.md beside the solution in editors that support splits.\n%s = %t\n", keySplitProblem, cfg.SplitProblem)

	// Write through a symlink (e.g. into a dotfiles repo) rather than replacing it.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("write config temp file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit config file: %w", err)
	}
	return nil
}

// ExpandPath expands $VAR and ${VAR} references and a leading "~" or "~/".
// Referencing an unset or empty variable is an error, because dropping it would
// silently turn "$DIR/work" into "/work".
func ExpandPath(p string) (string, error) {
	var missing []string
	expanded := os.Expand(p, func(name string) string {
		value := os.Getenv(name)
		if value == "" {
			missing = append(missing, "$"+name)
		}
		return value
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("expand path %q: %s not set", p, strings.Join(missing, ", "))
	}
	if expanded != "~" && !strings.HasPrefix(expanded, "~/") {
		return expanded, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("expand path %q: %w", p, err)
	}
	return filepath.Join(home, expanded[1:]), nil
}

func applyEnv(cfg *Config) {
	for name, field := range map[string]*string{
		EnvWorkspace: &cfg.WorkspacePath,
		EnvEditor:    &cfg.DefaultEditor,
		EnvLang:      &cfg.DefaultLanguage,
	} {
		if value := os.Getenv(name); value != "" {
			*field = value
		}
	}
}

// parse reads the subset of TOML that config.toml needs: comments, table
// headers, and single-line key/value pairs. Unknown keys, and every key inside
// a table, are ignored. An empty workspace or language keeps its default.
func parse(path, data string) (Config, error) {
	cfg := Default()
	stringFields := map[string]*string{
		keyWorkspacePath:   &cfg.WorkspacePath,
		keyDefaultEditor:   &cfg.DefaultEditor,
		keyDefaultLanguage: &cfg.DefaultLanguage,
	}
	seen := map[string]bool{}
	inTable := false

	data = strings.TrimPrefix(data, "\uFEFF")
	lineNo := 0
	for line := range strings.SplitSeq(data, "\n") {
		lineNo++
		fail := func(format string, args ...any) (Config, error) {
			return Config{}, &ParseError{Path: path, Line: lineNo, Msg: fmt.Sprintf(format, args...)}
		}

		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			header, _, _ := strings.Cut(line, "#")
			if !strings.HasSuffix(strings.TrimSpace(header), "]") {
				return fail("table header is missing a closing ]")
			}
			inTable = true
			continue
		}

		rawKey, value, ok := strings.Cut(line, "=")
		if !ok {
			return fail("expected key = value, got %q", line)
		}
		key, ok := parseKey(rawKey)
		if !ok {
			return fail("invalid key %q", strings.TrimSpace(rawKey))
		}
		value = strings.TrimSpace(value)
		if value == "" || value[0] == '#' {
			return fail("%s has no value", key)
		}
		if inTable {
			continue
		}

		field, isString := stringFields[key]
		if !isString && key != keySplitProblem {
			continue
		}
		if seen[key] {
			return fail("%s is set more than once", key)
		}
		seen[key] = true

		if isString {
			s, err := parseString(value)
			if err != nil {
				return fail("%s: %v", key, err)
			}
			*field = s
			continue
		}
		word, _, _ := strings.Cut(value, "#")
		switch strings.TrimSpace(word) {
		case "true":
			cfg.SplitProblem = true
		case "false":
			cfg.SplitProblem = false
		default:
			return fail("%s must be true or false, got %s", key, value)
		}
	}

	if cfg.WorkspacePath == "" {
		cfg.WorkspacePath = defaultWorkspacePath
	}
	if cfg.DefaultLanguage == "" {
		cfg.DefaultLanguage = defaultLanguage
	}
	return cfg, nil
}

// parseKey accepts a bare, dotted, or fully quoted key.
func parseKey(raw string) (string, bool) {
	key := strings.TrimSpace(raw)
	if len(key) > 2 && (key[0] == '"' || key[0] == '\'') && key[len(key)-1] == key[0] {
		return key[1 : len(key)-1], true
	}
	if key == "" {
		return "", false
	}
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
		default:
			return "", false
		}
	}
	return key, true
}

// parseString reads a TOML basic ("...") or literal ('...') string, optionally
// followed by a comment.
func parseString(value string) (string, error) {
	delim := value[0]
	if delim != '"' && delim != '\'' {
		return "", fmt.Errorf("must be a quoted string, got %s", value)
	}
	if strings.HasPrefix(value, strings.Repeat(string(delim), 3)) {
		return "", errors.New("multi-line strings are not supported")
	}

	var b strings.Builder
	for i := 1; i < len(value); i++ {
		c := value[i]
		if c == delim {
			rest := strings.TrimSpace(value[i+1:])
			if rest != "" && rest[0] != '#' {
				return "", fmt.Errorf("unexpected text after string: %s", rest)
			}
			return b.String(), nil
		}
		if c != '\\' || delim == '\'' {
			b.WriteByte(c)
			continue
		}

		i++
		if i == len(value) {
			break
		}
		switch value[i] {
		case '"', '\\':
			b.WriteByte(value[i])
		case 'b':
			b.WriteByte('\b')
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'f':
			b.WriteByte('\f')
		case 'r':
			b.WriteByte('\r')
		case 'u', 'U':
			digits := 4
			if value[i] == 'U' {
				digits = 8
			}
			if i+digits >= len(value) {
				return "", errors.New("incomplete unicode escape")
			}
			code, err := strconv.ParseUint(value[i+1:i+1+digits], 16, 32)
			if err != nil || code > utf8.MaxRune || !utf8.ValidRune(rune(code)) {
				return "", fmt.Errorf(`invalid unicode escape \%s`, value[i:i+1+digits])
			}
			b.WriteRune(rune(code))
			i += digits
		default:
			return "", fmt.Errorf(`invalid escape \%c (use \\ for a backslash, or single quotes)`, value[i])
		}
	}
	return "", errors.New("string is missing its closing quote")
}

// quote formats s as a TOML basic string.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
