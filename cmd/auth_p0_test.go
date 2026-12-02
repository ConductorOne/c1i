package cmd

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/spf13/cobra"
	"github.com/zalando/go-keyring"
)

const p0TestBase = "https://acme.example"

func p0Clear(t *testing.T) {
	t.Helper()
	t.Setenv("C1I_CLIENT_ID", "")
	t.Setenv("C1I_CLIENT_SECRET", "")
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
}

// stubCredentialClient points newCredentialClient at srv for tests that revoke
// or look up a personal client without a live tenant.
func stubCredentialClient(t *testing.T, srv *httptest.Server) {
	t.Helper()
	orig := newCredentialClient
	newCredentialClient = func(_ *cobra.Command, _, _, _ string) (*client.Client, error) {
		return client.NewForTesting(srv.URL, srv.Client(), globalClientOptions()...), nil
	}
	t.Cleanup(func() { newCredentialClient = orig })
}

type p0Server struct {
	srv          *httptest.Server
	mu           sync.Mutex
	seen         []string
	deletes      int
	list         string
	deleteStatus int
}

func newP0Server(t *testing.T) *p0Server {
	t.Helper()
	s := &p0Server{deleteStatus: 200, list: `{"list":[]}`}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, r.Method+" "+r.URL.EscapedPath())
		if r.Method == http.MethodDelete {
			s.deletes++
			status := s.deleteStatus
			s.mu.Unlock()
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		list := s.list
		s.mu.Unlock()
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/iam/personal_clients" {
			_, _ = w.Write([]byte(list))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func TestLogoutRevokesRecordedPersonalClient(t *testing.T) {
	p0Clear(t)
	s := newP0Server(t)
	stubCredentialClient(t, s.srv)
	t.Setenv("C1I_URL", p0TestBase)
	service := config.KeychainService(p0TestBase)
	if _, err := keychain.Store(service, "cid", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := keychain.StoreMeta(service, keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient}); err != nil {
		t.Fatal(err)
	}

	r := runCLI(t, nil, nil, "auth", "logout")
	if r.exit != 0 || r.err != nil {
		t.Fatalf("logout: exit %d err %v", r.exit, r.err)
	}
	if s.deletes != 1 {
		t.Errorf("deletes = %d, want 1 (seen %v)", s.deletes, s.seen)
	}
	if !strings.Contains(r.stdout, "Revoked the C1 personal client pc-1.") {
		t.Errorf("stdout = %q, want the revoke line", r.stdout)
	}
	if _, _, _, err := keychain.LoadStored(service); err == nil {
		t.Error("credential survived logout")
	}
	if _, err := keychain.LoadMeta(service); err == nil {
		t.Error("metadata survived logout")
	}
}

func TestLogoutReportsARejectedRevoke(t *testing.T) {
	p0Clear(t)
	s := newP0Server(t)
	s.deleteStatus = 500
	stubCredentialClient(t, s.srv)
	t.Setenv("C1I_URL", p0TestBase)
	service := config.KeychainService(p0TestBase)
	if _, err := keychain.Store(service, "cid", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := keychain.StoreMeta(service, keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient}); err != nil {
		t.Fatal(err)
	}

	r := runCLI(t, nil, nil, "auth", "logout")
	// The 500 classifies as exit 6 (C1 failed), which is the honest signal:
	// the local credential is gone but the server one may still be live.
	if r.exit != exitServer {
		t.Fatalf("exit = %d, want %d (err %v)", r.exit, exitServer, r.err)
	}
	if !strings.Contains(r.stderr+r.err.Error(), "was not revoked") {
		t.Errorf("error = %v, want a revoke failure", r.err)
	}
	if _, _, _, err := keychain.LoadStored(service); err == nil {
		t.Error("local credential was not removed after a failed revoke")
	}
}

func TestStatusShowsCredentialClassAndExpiry(t *testing.T) {
	p0Clear(t)
	srv := newMutServer(t, fixedReply(200, `{}`))
	t.Setenv("C1I_URL", p0TestBase)
	service := config.KeychainService(p0TestBase)
	if _, err := keychain.Store(service, "cid", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := keychain.StoreMeta(service, keychain.Meta{
		ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient,
		ExpiresTime: "2027-01-01T00:00:00Z", CreatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	r := runMutationCLI(t, srv.srv, 0, nil, "auth", "status")
	if r.err != nil || r.exit != 0 {
		t.Fatalf("status: exit %d err %v", r.exit, r.err)
	}
	for _, want := range []string{
		"Credential: personal client pc-1 (expires 2027-01-01T00:00:00Z)",
		"Created: 2026-01-01T00:00:00Z",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout missing %q:\n%s", want, r.stdout)
		}
	}
}

func TestRotateRevokesThePreviousClient(t *testing.T) {
	p0Clear(t)
	s := newP0Server(t)
	stubCredentialClient(t, s.srv)
	service := config.KeychainService(p0TestBase)
	if _, err := keychain.Store(service, "new-cid", "new-secret"); err != nil {
		t.Fatal(err)
	}
	if err := keychain.StoreMeta(service, keychain.Meta{ClientID: "new-cid", ID: "pc-new", Kind: keychain.MetaKindPersonalClient}); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	restoreCmdWriters(t)
	cmd := &cobra.Command{Use: "rotate"}
	cmd.SetOut(&out)
	cmd.SetContext(context.Background())
	t.Cleanup(func() { cmd.SetOut(nil) })

	err := revokePreviousCredential(cmd, p0TestBase, "old-cid", keychain.Meta{ClientID: "old-cid", ID: "pc-old", Kind: keychain.MetaKindPersonalClient}, true)
	if err != nil {
		t.Fatal(err)
	}
	if s.deletes != 1 {
		t.Errorf("deletes = %d, want 1", s.deletes)
	}
	if !strings.Contains(out.String(), "Revoked the previous C1 personal client pc-old.") {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestFindPersonalClientIDPaginates(t *testing.T) {
	p0Clear(t)
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Query().Get("page_token") == "" {
			_, _ = w.Write([]byte(`{"list":[{"id":"pc-1","clientId":"other"}],"nextPageToken":"p2"}`))
			return
		}
		_, _ = w.Write([]byte(`{"list":[{"id":"pc-2","clientId":"wanted"}],"nextPageToken":""}`))
	}))
	t.Cleanup(srv.Close)
	c := client.NewForTesting(srv.URL, srv.Client(), globalClientOptions()...)
	id, err := findPersonalClientID(context.Background(), c, "wanted")
	if err != nil {
		t.Fatal(err)
	}
	if id != "pc-2" || hits != 2 {
		t.Fatalf("id = %q hits = %d, want pc-2 and 2 pages", id, hits)
	}
}

// Guard against accidental test-only path assumptions.
func TestP0ServicePathIsSanitized(t *testing.T) {
	p, err := keychain.MetaPath("c1i/acme.example")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(p) != "c1i_acme.example.meta.json" {
		t.Errorf("meta path = %q", p)
	}
}
