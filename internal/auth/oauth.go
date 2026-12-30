package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	defaultCallbackPort = 43821
	clientDisplayName   = "stratachisel"
)

// ErrNotLoggedIn indicates that no local credentials exist.
var ErrNotLoggedIn = errors.New("not logged in; run `stratachisel login` first")

// Manager handles OAuth 2.1 discovery, DCR, PKCE login, token refresh, and revocation.
type Manager struct {
	MCPURL     string
	Scope      string
	HTTPClient *http.Client
	Store      *Store

	// tokenMu serializes refreshes. The server replaces the refresh token on use,
	// so of two at the same time, one would fail or save a token that is no longer
	// valid.
	tokenMu sync.Mutex
}

// NewManager creates an auth Manager with defaults.
func NewManager(store *Store) *Manager {
	return &Manager{
		MCPURL: DefaultMCPURL,
		Scope:  DefaultScope,
		HTTPClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		Store: store,
	}
}

func (m *Manager) httpClient() *http.Client {
	if m.HTTPClient != nil {
		return m.HTTPClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (m *Manager) mcpURL() string {
	if m.MCPURL != "" {
		return m.MCPURL
	}
	return DefaultMCPURL
}

func (m *Manager) scope() string {
	if m.Scope != "" {
		return m.Scope
	}
	return DefaultScope
}

type protectedResourceMeta struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
}

// Discover resolves OAuth 2.1 endpoints via RFC 9728 + RFC 8414 well-known metadata.
func (m *Manager) Discover(ctx context.Context) (*ServerMetadata, error) {
	u, err := url.Parse(m.mcpURL())
	if err != nil {
		return nil, fmt.Errorf("parse MCP URL: %w", err)
	}
	origin := fmt.Sprintf("%s://%s", u.Scheme, u.Host)

	prmURL := origin + "/.well-known/oauth-protected-resource"
	var prm protectedResourceMeta
	if err := m.getJSON(ctx, prmURL, &prm); err != nil {
		return nil, fmt.Errorf("fetch protected resource metadata: %w", err)
	}

	authServer := origin
	if len(prm.AuthorizationServers) > 0 && prm.AuthorizationServers[0] != "" {
		authServer = strings.TrimRight(prm.AuthorizationServers[0], "/")
	}

	asmURL := authServer + "/.well-known/oauth-authorization-server"
	var meta ServerMetadata
	if err := m.getJSON(ctx, asmURL, &meta); err != nil {
		return nil, fmt.Errorf("fetch authorization server metadata: %w", err)
	}
	if prm.Resource != "" {
		meta.Resource = prm.Resource
	} else {
		meta.Resource = m.mcpURL()
	}
	if len(prm.ScopesSupported) > 0 {
		meta.ScopesSupported = prm.ScopesSupported
	}
	if meta.AuthorizationEndpoint == "" || meta.TokenEndpoint == "" {
		return nil, errors.New("authorization server metadata missing required endpoints")
	}
	return &meta, nil
}

type registerRequest struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

type registerResponse struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"`
}

// RegisterClient performs RFC 7591 Dynamic Client Registration.
func (m *Manager) RegisterClient(ctx context.Context, regEndpoint, redirectURI string) (*registerResponse, error) {
	if regEndpoint == "" {
		return nil, errors.New("authorization server does not advertise a registration_endpoint")
	}
	payload := registerRequest{
		ClientName:              clientDisplayName,
		RedirectURIs:            []string{redirectURI},
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		TokenEndpointAuthMethod: "none",
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, regEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := m.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("dynamic client registration request: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("dynamic client registration failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var out registerResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("parse registration response: %w", err)
	}
	if out.ClientID == "" {
		return nil, errors.New("registration response missing client_id")
	}
	return &out, nil
}

// LoginOptions controls interactive login behavior.
type LoginOptions struct {
	NoBrowser bool
	OnAuthURL func(authURL string)
	Timeout   time.Duration
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

// Login runs the full OAuth 2.1 + PKCE + loopback callback browser flow and persists credentials.
func (m *Manager) Login(ctx context.Context, opts LoginOptions) (*Credentials, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	meta, err := m.Discover(ctx)
	if err != nil {
		return nil, err
	}

	listener, err := listenLoopback()
	if err != nil {
		return nil, fmt.Errorf("start OAuth callback server: %w", err)
	}
	defer listener.Close()

	redirectURI := fmt.Sprintf("http://%s/callback", listener.Addr().String())

	// Reuse existing DCR client_id only if it was registered for the exact same redirect_uri.
	var clientID, clientSecret string
	if m.Store != nil {
		if existing, loadErr := m.Store.Load(); loadErr == nil && existing.ClientID != "" && existing.RedirectURI == redirectURI {
			clientID = existing.ClientID
			clientSecret = existing.ClientSecret
		}
	}
	if clientID == "" {
		reg, err := m.RegisterClient(ctx, meta.RegistrationEndpoint, redirectURI)
		if err != nil {
			return nil, err
		}
		clientID = reg.ClientID
		clientSecret = reg.ClientSecret
	}

	verifier, err := randomURLSafe(32)
	if err != nil {
		return nil, fmt.Errorf("generate PKCE verifier: %w", err)
	}
	challenge := pkceS256(verifier)

	state, err := randomURLSafe(24)
	if err != nil {
		return nil, fmt.Errorf("generate OAuth state: %w", err)
	}

	type callbackResult struct {
		code string
		err  error
	}
	resultCh := make(chan callbackResult, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if errCode := q.Get("error"); errCode != "" {
			desc := q.Get("error_description")
			msg := errCode
			if desc != "" {
				msg = fmt.Sprintf("%s: %s", errCode, desc)
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, "<html><body><h2>Authentication failed</h2><p>%s</p><p>You can close this tab.</p></body></html>", html.EscapeString(msg))
			select {
			case resultCh <- callbackResult{err: fmt.Errorf("authorization denied: %s", msg)}:
			default:
			}
			return
		}
		if q.Get("state") != state {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, "<html><body><h2>Invalid state parameter</h2><p>Please retry login from your terminal.</p></body></html>")
			select {
			case resultCh <- callbackResult{err: errors.New("OAuth state mismatch")}:
			default:
			}
			return
		}
		code := q.Get("code")
		if code == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, "<html><body><h2>Missing authorization code</h2></body></html>")
			select {
			case resultCh <- callbackResult{err: errors.New("callback missing code parameter")}:
			default:
			}
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<html><body><h2>StrataChisel authenticated!</h2><p>You can close this tab and return to your terminal.</p></body></html>")
		select {
		case resultCh <- callbackResult{code: code}:
		default:
		}
	})

	srv := &http.Server{Handler: mux}
	go func() {
		_ = srv.Serve(listener)
	}()
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}()

	authURL, err := buildAuthURL(meta.AuthorizationEndpoint, url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {m.scope()},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {meta.Resource},
	})
	if err != nil {
		return nil, err
	}

	if opts.OnAuthURL != nil {
		opts.OnAuthURL(authURL)
	}
	if !opts.NoBrowser {
		_ = openBrowser(authURL)
	}

	var code string
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("timed out waiting for OAuth callback: %w", ctx.Err())
	case res := <-resultCh:
		if res.err != nil {
			return nil, res.err
		}
		code = res.code
	}

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {clientID},
		"code_verifier": {verifier},
		"resource":      {meta.Resource},
	}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}

	tok, err := m.postTokenForm(ctx, meta.TokenEndpoint, form)
	if err != nil {
		return nil, err
	}

	creds := &Credentials{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURI:  redirectURI,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		TokenType:    tok.TokenType,
		Scope:        tok.Scope,
		Server:       *meta,
	}
	if tok.ExpiresIn > 0 {
		creds.ExpiresAt = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	}

	if m.Store != nil {
		if err := m.Store.Save(creds); err != nil {
			return nil, err
		}
	}
	return creds, nil
}

// ValidToken returns a valid access token, refreshing automatically if near expiry.
func (m *Manager) ValidToken(ctx context.Context) (string, error) {
	m.tokenMu.Lock()
	defer m.tokenMu.Unlock()
	if m.Store == nil {
		return "", errors.New("auth store not configured")
	}
	creds, err := m.Store.Load()
	if err != nil {
		if errors.Is(err, ErrNotLoggedIn) || strings.Contains(err.Error(), "no such file") {
			return "", ErrNotLoggedIn
		}
		return "", err
	}
	if !creds.IsExpired(60 * time.Second) {
		return creds.AccessToken, nil
	}
	return m.refresh(ctx)
}

// RefreshToken refreshes the stored access token using the stored refresh token.
func (m *Manager) RefreshToken(ctx context.Context) (string, error) {
	m.tokenMu.Lock()
	defer m.tokenMu.Unlock()
	return m.refresh(ctx)
}

func (m *Manager) refresh(ctx context.Context) (string, error) {
	if m.Store == nil {
		return "", errors.New("auth store not configured")
	}
	creds, err := m.Store.Load()
	if err != nil {
		return "", ErrNotLoggedIn
	}
	if creds.RefreshToken == "" {
		return "", errors.New("access token expired and no refresh token is available; please run `login` again")
	}
	tokenEndpoint := creds.Server.TokenEndpoint
	if tokenEndpoint == "" {
		meta, err := m.Discover(ctx)
		if err != nil {
			return "", err
		}
		creds.Server = *meta
		tokenEndpoint = meta.TokenEndpoint
	}

	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {creds.RefreshToken},
		"client_id":     {creds.ClientID},
	}
	if creds.ClientSecret != "" {
		form.Set("client_secret", creds.ClientSecret)
	}
	if creds.Server.Resource != "" {
		form.Set("resource", creds.Server.Resource)
	}

	tok, err := m.postTokenForm(ctx, tokenEndpoint, form)
	if err != nil {
		return "", fmt.Errorf("refresh token failed (try running `login` again): %w", err)
	}
	creds.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		creds.RefreshToken = tok.RefreshToken
	}
	if tok.TokenType != "" {
		creds.TokenType = tok.TokenType
	}
	if tok.Scope != "" {
		creds.Scope = tok.Scope
	}
	if tok.ExpiresIn > 0 {
		creds.ExpiresAt = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	}

	if err := m.Store.Save(creds); err != nil {
		return "", err
	}
	return creds.AccessToken, nil
}

// Logout revokes tokens remotely (best-effort) and clears local credentials.
func (m *Manager) Logout(ctx context.Context) error {
	if m.Store == nil {
		return nil
	}
	creds, err := m.Store.Load()
	if err == nil && creds != nil && creds.Server.RevocationEndpoint != "" {
		revoke := func(tok, hint string) {
			if tok == "" {
				return
			}
			form := url.Values{
				"token":           {tok},
				"token_type_hint": {hint},
				"client_id":       {creds.ClientID},
			}
			if creds.ClientSecret != "" {
				form.Set("client_secret", creds.ClientSecret)
			}
			req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, creds.Server.RevocationEndpoint, strings.NewReader(form.Encode()))
			if reqErr != nil {
				return
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			resp, doErr := m.httpClient().Do(req)
			if doErr == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		}
		revoke(creds.RefreshToken, "refresh_token")
		revoke(creds.AccessToken, "access_token")
	}
	return m.Store.Clear()
}

func (m *Manager) getJSON(ctx context.Context, targetURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := m.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("GET %s returned %d: %s", targetURL, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, out)
}

func (m *Manager) postTokenForm(ctx context.Context, tokenEndpoint string, form url.Values) (*tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := m.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("token request: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("token endpoint returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return nil, fmt.Errorf("parse token response: %w", err)
	}
	if tok.AccessToken == "" {
		return nil, errors.New("token response missing access_token")
	}
	return &tok, nil
}

func listenLoopback() (net.Listener, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", defaultCallbackPort))
	if err == nil {
		return ln, nil
	}
	return net.Listen("tcp", "127.0.0.1:0")
}

func buildAuthURL(base string, params url.Values) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("parse authorization_endpoint: %w", err)
	}
	q := u.Query()
	for k, vals := range params {
		for _, v := range vals {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func randomURLSafe(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func pkceS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func openBrowser(rawURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", rawURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	default:
		cmd = exec.Command("xdg-open", rawURL)
	}
	return cmd.Start()
}
