package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The server accepts each refresh token once, so parallel requests with an
// expired token must lead to a single refresh.
func TestConcurrentValidTokenRefreshesOnce(t *testing.T) {
	var refreshes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n := refreshes.Add(1); n > 1 || r.FormValue("refresh_token") != "refresh-0" {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"new","refresh_token":"refresh-1","expires_in":3600}`)
	}))
	defer srv.Close()

	store := &Store{Path: filepath.Join(t.TempDir(), "auth.json")}
	err := store.Save(&Credentials{
		AccessToken: "old", RefreshToken: "refresh-0", ExpiresAt: time.Now().Add(-time.Hour),
		Server: ServerMetadata{TokenEndpoint: srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if token, err := mgr.ValidToken(context.Background()); err != nil || token != "new" {
				t.Errorf("ValidToken = %q, %v", token, err)
			}
		})
	}
	wg.Wait()
	if n := refreshes.Load(); n != 1 {
		t.Errorf("refreshed %d times, want 1", n)
	}
}
