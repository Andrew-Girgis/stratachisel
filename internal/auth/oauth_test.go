package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestOAuthLoginRefreshAndLogout(t *testing.T) {
	var registeredClientID string
	var expectedChallenge string
	var revokedCount atomic.Int32

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resource":              srv.URL + "/mcp",
				"authorization_servers": []string{srv.URL},
				"scopes_supported":      []string{"mcp:read", "mcp:execute", "mcp:user-data"},
			})
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/o/authorize/",
				"token_endpoint":         srv.URL + "/o/token/",
				"revocation_endpoint":    srv.URL + "/o/revoke_token/",
				"registration_endpoint":  srv.URL + "/o/register",
			})
		case "/o/register":
			var req registerRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.TokenEndpointAuthMethod != "none" || len(req.RedirectURIs) != 1 {
				http.Error(w, "invalid register payload", http.StatusBadRequest)
				return
			}
			registeredClientID = "test-client-123"
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"client_id": registeredClientID,
			})
		case "/o/token/":
			if err := r.ParseForm(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			switch r.FormValue("grant_type") {
			case "authorization_code":
				if r.FormValue("client_id") != registeredClientID {
					http.Error(w, "bad client_id", http.StatusUnauthorized)
					return
				}
				if pkceS256(r.FormValue("code_verifier")) != expectedChallenge {
					http.Error(w, "bad PKCE verifier", http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "access-1",
					"refresh_token": "refresh-1",
					"token_type":    "Bearer",
					"expires_in":    3600,
					"scope":         DefaultScope,
				})
			case "refresh_token":
				if r.FormValue("refresh_token") != "refresh-1" {
					http.Error(w, "bad refresh token", http.StatusUnauthorized)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "access-2",
					"refresh_token": "refresh-2",
					"token_type":    "Bearer",
					"expires_in":    3600,
				})
			default:
				http.Error(w, "unsupported grant_type", http.StatusBadRequest)
			}
		case "/o/revoke_token/":
			revokedCount.Add(1)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := &Store{Path: filepath.Join(t.TempDir(), "auth.json")}
	mgr := NewManager(store)
	mgr.MCPURL = srv.URL + "/mcp"
	mgr.HTTPClient = srv.Client()

	creds, err := mgr.Login(context.Background(), LoginOptions{
		NoBrowser: true,
		Timeout:   5 * time.Second,
		OnAuthURL: func(rawAuthURL string) {
			go func() {
				parsed, parseErr := url.Parse(rawAuthURL)
				if parseErr != nil {
					return
				}
				q := parsed.Query()
				expectedChallenge = q.Get("code_challenge")
				cbURL, _ := url.Parse(q.Get("redirect_uri"))
				cbQ := cbURL.Query()
				cbQ.Set("code", "auth-code-xyz")
				cbQ.Set("state", q.Get("state"))
				cbURL.RawQuery = cbQ.Encode()
				resp, getErr := http.Get(cbURL.String())
				if getErr == nil {
					resp.Body.Close()
				}
			}()
		},
	})
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	if creds.AccessToken != "access-1" || creds.RefreshToken != "refresh-1" {
		t.Fatalf("unexpected creds: %+v", creds)
	}

	// ValidToken should return cached token without refreshing.
	tok, err := mgr.ValidToken(context.Background())
	if err != nil || tok != "access-1" {
		t.Fatalf("ValidToken = (%q, %v), want (access-1, nil)", tok, err)
	}

	// Expire token and ensure ValidToken auto-refreshes.
	creds.ExpiresAt = time.Now().Add(-1 * time.Minute)
	if err := store.Save(creds); err != nil {
		t.Fatalf("Save expired creds: %v", err)
	}
	tok, err = mgr.ValidToken(context.Background())
	if err != nil || tok != "access-2" {
		t.Fatalf("ValidToken after expiry = (%q, %v), want (access-2, nil)", tok, err)
	}

	// Logout should revoke both tokens and remove file.
	if err := mgr.Logout(context.Background()); err != nil {
		t.Fatalf("Logout failed: %v", err)
	}
	if got := revokedCount.Load(); got != 2 {
		t.Fatalf("revokedCount = %d, want 2", got)
	}
	if _, err := store.Load(); err == nil {
		t.Fatalf("expected credentials file to be removed after Logout")
	}
}
