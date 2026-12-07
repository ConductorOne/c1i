package cmd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// decoyDeleteServer answers a decoy GET with getBody and every DELETE with 200.
func decoyDeleteServer(t *testing.T, getStatus int, getBody string) (*httptest.Server, *[]string) {
	t.Helper()
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			w.WriteHeader(getStatus)
			_, _ = fmt.Fprint(w, getBody)
			return
		}
		_, _ = fmt.Fprint(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &methods
}

func TestDecoysDeleteRefusesWorkloadFederation(t *testing.T) {
	withCatalogDryRun(t, false)
	srv, methods := decoyDeleteServer(t, http.StatusOK, `{"decoy":{"id":"d1","kind":"DECOY_KIND_WORKLOAD_FEDERATION"}}`)
	_, err := runWebhookCmd(t, srv, decoysDeleteCmd, []string{"d1"}, nil)
	if code := exitCode(err); code != exitUsage {
		t.Fatalf("exit = %d (%v), want %d", code, err, exitUsage)
	}
	if err == nil || !strings.Contains(err.Error(), "service-principal trust") {
		t.Errorf("err = %v, want the trust guidance", err)
	}
	if got := *methods; len(got) != 1 || got[0] != http.MethodGet {
		t.Errorf("methods = %v, want only the read", got)
	}
}

func TestDecoysDeleteSendsTheDeleteForOtherKinds(t *testing.T) {
	withCatalogDryRun(t, false)
	srv, methods := decoyDeleteServer(t, http.StatusOK, `{"decoy":{"id":"d1","kind":"DECOY_KIND_CONNECTOR_CLIENT"}}`)
	if _, err := runWebhookCmd(t, srv, decoysDeleteCmd, []string{"d1"}, nil); err != nil {
		t.Fatalf("RunE: %v", err)
	}
	if got := *methods; len(got) != 2 || got[0] != http.MethodGet || got[1] != http.MethodDelete {
		t.Errorf("methods = %v, want GET then DELETE", got)
	}
}

func TestDecoysDeleteUnknownIDStopsAtTheRead(t *testing.T) {
	withCatalogDryRun(t, false)
	srv, methods := decoyDeleteServer(t, http.StatusNotFound, `{"code":5,"message":"not found"}`)
	_, err := runWebhookCmd(t, srv, decoysDeleteCmd, []string{"d1"}, nil)
	if code := exitCode(err); code != exitNotFound {
		t.Fatalf("exit = %d (%v), want %d", code, err, exitNotFound)
	}
	if got := *methods; len(got) != 1 || got[0] != http.MethodGet {
		t.Errorf("methods = %v, want only the read", got)
	}
}
