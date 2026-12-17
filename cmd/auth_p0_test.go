package cmd

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/ConductorOne/c1i/internal/login"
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

// p0Store stores a credential and (optionally) metadata, cleaning both up so
// one test cannot leak into another under a shuffled seed.
func p0Store(t *testing.T, clientID, secret string, meta *keychain.Meta) {
	t.Helper()
	for _, service := range config.KeychainServices(p0TestBase) {
		service := service
		t.Cleanup(func() {
			_, _ = keychain.Delete(service)
			// Delete can refuse while a residual keyring copy is unreachable;
			// tests must still remove the file so one seed cannot leak.
			_, _ = keychain.DeleteFile(service)
			_ = keychain.DeleteMeta(service)
		})
	}
	service := config.KeychainService(p0TestBase)
	backend, err := keychain.Store(service, clientID, secret)
	if err != nil {
		t.Fatal(err)
	}
	if meta != nil {
		m := *meta
		if m.Backend == "" {
			m.Backend = string(backend)
		}
		if err := keychain.StoreMeta(service, m); err != nil {
			t.Fatal(err)
		}
	}
}

// stubCredentialClient points newCredentialClient at srv for tests that revoke
// a personal client without a live tenant.
func stubCredentialClient(t *testing.T, srv *httptest.Server) {
	t.Helper()
	orig := newCredentialClient
	newCredentialClient = func(_ *cobra.Command, _, _, _ string) (*client.Client, error) {
		return client.NewForTesting(srv.URL, srv.Client(), globalClientOptions()...), nil
	}
	t.Cleanup(func() { newCredentialClient = orig })
}

// stubNoCredentialClient fails any attempt to build a client, so a test can
// prove a path made no request.
func stubNoCredentialClient(t *testing.T) {
	t.Helper()
	orig := newCredentialClient
	newCredentialClient = func(_ *cobra.Command, _, _, _ string) (*client.Client, error) {
		t.Error("a client was built")
		return nil, context.Canceled
	}
	t.Cleanup(func() { newCredentialClient = orig })
}

type p0Server struct {
	srv          *httptest.Server
	mu           sync.Mutex
	seen         []string
	deletes      int
	clientID     string
	deleteStatus int
}

func newP0Server(t *testing.T, clientID string) *p0Server {
	t.Helper()
	s := &p0Server{clientID: clientID, deleteStatus: 200}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, r.Method+" "+r.URL.EscapedPath())
		status := s.deleteStatus
		s.mu.Unlock()
		switch {
		case r.Method == http.MethodDelete:
			s.mu.Lock()
			s.deletes++
			s.mu.Unlock()
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/iam/personal_clients/"):
			s.mu.Lock()
			cid := s.clientID
			s.mu.Unlock()
			_, _ = w.Write([]byte(`{"client":{"id":"pc-1","clientId":"` + cid + `"}}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *p0Server) deleteCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deletes
}

func TestLogoutRevokesRecordedPersonalClient(t *testing.T) {
	p0Clear(t)
	s := newP0Server(t, "cid")
	stubCredentialClient(t, s.srv)
	t.Setenv("C1I_URL", p0TestBase)
	p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})

	r := runCLI(t, nil, nil, "auth", "logout")
	if r.exit != 0 || r.err != nil {
		t.Fatalf("logout: exit %d err %v", r.exit, r.err)
	}
	if got := s.deleteCount(); got != 1 {
		t.Errorf("deletes = %d, want 1 (seen %v)", got, s.seen)
	}
	if !strings.Contains(r.stdout, "Revoked the C1 personal client pc-1.") {
		t.Errorf("stdout = %q, want the revoke line", r.stdout)
	}
	if _, _, _, err := keychain.LoadStored(config.KeychainService(p0TestBase)); err == nil {
		t.Error("credential survived logout")
	}
	if _, err := keychain.LoadMeta(config.KeychainService(p0TestBase)); err == nil {
		t.Error("metadata survived logout")
	}
}

func TestLogoutReportsARejectedRevoke(t *testing.T) {
	p0Clear(t)
	s := newP0Server(t, "cid")
	s.deleteStatus = 500
	stubCredentialClient(t, s.srv)
	t.Setenv("C1I_URL", p0TestBase)
	p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})

	r := runCLI(t, nil, nil, "auth", "logout")
	if r.exit != exitServer {
		t.Fatalf("exit = %d, want %d (err %v)", r.exit, exitServer, r.err)
	}
	if !strings.Contains(r.stderr, "was not revoked") || !strings.Contains(r.stderr, "nothing was removed") {
		t.Errorf("stderr = %q, want a revoke failure that removed nothing", r.stderr)
	}
	// The credential and its metadata stay, so a rerun can still revoke.
	credentialAndMetaKept(t)
}

func TestLogoutSkipsProvidedCredential(t *testing.T) {
	p0Clear(t)
	stubNoCredentialClient(t)
	t.Setenv("C1I_URL", p0TestBase)
	p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", Kind: keychain.MetaKindProvided})

	r := runCLI(t, nil, nil, "auth", "logout")
	if r.exit != 0 || r.err != nil {
		t.Fatalf("logout: exit %d err %v", r.exit, r.err)
	}
	if !strings.Contains(r.stderr, "provided with --client-id") {
		t.Errorf("stderr = %q, want the provided-credential warning", r.stderr)
	}
}

func TestLogoutWarnsWithoutMetadata(t *testing.T) {
	p0Clear(t)
	stubNoCredentialClient(t)
	t.Setenv("C1I_URL", p0TestBase)
	p0Store(t, "cid", "secret", nil)

	r := runCLI(t, nil, nil, "auth", "logout")
	if r.exit != 0 || r.err != nil {
		t.Fatalf("logout: exit %d err %v", r.exit, r.err)
	}
	if !strings.Contains(r.stderr, "no recorded metadata") {
		t.Errorf("stderr = %q, want the not-revoked warning", r.stderr)
	}
}

func TestLogoutRefusesMismatchedPersonalClient(t *testing.T) {
	p0Clear(t)
	s := newP0Server(t, "other-client")
	stubCredentialClient(t, s.srv)
	t.Setenv("C1I_URL", p0TestBase)
	p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})

	r := runCLI(t, nil, nil, "auth", "logout")
	if r.exit != 0 || r.err != nil {
		t.Fatalf("logout: exit %d err %v", r.exit, r.err)
	}
	if got := s.deleteCount(); got != 0 {
		t.Errorf("deletes = %d, want 0 for a mismatched client", got)
	}
	if !strings.Contains(r.stderr, "does not match") {
		t.Errorf("stderr = %q, want the mismatch warning", r.stderr)
	}
}

func TestStatusShowsCredentialClassAndExpiry(t *testing.T) {
	p0Clear(t)
	srv := newMutServer(t, fixedReply(200, `{}`))
	t.Setenv("C1I_URL", p0TestBase)
	p0Store(t, "cid", "secret", &keychain.Meta{
		ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient,
		ExpiresTime: "2027-01-01T00:00:00Z", CreatedAt: "2026-01-01T00:00:00Z",
	})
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

func TestStatusShowsRequestedExpiryWithoutTimestamp(t *testing.T) {
	p0Clear(t)
	srv := newMutServer(t, fixedReply(200, `{}`))
	t.Setenv("C1I_URL", p0TestBase)
	p0Store(t, "cid", "secret", &keychain.Meta{
		ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient,
		RequestedExpiry: "2592000s",
	})
	r := runMutationCLI(t, srv.srv, 0, nil, "auth", "status")
	if r.err != nil || r.exit != 0 {
		t.Fatalf("status: exit %d err %v", r.exit, r.err)
	}
	if !strings.Contains(r.stdout, "expiry requested (2592000s); server returned no timestamp") {
		t.Errorf("stdout = %q, want requested-expiry wording", r.stdout)
	}
}

func TestStatusIgnoresMetadataForAnotherCredential(t *testing.T) {
	p0Clear(t)
	srv := newMutServer(t, fixedReply(200, `{}`))
	t.Setenv("C1I_URL", p0TestBase)
	p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "other", ID: "pc-1", Kind: keychain.MetaKindPersonalClient, ExpiresTime: "2020-01-01T00:00:00Z"})
	r := runMutationCLI(t, srv.srv, 0, nil, "auth", "status")
	if r.err != nil || r.exit != 0 {
		t.Fatalf("status: exit %d err %v", r.exit, r.err)
	}
	if strings.Contains(r.stdout, "Credential: personal client") || strings.Contains(r.stdout, "Credential: expired") {
		t.Errorf("status applied another credential's metadata:\n%s", r.stdout)
	}
}

func TestRememberCredentialWritesMetadata(t *testing.T) {
	p0Clear(t)
	service := config.KeychainService(p0TestBase)
	t.Cleanup(func() { _ = keychain.DeleteMeta(service) })
	cmd := &cobra.Command{Use: "test"}
	cmd.SetOut(&bytes.Buffer{})
	rememberCredential(cmd, p0TestBase, &login.Credentials{
		ID: "pc-1", ClientID: "cid", ScopedRoles: []string{"r1"}, ExpiresTime: "2027-01-01T00:00:00Z",
	}, keychain.MetaKindPersonalClient, keychain.BackendFile)
	m, err := keychain.LoadMeta(service)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "pc-1" || m.ClientID != "cid" || m.Kind != keychain.MetaKindPersonalClient || m.Backend != string(keychain.BackendFile) || m.ExpiresTime != "2027-01-01T00:00:00Z" || m.CreatedAt == "" {
		t.Fatalf("metadata = %+v", m)
	}
}

func TestInvalidRefuseFileCredentialIsUsage(t *testing.T) {
	p0Clear(t)
	t.Setenv("C1I_URL", p0TestBase)
	t.Setenv("C1I_REFUSE_FILE_CREDENTIAL", "maybe")
	r := runCLI(t, nil, nil, "auth", "login", "--client-id", "id", "--client-secret", "secret")
	if r.exit != exitUsage {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitUsage)
	}
}

func TestUsageErrorsForExpiryFlags(t *testing.T) {
	p0Clear(t)
	t.Setenv("C1I_URL", p0TestBase)
	tests := []struct {
		name string
		args []string
	}{
		{"bad expires", []string{"auth", "login", "--expires", "soon"}},
		{"zero expires", []string{"auth", "login", "--expires", "0"}},
		{"both expiry flags", []string{"auth", "login", "--expires", "30d", "--no-expiry"}},
		{"client-id with expires", []string{"auth", "login", "--client-id", "id", "--client-secret", "secret", "--expires", "30d"}},
		{"rotate dry-run", []string{"auth", "rotate", "--dry-run"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runCLI(t, nil, nil, tt.args...)
			if r.exit != exitUsage {
				t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitUsage)
			}
		})
	}
}

func TestBrowserLoginSendsExpiry(t *testing.T) {
	p0Clear(t)
	freshContext(t)
	tenant := &stubTenant{t: t}
	r := runLoginWithExpiry(t, tenant, loginScope{}, "", false, nil, "2592000s")
	if r.err != nil {
		t.Fatalf("login: %v", r.err)
	}
	if len(tenant.created) == 0 {
		t.Fatal("no personal client was created")
	}
	last := tenant.created[len(tenant.created)-1]
	if last["displayName"] == helperDisplayName {
		t.Fatal("last created credential is the helper")
	}
	if got := last["expires"]; got != "2592000s" {
		t.Errorf("expires = %v, want 2592000s", got)
	}
	if !strings.Contains(r.out, "Credential expires: 2027-01-01T00:00:00Z.") {
		t.Errorf("output = %q, want the issued expiry callout", r.out)
	}
}

func TestBrowserLoginReportsNoExpiry(t *testing.T) {
	p0Clear(t)
	freshContext(t)
	tenant := &stubTenant{t: t}
	r := runLogin(t, tenant, loginScope{}, "", false, nil)
	if r.err != nil {
		t.Fatalf("login: %v", r.err)
	}
	if !strings.Contains(r.out, "Credential does not expire.") {
		t.Errorf("output = %q, want the non-expiring callout", r.out)
	}
}

func TestProvidedLoginWarnsAboutAnOrphanedClient(t *testing.T) {
	p0Clear(t)
	s := newP0Server(t, "new-id")
	stubCredentialClient(t, s.srv)
	t.Setenv("C1I_URL", p0TestBase)
	p0Store(t, "old-cid", "old-secret", &keychain.Meta{ClientID: "old-cid", ID: "pc-old", Kind: keychain.MetaKindPersonalClient})

	var errOut bytes.Buffer
	restoreCmdWriters(t)
	authLoginCmd.SetOut(io.Discard)
	authLoginCmd.SetErr(&errOut)
	authLoginCmd.SetContext(context.Background())
	t.Cleanup(func() { authLoginCmd.SetOut(nil); authLoginCmd.SetErr(nil) })

	if err := loginWithCredentials(authLoginCmd, p0TestBase, "new-id", "new-secret"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut.String(), "still active") {
		t.Errorf("stderr = %q, want a warning about the orphaned credential", errOut.String())
	}
}

func TestProvidedLoginKeepsOwnershipForTheSameClient(t *testing.T) {
	p0Clear(t)
	s := newP0Server(t, "cid")
	stubCredentialClient(t, s.srv)
	t.Setenv("C1I_URL", p0TestBase)
	p0Store(t, "cid", "old-secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})

	restoreCmdWriters(t)
	authLoginCmd.SetOut(io.Discard)
	authLoginCmd.SetErr(io.Discard)
	authLoginCmd.SetContext(context.Background())
	t.Cleanup(func() { authLoginCmd.SetOut(nil); authLoginCmd.SetErr(nil) })

	if err := loginWithCredentials(authLoginCmd, p0TestBase, "cid", "new-secret"); err != nil {
		t.Fatal(err)
	}
	m, err := keychain.LoadMeta(config.KeychainService(p0TestBase))
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != keychain.MetaKindPersonalClient || m.ID != "pc-1" {
		t.Fatalf("metadata = %+v, want the original ownership preserved", m)
	}
}

func TestLoginRefusesBeforeTheDeviceFlow(t *testing.T) {
	p0Clear(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	t.Cleanup(keyring.MockInit)
	t.Setenv("C1I_REFUSE_FILE_CREDENTIAL", "1")
	t.Setenv("C1I_URL", p0TestBase)
	r := runCLI(t, nil, nil, "auth", "login", "--client-id", "id", "--client-secret", "secret")
	if r.exit != exitError {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitError)
	}
	if !strings.Contains(r.stderr, "refusing to start a login") {
		t.Errorf("stderr = %q, want the preflight refusal", r.stderr)
	}
}

func TestLookupPersonalClientReportsASoftDelete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"client":{"id":"pc-1","clientId":"cid","deletedAt":"2026-01-01T00:00:00Z"}}`))
	}))
	t.Cleanup(srv.Close)
	c := client.NewForTesting(srv.URL, srv.Client(), globalClientOptions()...)
	state, matches, err := lookupPersonalClient(context.Background(), c, "pc-1", "cid")
	if err != nil {
		t.Fatal(err)
	}
	if state != clientDeleted || matches {
		t.Fatalf("state=%v matches=%v, want a soft-deleted client reported as deleted", state, matches)
	}
}

func TestIsRevokedAtRejectsZeroAndMalformed(t *testing.T) {
	tests := []struct {
		raw  string
		want bool
	}{
		{`null`, false},
		{`""`, false},
		{`"1970-01-01T00:00:00Z"`, false},
		{`"yesterday"`, false},
		{`"2026-12-02T23:56:05.397967592Z"`, true},
	}
	for _, tt := range tests {
		if got := isRevokedAt([]byte(tt.raw)); got != tt.want {
			t.Errorf("isRevokedAt(%s) = %v, want %v", tt.raw, got, tt.want)
		}
	}
}

func TestRotateSkipReason(t *testing.T) {
	personal := storedIdentity{clientID: "cid", hasMeta: true, meta: keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient}}
	tests := []struct {
		name string
		id   storedIdentity
		have bool
		want string
	}{
		{"none", storedIdentity{}, false, "is not stored"},
		{"no metadata", storedIdentity{clientID: "cid"}, true, "has no recorded metadata"},
		{"provided", storedIdentity{clientID: "cid", hasMeta: true, meta: keychain.Meta{ClientID: "cid", Kind: keychain.MetaKindProvided}}, true, "was provided with --client-id"},
		{"mismatch", storedIdentity{clientID: "cid", hasMeta: true, meta: keychain.Meta{ClientID: "other", ID: "pc-1", Kind: keychain.MetaKindPersonalClient}}, true, "has metadata that does not match it"},
		{"personal", personal, true, ""},
	}
	for _, tt := range tests {
		if got := rotateSkipReason(tt.id, tt.have); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}
