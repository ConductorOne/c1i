package cmd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/spf13/cobra"
)

// stubStatusClient points newCredentialClient at srv, which answers every
// request with status. It also proves status took the fresh-mint path: the
// cached newClient seam is made to fail the test if used.
func stubStatusClient(t *testing.T, status int) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	origCred, origClient := newCredentialClient, newClient
	newCredentialClient = func(_ *cobra.Command, _, _, _ string) (*client.Client, error) {
		return client.NewForTesting(srv.URL, srv.Client(), client.WithMaxRetries(0)), nil
	}
	newClient = func(_ *cobra.Command, _ string) (*client.Client, error) {
		t.Error("auth status used the cached client instead of minting a fresh bearer")
		return nil, nil
	}
	t.Cleanup(func() { newCredentialClient, newClient = origCred, origClient })
}

func TestStatusFailsWhenTheMintedBearerIsRejected(t *testing.T) {
	p0Clear(t)
	t.Setenv("C1I_URL", p0TestBase)
	stubStatusClient(t, http.StatusUnauthorized)
	p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})

	r := runCLI(t, nil, nil, "auth", "status")
	if r.exit != exitAuth {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitAuth)
	}
	if strings.Contains(r.stdout, "Authenticated") {
		t.Errorf("stdout = %q, claims authenticated for a rejected credential", r.stdout)
	}
	if !strings.Contains(r.stderr, "API test failed") {
		t.Errorf("stderr = %q, want the API test failure", r.stderr)
	}
}

func TestStatusNamesARecordedExpiry(t *testing.T) {
	p0Clear(t)
	t.Setenv("C1I_URL", p0TestBase)
	stubStatusClient(t, http.StatusUnauthorized)
	expired := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	p0Store(t, "cid", "secret", &keychain.Meta{
		ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient, ExpiresTime: expired,
	})

	r := runCLI(t, nil, nil, "auth", "status")
	if r.exit != exitAuth {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitAuth)
	}
	if !strings.Contains(r.stderr, "credential expired at") {
		t.Errorf("stderr = %q, want the recorded expiry", r.stderr)
	}
	if strings.Contains(r.stdout, "Authenticated") {
		t.Errorf("stdout = %q, claims an expired credential authenticated", r.stdout)
	}
}

func TestStatusSucceedsOnAFreshBearer(t *testing.T) {
	p0Clear(t)
	t.Setenv("C1I_URL", p0TestBase)
	stubStatusClient(t, http.StatusOK)
	p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})

	r := runCLI(t, nil, nil, "auth", "status")
	if r.exit != 0 || r.err != nil {
		t.Fatalf("exit = %d err %v, want success", r.exit, r.err)
	}
	for _, want := range []string{"Authenticated", "Credential: personal client pc-1"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout = %q, want %q", r.stdout, want)
		}
	}
}

func TestStatusWithoutACredentialIsAnAuthError(t *testing.T) {
	p0Clear(t)
	t.Setenv("C1I_URL", p0TestBase)
	r := runCLI(t, nil, nil, "auth", "status")
	if r.exit != exitAuth {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitAuth)
	}
	if !strings.Contains(r.stderr, "not authenticated") {
		t.Errorf("stderr = %q, want the not-authenticated diagnosis", r.stderr)
	}
}
