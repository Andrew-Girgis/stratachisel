package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const (
	DefaultMCPURL = "https://api.stratascratch.com/mcp"
	DefaultScope  = "mcp:read mcp:execute mcp:user-data"
	AppDirName    = "stratachisel"
)

// ServerMetadata holds discovered OAuth 2.1 server endpoints.
type ServerMetadata struct {
	Resource              string   `json:"resource"`
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RevocationEndpoint    string   `json:"revocation_endpoint,omitempty"`
	RegistrationEndpoint  string   `json:"registration_endpoint,omitempty"`
	ScopesSupported       []string `json:"scopes_supported,omitempty"`
}

// Credentials holds persisted OAuth client registration and tokens.
type Credentials struct {
	ClientID     string         `json:"client_id"`
	ClientSecret string         `json:"client_secret,omitempty"`
	RedirectURI  string         `json:"redirect_uri"`
	AccessToken  string         `json:"access_token"`
	RefreshToken string         `json:"refresh_token,omitempty"`
	TokenType    string         `json:"token_type,omitempty"`
	Scope        string         `json:"scope,omitempty"`
	ExpiresAt    time.Time      `json:"expires_at,omitempty"`
	Server       ServerMetadata `json:"server"`
}

// IsExpired reports whether the access token is expired or within skew of expiring.
func (c *Credentials) IsExpired(skew time.Duration) bool {
	if c == nil || c.AccessToken == "" {
		return true
	}
	if c.ExpiresAt.IsZero() {
		return false
	}
	return time.Now().Add(skew).After(c.ExpiresAt)
}

// Store persists Credentials on disk.
type Store struct {
	Path string
}

// DefaultStore returns the default credential store path.
func DefaultStore() (*Store, error) {
	dir, err := ConfigDir()
	if err != nil {
		return nil, err
	}
	return &Store{Path: filepath.Join(dir, "auth.json")}, nil
}

// ConfigDir returns the application config directory.
//
// Precedence:
//  1. STRATACHISEL_CONFIG_DIR, if set.
//  2. On macOS, $XDG_CONFIG_HOME/stratachisel (when XDG_CONFIG_HOME is an
//     absolute path) or ~/.config/stratachisel. If neither auth.json nor
//     config.toml exists there, it falls back to
//     ~/Library/Application Support/stratachisel when either file already
//     exists there.
//  3. Elsewhere, os.UserConfigDir()/stratachisel.
func ConfigDir() (string, error) {
	return resolveConfigDir(runtime.GOOS, os.Getenv, os.UserHomeDir, os.UserConfigDir)
}

func resolveConfigDir(goos string, getenv func(string) string, userHomeDir, userConfigDir func() (string, error)) (string, error) {
	if env := getenv("STRATACHISEL_CONFIG_DIR"); env != "" {
		return env, nil
	}
	if goos == "darwin" {
		preferred, err := xdgConfigDir(getenv, userHomeDir)
		if err != nil {
			return "", err
		}
		if !hasAppFiles(preferred) {
			if base, err := userConfigDir(); err == nil && base != "" {
				legacy := filepath.Join(base, AppDirName)
				if filepath.Clean(legacy) != filepath.Clean(preferred) && hasAppFiles(legacy) {
					return legacy, nil
				}
			}
		}
		return preferred, nil
	}
	base, err := userConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(base, AppDirName), nil
}

func xdgConfigDir(getenv func(string) string, userHomeDir func() (string, error)) (string, error) {
	if xdg := getenv("XDG_CONFIG_HOME"); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, AppDirName), nil
	}
	home, err := userHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return filepath.Join(home, ".config", AppDirName), nil
}

func hasAppFiles(dir string) bool {
	for _, name := range []string{"auth.json", "config.toml"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

// Load reads credentials from disk. Returns os.ErrNotExist if not logged in.
func (s *Store) Load() (*Credentials, error) {
	data, err := os.ReadFile(s.Path)
	if err != nil {
		return nil, err
	}
	var creds Credentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return nil, fmt.Errorf("parse credentials %s: %w", s.Path, err)
	}
	return &creds, nil
}

// Save writes credentials to disk with owner-only permissions.
func (s *Store) Save(creds *Credentials) error {
	if creds == nil {
		return errors.New("credentials must not be nil")
	}
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal credentials: %w", err)
	}
	data = append(data, '\n')
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write credentials temp file: %w", err)
	}
	if err := os.Rename(tmp, s.Path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit credentials file: %w", err)
	}
	return nil
}

// Clear removes the stored credentials file if it exists.
func (s *Store) Clear() error {
	err := os.Remove(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
