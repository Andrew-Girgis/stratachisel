package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

type stubTokens struct {
	token     string
	refreshed string
	calls     atomic.Int32
}

func (s *stubTokens) ValidToken(context.Context) (string, error) {
	return s.token, nil
}

func (s *stubTokens) RefreshToken(context.Context) (string, error) {
	s.calls.Add(1)
	s.token = s.refreshed
	return s.refreshed, nil
}

func TestClientJSONAndSSEAndAuthRetry(t *testing.T) {
	const sessionID = "sess-abc-123"
	tokens := &stubTokens{token: "expired-tok", refreshed: "fresh-tok"}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fresh-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodDelete {
			if r.Header.Get("Mcp-Session-Id") != sessionID {
				http.Error(w, "missing session id", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", sessionID)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"stratascratch","version":"1.0"}}}`, string(req.ID))
		case "notifications/initialized":
			if r.Header.Get("Mcp-Session-Id") != sessionID {
				http.Error(w, "missing session id", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			// Respond using SSE format to verify SSE parsing.
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"tools\":[{\"name\":\"whoami\",\"description\":\"Account info\"}]}}\n\n", string(req.ID))
		case "tools/call":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"{\"plan\":\"free\"}"}]}}`, string(req.ID))
		default:
			http.Error(w, "unknown method", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, tokens)
	client.HTTPClient = srv.Client()

	tools, err := client.ListTools(context.Background())
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if tokens.calls.Load() != 1 {
		t.Fatalf("expected 1 token refresh on 401, got %d", tokens.calls.Load())
	}
	if len(tools) != 1 || tools[0].Name != "whoami" {
		t.Fatalf("unexpected tools: %+v", tools)
	}

	res, err := client.CallTool(context.Background(), "whoami", nil)
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	if res.Text() != `{"plan":"free"}` {
		t.Fatalf("unexpected CallTool text: %q", res.Text())
	}

	if err := client.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}

// The TUI makes calls in parallel, starting with the first ones.
func TestClientConcurrentCalls(t *testing.T) {
	var handshakes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", "session")
		result := `{"content":[{"type":"text","text":"ok"}]}`
		if req.Method == "initialize" {
			handshakes.Add(1)
			result = `{"protocolVersion":"2025-03-26"}`
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, result)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if res, err := client.CallTool(context.Background(), "whoami", nil); err != nil || res.Text() != "ok" {
				t.Errorf("CallTool = %+v, %v", res, err)
			}
		})
	}
	wg.Wait()
	if n := handshakes.Load(); n != 1 {
		t.Errorf("%d handshakes, want 1", n)
	}
}
