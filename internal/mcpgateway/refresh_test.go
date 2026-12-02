package mcpgateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/ConductorOne/c1i/internal/transport"
)

func TestClientRefreshesBearerOnceOn401(t *testing.T) {
	var requests atomic.Int32
	var refreshed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"expired"}`))
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer second" {
			t.Errorf("request %d Authorization = %q, want the refreshed bearer", n, got)
		}
		var msg struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&msg)
		if msg.Method == methodNotificationsInitialized {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	t.Cleanup(srv.Close)

	provider := func(context.Context) (string, error) {
		if refreshed.Add(1) == 1 {
			return "first", nil
		}
		return "second", nil
	}
	c := NewWithTokenProvider(srv.URL, provider, srv.Client(), transport.WithMaxRetries(0))
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if got := refreshed.Load(); got != 2 {
		t.Errorf("token provider calls = %d, want 2", got)
	}
}

func TestClientDoesNotRetry401WithoutProvider(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)

	c := New(srv.URL, "static", srv.Client(), transport.WithMaxRetries(0))
	err := c.Initialize(context.Background())
	if err == nil {
		t.Fatal("Initialize succeeded, want a 401")
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("requests = %d, want 1 (no provider to refresh with)", got)
	}
}
