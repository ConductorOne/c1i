package mcpgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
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

func TestClientReturnsTheSecond401AndBody(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"attempt-` + strconv.Itoa(int(n)) + `"}`))
	}))
	t.Cleanup(srv.Close)
	provider := func(context.Context) (string, error) { return "tok", nil }
	c := NewWithTokenProvider(srv.URL, provider, srv.Client(), transport.WithMaxRetries(0))
	err := c.Initialize(context.Background())
	if err == nil {
		t.Fatal("Initialize succeeded, want 401")
	}
	httpErr, ok := err.(*HTTPError)
	if !ok {
		t.Fatalf("error = %T %v, want *HTTPError", err, err)
	}
	if httpErr.StatusCode != http.StatusUnauthorized || !strings.Contains(httpErr.Body, "attempt-2") {
		t.Errorf("HTTPError = %+v, want the second response's body", httpErr)
	}
	if got := requests.Load(); got != 2 {
		t.Errorf("requests = %d, want 2", got)
	}
}

func TestClientPropagatesProviderError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	want := errors.New("no credential")
	c := NewWithTokenProvider(srv.URL, func(context.Context) (string, error) { return "", want }, srv.Client(), transport.WithMaxRetries(0))
	if err := c.Initialize(context.Background()); !errors.Is(err, want) {
		t.Fatalf("Initialize = %v, want the provider error", err)
	}
}

func TestClientRejectsEmptyProviderToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(srv.Close)
	c := NewWithTokenProvider(srv.URL, func(context.Context) (string, error) { return "", nil }, srv.Client(), transport.WithMaxRetries(0))
	if err := c.Initialize(context.Background()); err == nil {
		t.Fatal("Initialize succeeded with an empty token")
	}
}

func TestRefreshKeepsTheSessionHeader(t *testing.T) {
	var listCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&msg)
		if msg.Method == methodNotificationsInitialized {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if msg.Method == methodToolsList {
			if listCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if got := r.Header.Get("Mcp-Session-Id"); got != "sess-1" {
				t.Errorf("retried tools/list session = %q, want sess-1", got)
			}
		}
		w.Header().Set("Mcp-Session-Id", "sess-1")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}`))
	}))
	t.Cleanup(srv.Close)
	n := 0
	provider := func(context.Context) (string, error) {
		n++
		return "tok-" + strconv.Itoa(n), nil
	}
	c := NewWithTokenProvider(srv.URL, provider, srv.Client(), transport.WithMaxRetries(0))
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListTools(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := listCalls.Load(); got != 2 {
		t.Errorf("tools/list calls = %d, want 2", got)
	}
}
