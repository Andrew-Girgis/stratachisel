package auth

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func writeAppFile(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResolveConfigDir(t *testing.T) {
	t.Run("STRATACHISEL_CONFIG_DIR overrides all", func(t *testing.T) {
		home := t.TempDir()
		legacyBase := filepath.Join(home, "Library", "Application Support")
		writeAppFile(t, filepath.Join(legacyBase, AppDirName), "auth.json")
		override := filepath.Join(home, "custom")

		env := map[string]string{
			"STRATACHISEL_CONFIG_DIR": override,
			"XDG_CONFIG_HOME":         filepath.Join(home, "xdg"),
		}
		for _, goos := range []string{"darwin", "linux", "windows"} {
			got, err := resolveConfigDir(
				goos,
				func(k string) string { return env[k] },
				func() (string, error) { return home, nil },
				func() (string, error) { return legacyBase, nil },
			)
			if err != nil || got != override {
				t.Fatalf("%s: got %q, %v; want %q", goos, got, err, override)
			}
		}
	})

	t.Run("darwin defaults to ~/.config/stratachisel", func(t *testing.T) {
		home := t.TempDir()
		legacyBase := filepath.Join(home, "Library", "Application Support")
		got, err := resolveConfigDir(
			"darwin",
			func(string) string { return "" },
			func() (string, error) { return home, nil },
			func() (string, error) { return legacyBase, nil },
		)
		want := filepath.Join(home, ".config", AppDirName)
		if err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	})

	t.Run("darwin respects absolute XDG_CONFIG_HOME", func(t *testing.T) {
		home := t.TempDir()
		xdg := filepath.Join(home, "my-xdg")
		legacyBase := filepath.Join(home, "Library", "Application Support")
		got, err := resolveConfigDir(
			"darwin",
			func(k string) string {
				if k == "XDG_CONFIG_HOME" {
					return xdg
				}
				return ""
			},
			func() (string, error) { return home, nil },
			func() (string, error) { return legacyBase, nil },
		)
		want := filepath.Join(xdg, AppDirName)
		if err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	})

	t.Run("darwin ignores relative XDG_CONFIG_HOME", func(t *testing.T) {
		home := t.TempDir()
		legacyBase := filepath.Join(home, "Library", "Application Support")
		got, err := resolveConfigDir(
			"darwin",
			func(k string) string {
				if k == "XDG_CONFIG_HOME" {
					return "relative/config"
				}
				return ""
			},
			func() (string, error) { return home, nil },
			func() (string, error) { return legacyBase, nil },
		)
		want := filepath.Join(home, ".config", AppDirName)
		if err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	})

	for _, file := range []string{"auth.json", "config.toml"} {
		t.Run("darwin falls back to Application Support when "+file+" exists there", func(t *testing.T) {
			home := t.TempDir()
			// Even an empty ~/.config/stratachisel directory should not block fallback.
			if err := os.MkdirAll(filepath.Join(home, ".config", AppDirName), 0o700); err != nil {
				t.Fatal(err)
			}
			legacyBase := filepath.Join(home, "Library", "Application Support")
			legacyDir := filepath.Join(legacyBase, AppDirName)
			writeAppFile(t, legacyDir, file)

			got, err := resolveConfigDir(
				"darwin",
				func(string) string { return "" },
				func() (string, error) { return home, nil },
				func() (string, error) { return legacyBase, nil },
			)
			if err != nil || got != legacyDir {
				t.Fatalf("got %q, %v; want %q", got, err, legacyDir)
			}
		})
	}

	t.Run("darwin prefers ~/.config/stratachisel when files exist in both", func(t *testing.T) {
		home := t.TempDir()
		preferred := filepath.Join(home, ".config", AppDirName)
		legacyBase := filepath.Join(home, "Library", "Application Support")
		writeAppFile(t, preferred, "config.toml")
		writeAppFile(t, filepath.Join(legacyBase, AppDirName), "auth.json")

		got, err := resolveConfigDir(
			"darwin",
			func(string) string { return "" },
			func() (string, error) { return home, nil },
			func() (string, error) { return legacyBase, nil },
		)
		if err != nil || got != preferred {
			t.Fatalf("got %q, %v; want %q", got, err, preferred)
		}
	})

	t.Run("non-darwin delegates to userConfigDir", func(t *testing.T) {
		base := filepath.Join(t.TempDir(), "os-config")
		for _, goos := range []string{"linux", "windows"} {
			got, err := resolveConfigDir(
				goos,
				func(string) string { return "" },
				func() (string, error) { return "/unused", nil },
				func() (string, error) { return base, nil },
			)
			want := filepath.Join(base, AppDirName)
			if err != nil || got != want {
				t.Fatalf("%s: got %q, %v; want %q", goos, got, err, want)
			}
		}
	})
}

func TestConfigDirCurrentOS(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skipf("not darwin or linux (%s)", runtime.GOOS)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("STRATACHISEL_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")

	got, err := ConfigDir()
	want := filepath.Join(home, ".config", AppDirName)
	if err != nil || got != want {
		t.Fatalf("default ConfigDir() = %q, %v; want %q", got, err, want)
	}

	xdg := filepath.Join(home, "custom-xdg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	got, err = ConfigDir()
	wantXDG := filepath.Join(xdg, AppDirName)
	if err != nil || got != wantXDG {
		t.Fatalf("XDG ConfigDir() = %q, %v; want %q", got, err, wantXDG)
	}

	if runtime.GOOS == "darwin" {
		t.Setenv("XDG_CONFIG_HOME", "")
		legacyDir := filepath.Join(home, "Library", "Application Support", AppDirName)
		writeAppFile(t, legacyDir, "auth.json")
		got, err = ConfigDir()
		if err != nil || got != legacyDir {
			t.Fatalf("darwin legacy fallback ConfigDir() = %q, %v; want %q", got, err, legacyDir)
		}
	}
}
