package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ProtocolVersion = "2025-06-18"
	ClientName      = "stratachisel"
	ClientVersion   = "0.1.0"
)

// ErrUnauthorized is returned when the MCP endpoint rejects the bearer token with HTTP 401.
var ErrUnauthorized = errors.New("MCP endpoint returned 401 Unauthorized")

// TokenProvider returns a valid bearer token (and can force-refresh on 401).
type TokenProvider interface {
	ValidToken(ctx context.Context) (string, error)
	RefreshToken(ctx context.Context) (string, error)
}

// Client is a Streamable HTTP MCP JSON-RPC 2.0 client. Its methods can be called
// concurrently.
type Client struct {
	Endpoint      string
	HTTPClient    *http.Client
	Tokens        TokenProvider
	ProtocolVer   string
	SessionID     string
	ServerInfo    *Implementation
	nextRequestID atomic.Int64

	initMu      sync.Mutex // held during the handshake; guards initialized
	initialized bool
	mu          sync.Mutex // guards SessionID, ProtocolVer and ServerInfo
}

// Implementation describes an MCP client or server.
type Implementation struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Tool describes an MCP tool returned by tools/list.
type Tool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// ContentItem is an entry in a tools/call content array.
type ContentItem struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// CallToolResult is the parsed response of tools/call.
type CallToolResult struct {
	Content           []ContentItem   `json:"content,omitempty"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
	IsError           bool            `json:"isError,omitempty"`
	Raw               json.RawMessage `json:"-"`
}

// Text concatenates all text content items in the result.
func (r *CallToolResult) Text() string {
	var parts []string
	for _, item := range r.Content {
		if item.Text != "" {
			parts = append(parts, item.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// NewClient constructs a Streamable HTTP MCP client.
func NewClient(endpoint string, tokens TokenProvider) *Client {
	return &Client{
		Endpoint: endpoint,
		HTTPClient: &http.Client{
			Timeout: 60 * time.Second,
		},
		Tokens:      tokens,
		ProtocolVer: ProtocolVersion,
	}
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 60 * time.Second}
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      *int64 `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if len(e.Data) > 0 {
		return fmt.Sprintf("MCP RPC error %d: %s (%s)", e.Code, e.Message, string(e.Data))
	}
	return fmt.Sprintf("MCP RPC error %d: %s", e.Code, e.Message)
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Initialize performs the MCP initialize handshake and notifications/initialized notification.
func (c *Client) Initialize(ctx context.Context) error {
	c.initMu.Lock()
	defer c.initMu.Unlock()
	if c.initialized {
		return nil
	}
	_, version := c.session()
	raw, err := c.callRPC(ctx, "initialize", map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]string{
			"name":    ClientName,
			"version": ClientVersion,
		},
	})
	if err != nil {
		return fmt.Errorf("MCP initialize: %w", err)
	}

	var initRes struct {
		ProtocolVersion string          `json:"protocolVersion"`
		ServerInfo      *Implementation `json:"serverInfo"`
	}
	if err := json.Unmarshal(raw, &initRes); err == nil {
		c.mu.Lock()
		if initRes.ProtocolVersion != "" {
			c.ProtocolVer = initRes.ProtocolVersion
		}
		c.ServerInfo = initRes.ServerInfo
		c.mu.Unlock()
	}

	if err := c.notifyRPC(ctx, "notifications/initialized", nil); err != nil {
		return fmt.Errorf("MCP notifications/initialized: %w", err)
	}
	c.initialized = true
	return nil
}

// ListTools fetches all tools advertised by the MCP server (handling cursor pagination).
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	if err := c.Initialize(ctx); err != nil {
		return nil, err
	}
	var all []Tool
	var cursor string
	for {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		} else {
			params = map[string]any{}
		}
		raw, err := c.callRPC(ctx, "tools/list", params)
		if err != nil {
			return nil, fmt.Errorf("MCP tools/list: %w", err)
		}
		var page struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("decode tools/list response: %w", err)
		}
		all = append(all, page.Tools...)
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	return all, nil
}

// CallTool invokes a named MCP tool with the given arguments map.
func (c *Client) CallTool(ctx context.Context, name string, args map[string]any) (*CallToolResult, error) {
	if err := c.Initialize(ctx); err != nil {
		return nil, err
	}
	if args == nil {
		args = map[string]any{}
	}
	raw, err := c.callRPC(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
	if err != nil {
		return nil, fmt.Errorf("MCP tools/call %s: %w", name, err)
	}
	var res CallToolResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("decode tools/call %s response: %w", name, err)
	}
	res.Raw = raw
	return &res, nil
}

// Close terminates the MCP session on the server if a session ID was assigned.
func (c *Client) Close(ctx context.Context) error {
	c.initMu.Lock()
	defer c.initMu.Unlock()
	sessionID, version := c.session()
	if sessionID == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.Endpoint, nil)
	if err != nil {
		return err
	}
	if c.Tokens != nil {
		if tok, tokErr := c.Tokens.ValidToken(ctx); tokErr == nil && tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	req.Header.Set("Mcp-Session-Id", sessionID)
	req.Header.Set("MCP-Protocol-Version", version)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	c.setSessionID("")
	c.initialized = false
	return nil
}

func (c *Client) session() (id, version string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.SessionID, c.ProtocolVer
}

func (c *Client) setSessionID(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SessionID = id
}

func (c *Client) callRPC(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextRequestID.Add(1)
	reqPayload := rpcRequest{
		JSONRPC: "2.0",
		ID:      &id,
		Method:  method,
		Params:  params,
	}
	body, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, err
	}

	resp, err := c.doPostWithAuthRetry(ctx, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.setSessionID(sid)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, c.Endpoint, strings.TrimSpace(string(errBody)))
	}

	rpcResp, err := decodeRPCResponse(resp.Header.Get("Content-Type"), resp.Body, id)
	if err != nil {
		return nil, err
	}
	if rpcResp.Error != nil {
		return nil, rpcResp.Error
	}
	return rpcResp.Result, nil
}

func (c *Client) notifyRPC(ctx context.Context, method string, params any) error {
	reqPayload := rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	body, err := json.Marshal(reqPayload)
	if err != nil {
		return err
	}
	resp, err := c.doPostWithAuthRetry(ctx, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.setSessionID(sid)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, c.Endpoint, strings.TrimSpace(string(errBody)))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

func (c *Client) doPostWithAuthRetry(ctx context.Context, body []byte) (*http.Response, error) {
	var token string
	var err error
	if c.Tokens != nil {
		token, err = c.Tokens.ValidToken(ctx)
		if err != nil {
			return nil, err
		}
	}

	resp, err := c.postOnce(ctx, body, token)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized && c.Tokens != nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		refreshed, refErr := c.Tokens.RefreshToken(ctx)
		if refErr != nil {
			return nil, fmt.Errorf("%w (%v)", ErrUnauthorized, refErr)
		}
		return c.postOnce(ctx, body, refreshed)
	}
	return resp, nil
}

func (c *Client) postOnce(ctx context.Context, body []byte, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	sessionID, version := c.session()
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	if version != "" {
		req.Header.Set("MCP-Protocol-Version", version)
	}
	return c.httpClient().Do(req)
}

func decodeRPCResponse(contentType string, body io.Reader, expectedID int64) (*rpcResponse, error) {
	ct := strings.ToLower(contentType)
	if strings.HasPrefix(ct, "text/event-stream") {
		return decodeSSEResponse(body, expectedID)
	}
	data, err := io.ReadAll(io.LimitReader(body, 16<<20))
	if err != nil {
		return nil, err
	}
	var resp rpcResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode JSON-RPC response: %w (body: %s)", err, strings.TrimSpace(string(data)))
	}
	return &resp, nil
}

func decodeSSEResponse(body io.Reader, expectedID int64) (*rpcResponse, error) {
	scanner := bufio.NewScanner(body)
	// Allow large payloads (up to 16MB per SSE line).
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)

	var dataLines []string
	var lastResp *rpcResponse
	expectedIDStr := fmt.Sprintf("%d", expectedID)

	flush := func() (*rpcResponse, bool) {
		if len(dataLines) == 0 {
			return nil, false
		}
		raw := strings.Join(dataLines, "\n")
		dataLines = nil
		var resp rpcResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			return nil, false
		}
		if len(resp.ID) > 0 && strings.Trim(string(resp.ID), `" `) == expectedIDStr {
			return &resp, true
		}
		if resp.Result != nil || resp.Error != nil {
			lastResp = &resp
		}
		return nil, false
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if matched, ok := flush(); ok {
				return matched, nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read SSE stream: %w", err)
	}
	if matched, ok := flush(); ok {
		return matched, nil
	}
	if lastResp != nil {
		return lastResp, nil
	}
	return nil, errors.New("SSE stream ended without a JSON-RPC response")
}
