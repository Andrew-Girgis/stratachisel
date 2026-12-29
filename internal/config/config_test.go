package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// isolate points the config dir at a temp dir and clears env overrides.
func isolate(t *testing.T) (configPath string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("STRATACHISEL_CONFIG_DIR", dir)
	t.Setenv(EnvWorkspace, "")
	t.Setenv(EnvEditor, "")
	t.Setenv(EnvLang, "")
	return filepath.Join(dir, FileName)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDefault(t *testing.T) {
	want := Config{WorkspacePath: "~/StrataScratch", DefaultEditor: "", DefaultLanguage: "sql", SplitProblem: true}
	if got := Default(); got != want {
		t.Fatalf("Default() = %+v, want %+v", got, want)
	}
}

func TestConfigPath(t *testing.T) {
	want := isolate(t)
	got, err := ConfigPath()
	if err != nil || got != want {
		t.Fatalf("ConfigPath() = %q, %v; want %q", got, err, want)
	}
}

func TestLoadMissingFile(t *testing.T) {
	path := isolate(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg != Default() {
		t.Fatalf("Load() = %+v, want defaults", cfg)
	}

	t.Setenv(EnvLang, "python")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.DefaultLanguage != "python" {
		t.Fatalf("env override not applied without a file: %+v", cfg)
	}

	if _, err := LoadFrom(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("LoadFrom(missing) error = %v, want os.ErrNotExist", err)
	}
}

func TestLoadUnreadableFile(t *testing.T) {
	path := isolate(t)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Fatal("expected an error when config.toml cannot be read")
	}
}

func TestParse(t *testing.T) {
	def := Default()
	with := func(edit func(*Config)) Config {
		c := def
		edit(&c)
		return c
	}
	tests := map[string]struct {
		in   string
		want Config
	}{
		"empty":         {"", def},
		"only comments": {"# hello\n\n   # indented\n", def},
		"all keys": {
			"# my config\nworkspace_path = \"$HOME/ss\" # trailing\ndefault_editor=\"nvim -p\"\n  default_language\t=\t'python'\nsplit_problem = false # no splits\n",
			Config{WorkspacePath: "$HOME/ss", DefaultEditor: "nvim -p", DefaultLanguage: "python", SplitProblem: false},
		},
		"hash and equals inside string":  {`default_editor = "a#b=c" # d`, with(func(c *Config) { c.DefaultEditor = "a#b=c" })},
		"escapes":                        {`default_editor = "a\"b\\c\td\u00e9\U0001F600"`, with(func(c *Config) { c.DefaultEditor = "a\"b\\c\tdé😀" })},
		"literal string keeps backslash": {`default_editor = 'C:\new'`, with(func(c *Config) { c.DefaultEditor = `C:\new` })},
		"unicode":                        {`workspace_path = "~/Été"`, with(func(c *Config) { c.WorkspacePath = "~/Été" })},
		"crlf and bom":                   {"\uFEFFdefault_language = \"r\"\r\nsplit_problem = false\r\n", with(func(c *Config) { c.DefaultLanguage = "r"; c.SplitProblem = false })},
		"quoted key":                     {`"default_language" = "r"`, with(func(c *Config) { c.DefaultLanguage = "r" })},
		"unknown keys ignored":           {"theme = \"dark\"\nretries = 3\ntags = [1, 2]\na.b = 1\ndefault_language = \"r\"\n", with(func(c *Config) { c.DefaultLanguage = "r" })},
		"keys in tables ignored":         {"split_problem = false\n[other] # t\ndefault_language = \"r\"\n[[more]]\n", with(func(c *Config) { c.SplitProblem = false })},
		"empty values keep defaults":     {"workspace_path = \"\"\ndefault_language = \"\"\n", def},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			writeFile(t, path, tc.in)
			got, err := LoadFrom(path)
			if err != nil {
				t.Fatalf("LoadFrom failed: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := map[string]struct{ line, wantMsg string }{
		"no equals":          {`default_language`, "expected key = value"},
		"no value":           {`default_language =`, "no value"},
		"comment as value":   {`default_language = # sql`, "no value"},
		"no key":             {`= "sql"`, "invalid key"},
		"key with space":     {`default language = "sql"`, "invalid key"},
		"unquoted string":    {`default_language = sql`, "quoted string"},
		"unclosed string":    {`default_language = "sql`, "closing quote"},
		"trailing backslash": {`default_language = "sql\`, "closing quote"},
		"text after string":  {`default_language = "sql" x`, "unexpected text"},
		"bad escape":         {`default_editor = "C:\Vim"`, "invalid escape"},
		"short unicode":      {`default_editor = "\u12"`, "unicode escape"},
		"bad unicode":        {`default_editor = "\uD800"`, "unicode escape"},
		"huge unicode":       {`default_editor = "\UFFFFFFFF"`, "unicode escape"},
		"multi-line string":  {`default_editor = """`, "multi-line"},
		"quoted bool":        {`split_problem = "true"`, "true or false"},
		"capitalised bool":   {`split_problem = True`, "true or false"},
		"unclosed table":     {`[table`, "closing ]"},
		"duplicate":          {"split_problem = true\nsplit_problem = true", "more than once"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			writeFile(t, path, "# line one\n"+tc.line+"\n")
			_, err := LoadFrom(path)
			var perr *ParseError
			if !errors.As(err, &perr) {
				t.Fatalf("error = %v, want *ParseError", err)
			}
			if wantLine := 2 + strings.Count(tc.line, "\n"); perr.Line != wantLine || perr.Path != path {
				t.Fatalf("error located at %s:%d, want %s:%d", perr.Path, perr.Line, path, wantLine)
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("error %q does not mention %q", err, tc.wantMsg)
			}
		})
	}
}

func TestLoadReportsMalformedFile(t *testing.T) {
	path := isolate(t)
	writeFile(t, path, "nonsense\n")
	var perr *ParseError
	if _, err := Load(); !errors.As(err, &perr) {
		t.Fatalf("Load error = %v, want *ParseError", err)
	}
}

func TestEnvPrecedence(t *testing.T) {
	path := isolate(t)
	writeFile(t, path, "workspace_path = \"/file\"\ndefault_editor = \"vim\"\ndefault_language = \"python\"\nsplit_problem = false\n")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	fromFile := Config{WorkspacePath: "/file", DefaultEditor: "vim", DefaultLanguage: "python", SplitProblem: false}
	if cfg != fromFile {
		t.Fatalf("file should beat defaults (and empty env vars be ignored): %+v", cfg)
	}

	t.Setenv(EnvWorkspace, "~/env")
	t.Setenv(EnvEditor, "hx")
	t.Setenv(EnvLang, "polars")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if want := (Config{WorkspacePath: "~/env", DefaultEditor: "hx", DefaultLanguage: "polars", SplitProblem: false}); cfg != want {
		t.Fatalf("env should beat file: got %+v, want %+v", cfg, want)
	}

	cfg, err = LoadFrom(path)
	if err != nil || cfg != fromFile {
		t.Fatalf("LoadFrom must ignore env overrides: %+v, %v", cfg, err)
	}
}

func TestExpandPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SC_DIR", "/data/ss")
	t.Setenv("SC_TILDE", "~/nested")
	t.Setenv("SC_EMPTY", "")

	for in, want := range map[string]string{
		"":                 "",
		"~":                home,
		"~/":               home,
		"~/StrataScratch":  filepath.Join(home, "StrataScratch"),
		"$HOME/work":       home + "/work",
		"${SC_DIR}/sql":    "/data/ss/sql",
		"$SC_TILDE/x":      filepath.Join(home, "nested", "x"),
		"/abs/path":        "/abs/path",
		"relative/~/path":  "relative/~/path",
		"~someone/project": "~someone/project",
	} {
		got, err := ExpandPath(in)
		if err != nil {
			t.Errorf("ExpandPath(%q) failed: %v", in, err)
		} else if got != want {
			t.Errorf("ExpandPath(%q) = %q, want %q", in, got, want)
		}
	}

	if got, err := ExpandPath("$SC_EMPTY/work"); err == nil || !strings.Contains(err.Error(), "$SC_EMPTY") {
		t.Errorf("unset variable: got %q, %v; want an error naming it", got, err)
	}
	if got, err := Default().Workspace(); err != nil || got != filepath.Join(home, "StrataScratch") {
		t.Errorf("Default().Workspace() = %q, %v", got, err)
	}
}

func TestSaveRoundTrip(t *testing.T) {
	for name, want := range map[string]Config{
		"defaults": Default(),
		"custom":   {WorkspacePath: "$HOME/Été 😀", DefaultEditor: "code --wait", DefaultLanguage: "pyspark"},
		"escaping": {WorkspacePath: `C:\new "dir" #1`, DefaultEditor: "a\tb\nc\x7f\x01'=", DefaultLanguage: "r", SplitProblem: true},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "nested", FileName)
			for range 2 { // the second pass overwrites an existing file
				if err := Save(path, want); err != nil {
					t.Fatalf("Save failed: %v", err)
				}
			}
			got, err := LoadFrom(path)
			if err != nil {
				t.Fatalf("LoadFrom failed: %v", err)
			}
			if got != want {
				t.Fatalf("round trip: got %+v, want %+v", got, want)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Fatalf("file mode = %o, want 600", perm)
			}
			if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("temp file left behind: %v", err)
			}
		})
	}
}

func TestSaveKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles.toml")
	link := filepath.Join(dir, FileName)
	writeFile(t, target, "")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	want := Default()
	want.DefaultLanguage = "python"
	if err := Save(link, want); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink was replaced: %v, %v", info, err)
	}
	if got, err := LoadFrom(target); err != nil || got != want {
		t.Fatalf("symlink target = %+v, %v; want %+v", got, err, want)
	}
}

func TestSaveRejectsInvalidUTF8(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	cfg := Default()
	cfg.WorkspacePath = "/bad\xff"
	if err := Save(path, cfg); err == nil {
		t.Fatal("expected an error for a path TOML cannot represent")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file written despite error: %v", err)
	}
}
