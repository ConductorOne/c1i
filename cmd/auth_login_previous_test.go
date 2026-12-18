package cmd

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/spf13/cobra"
	"github.com/zalando/go-keyring"
)

func seedPrevious(t *testing.T, clientID string, meta *keychain.Meta) func(string) {
	return func(baseURL string) {
		service := config.KeychainService(baseURL)
		backend, err := keychain.Store(service, clientID, "old-sec")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = keychain.Delete(service)
			_, _ = keychain.DeleteFile(service)
			_ = keychain.DeleteMeta(service)
		})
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
}

var oldPersonal = &keychain.Meta{ClientID: "old-1@tenant/pcc", ID: "pc-old", Kind: keychain.MetaKindPersonalClient}

func TestLoginRevokesThePreviousPersonalClient(t *testing.T) {
	freshContext(t)
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	r := runLogin(t, tenant, loginScope{}, "", false, seedPrevious(t, "old-1@tenant/pcc", oldPersonal))
	if r.err != nil || r.leftover != nil {
		t.Fatalf("login: err %v leftover %v", r.err, r.leftover)
	}
	if !hasEvent(tenant.events, "delete pc-old ") {
		t.Errorf("events = %v, want the previous client deleted", tenant.events)
	}
	if !strings.Contains(r.out, "Revoked the previous C1 personal client pc-old.") {
		t.Errorf("output = %q, want the revoke line", r.out)
	}
	if strings.Contains(r.out, "still active") {
		t.Errorf("output = %q, still says the previous credential is active", r.out)
	}
	if got := storedFor(r.baseURL); got != "pc-1@tenant/pcc" {
		t.Errorf("stored = %q, want the new credential", got)
	}
}

func TestLoginKeepPreviousLeavesThePreviousClient(t *testing.T) {
	freshContext(t)
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	r := runLoginOpts(t, tenant, loginScope{}, "", false, seedPrevious(t, "old-1@tenant/pcc", oldPersonal), "", true)
	if r.err != nil {
		t.Fatalf("login: %v", r.err)
	}
	if hasEvent(tenant.events, "delete pc-old ") {
		t.Errorf("events = %v, --keep-previous still revoked", tenant.events)
	}
	if !strings.Contains(r.out, "is still active") {
		t.Errorf("output = %q, want the still-active note", r.out)
	}
}

func TestLoginWarnsWhenThePreviousRevokeFails(t *testing.T) {
	freshContext(t)
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}, failDelete: map[string]bool{"pc-old": true}}
	r := runLogin(t, tenant, loginScope{}, "", false, seedPrevious(t, "old-1@tenant/pcc", oldPersonal))
	if r.err != nil || r.leftover != nil {
		t.Fatalf("login: err %v leftover %v, want success", r.err, r.leftover)
	}
	if !strings.Contains(r.errOut, "old-1@tenant/pcc") || !strings.Contains(r.errOut, "not revoked") {
		t.Errorf("stderr = %q, want a warning naming the previous client", r.errOut)
	}
	if got := storedFor(r.baseURL); got != "pc-1@tenant/pcc" {
		t.Errorf("stored = %q, want the new credential", got)
	}
}

func TestLoginNeverRevokesAProvidedPrevious(t *testing.T) {
	freshContext(t)
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	provided := &keychain.Meta{ClientID: "old-1@tenant/pcc", Kind: keychain.MetaKindProvided}
	r := runLogin(t, tenant, loginScope{}, "", false, seedPrevious(t, "old-1@tenant/pcc", provided))
	if r.err != nil {
		t.Fatalf("login: %v", r.err)
	}
	if hasEvent(tenant.events, "delete pc-old ") {
		t.Errorf("events = %v, a provided credential was revoked", tenant.events)
	}
	if !strings.Contains(r.out, "is still active") {
		t.Errorf("output = %q, want the still-active note", r.out)
	}
}

func TestLoginEscapesThePreviousClientID(t *testing.T) {
	freshContext(t)
	r := runLogin(t, &stubTenant{t: t}, loginScope{}, "", false, seedPrevious(t, "old\x1b[2J@tenant/pcc", nil))
	if r.err != nil {
		t.Fatalf("login: %v", r.err)
	}
	if strings.ContainsRune(r.out, 0x1b) || !strings.Contains(r.out, "old[2J@tenant/pcc") {
		t.Errorf("output = %q, want the previous id without control characters", r.out)
	}
}

func hasEvent(events []string, prefix string) bool {
	for _, e := range events {
		if strings.HasPrefix(e, prefix) {
			return true
		}
	}
	return false
}

// A previous client the approving user cannot see (already deleted, or a
// different user approved) was not revoked, so login must not say it was.
func TestLoginWarnsWhenThePreviousClientIsNotFound(t *testing.T) {
	freshContext(t)
	tenant := &stubTenant{t: t}
	r := runLogin(t, tenant, loginScope{}, "", false, seedPrevious(t, "old-1@tenant/pcc", oldPersonal))
	if r.err != nil || r.leftover != nil {
		t.Fatalf("login: err %v leftover %v", r.err, r.leftover)
	}
	if strings.Contains(r.out, "Revoked") {
		t.Errorf("output = %q, claims a revoke", r.out)
	}
	if !strings.Contains(r.errOut, "pc-old was not found as the approving user") || !strings.Contains(r.errOut, "different user") {
		t.Errorf("stderr = %q, want the not-found warning", r.errOut)
	}
}

func TestLoginNotesAnAlreadyDeletedPreviousClient(t *testing.T) {
	freshContext(t)
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}, deleted: map[string]bool{"pc-old": true}}
	r := runLogin(t, tenant, loginScope{}, "", false, seedPrevious(t, "old-1@tenant/pcc", oldPersonal))
	if r.err != nil {
		t.Fatalf("login: %v", r.err)
	}
	if strings.Contains(r.out, "Revoked") || strings.Contains(r.errOut, "different user") {
		t.Errorf("out = %q err = %q, want neither a revoke nor the different-user warning", r.out, r.errOut)
	}
	if !strings.Contains(r.out+r.errOut, "already revoked") {
		t.Errorf("out = %q err = %q, want an already-revoked note", r.out, r.errOut)
	}
}

// An env credential that is the previous client keeps working only if login
// leaves that client alone.
func TestLoginKeepsThePreviousClientTheEnvUses(t *testing.T) {
	freshContext(t)
	t.Setenv("C1I_CLIENT_ID", "old-1@tenant/pcc")
	t.Setenv("C1I_CLIENT_SECRET", "old-sec")
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	r := runLogin(t, tenant, loginScope{}, "", false, seedPrevious(t, "old-1@tenant/pcc", oldPersonal))
	if r.err != nil {
		t.Fatalf("login: %v", r.err)
	}
	if hasEvent(tenant.events, "delete pc-old ") {
		t.Errorf("events = %v, revoked the client C1I_CLIENT_ID uses", tenant.events)
	}
	if !strings.Contains(r.out, "C1I_CLIENT_ID") {
		t.Errorf("output = %q, want a note about the env credential", r.out)
	}
}

// runRotate runs `auth rotate` against tenant with the stored previous
// credential seed writes.
func runRotate(t *testing.T, tenant *stubTenant, seed func(string), env ...string) (mutResult, string) {
	t.Helper()
	return runRotateTo(t, nil, tenant, seed, env...)
}

// runRotateTo is runRotate with stdout sent to out when it is non-nil.
func runRotateTo(t *testing.T, out io.Writer, tenant *stubTenant, seed func(string), env ...string) (mutResult, string) {
	t.Helper()
	p0Clear(t)
	for i := 0; i+1 < len(env); i += 2 {
		t.Setenv(env[i], env[i+1])
	}
	// c1i requires https; trust the stub for the device flow's default transport.
	srv := httptest.NewTLSServer(tenant)
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	dt := http.DefaultTransport.(*http.Transport)
	origTLS := dt.TLSClientConfig
	dt.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	t.Cleanup(func() { dt.TLSClientConfig = origTLS })
	seed(srv.URL)
	t.Cleanup(func() { _, _ = keychain.Delete(config.KeychainService(srv.URL)) })
	origCred, origOpen, origTTY := newCredentialClient, openBrowser, isTerminal
	newCredentialClient = func(_ *cobra.Command, _, clientID, _ string) (*client.Client, error) {
		id, _, _ := strings.Cut(clientID, "@")
		if tenant.clientFails[id] {
			return nil, errors.New("invalid client secret")
		}
		hc := &http.Client{Transport: credentialTransport{id: id, base: srv.Client().Transport}}
		return client.NewForTesting(srv.URL, hc, client.WithMaxRetries(0)), nil
	}
	openBrowser = func(string) error { return nil }
	isTerminal = func() bool { return false }
	t.Cleanup(func() { newCredentialClient, openBrowser, isTerminal = origCred, origOpen, origTTY })
	t.Setenv("C1I_URL", srv.URL)
	return runCLI(t, nil, out, "auth", "rotate"), srv.URL
}

func TestRotateRevokesThePreviousPersonalClient(t *testing.T) {
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	r, _ := runRotate(t, tenant, seedPrevious(t, "old-1@tenant/pcc", oldPersonal))
	if r.exit != 0 {
		t.Fatalf("rotate: exit %d err %v", r.exit, r.err)
	}
	if !hasEvent(tenant.events, "delete pc-old ") || !strings.Contains(r.stdout, "Revoked the previous C1 personal client pc-old.") {
		t.Errorf("events = %v stdout = %q, want the previous client revoked", tenant.events, r.stdout)
	}
}

// A 404 may mean another account approved the rotation, leaving the old
// client live, so rotate fails rather than report success.
func TestRotateFailsWhenThePreviousClientIsNotFound(t *testing.T) {
	tenant := &stubTenant{t: t}
	r, baseURL := runRotate(t, tenant, seedPrevious(t, "old-1@tenant/pcc", oldPersonal))
	if r.exit != exitError {
		t.Fatalf("rotate: exit %d (err %v), want %d", r.exit, r.err, exitError)
	}
	if strings.Contains(r.stdout, "Revoked") {
		t.Errorf("stdout = %q, claims a revoke", r.stdout)
	}
	if !strings.Contains(r.stderr, "pc-old was not found as the approving user") || !strings.Contains(r.stderr, "different user") {
		t.Errorf("stderr = %q, want the not-found guidance", r.stderr)
	}
	if got := storedFor(baseURL); got != "pc-1@tenant/pcc" {
		t.Errorf("stored = %q, want the new credential kept", got)
	}
}

func TestRotateNotesAnAlreadyDeletedPreviousClient(t *testing.T) {
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}, deleted: map[string]bool{"pc-old": true}}
	r, _ := runRotate(t, tenant, seedPrevious(t, "old-1@tenant/pcc", oldPersonal))
	if r.exit != 0 {
		t.Fatalf("rotate: exit %d err %v", r.exit, r.err)
	}
	if hasEvent(tenant.events, "delete pc-old ") || strings.Contains(r.stdout, "Revoked") {
		t.Errorf("events = %v stdout = %q, want no revoke", tenant.events, r.stdout)
	}
	if !strings.Contains(r.stdout+r.stderr, "already revoked") {
		t.Errorf("output = %q %q, want an already-revoked note", r.stdout, r.stderr)
	}
}

func TestRotateKeepsThePreviousClientTheEnvUses(t *testing.T) {
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	r, baseURL := runRotate(t, tenant, seedPrevious(t, "old-1@tenant/pcc", oldPersonal), "C1I_CLIENT_ID", "old-1@tenant/pcc", "C1I_CLIENT_SECRET", "old-sec")
	if r.exit != 0 {
		t.Fatalf("rotate: exit %d err %v", r.exit, r.err)
	}
	if hasEvent(tenant.events, "delete pc-old ") {
		t.Errorf("events = %v, revoked the client C1I_CLIENT_ID uses", tenant.events)
	}
	if !strings.Contains(r.stdout, "C1I_CLIENT_ID is the previous credential") {
		t.Errorf("stdout = %q, want a note about the env credential", r.stdout)
	}
	if got := storedFor(baseURL); got != "pc-1@tenant/pcc" {
		t.Errorf("stored = %q, want the new credential", got)
	}
}

// breakKeyringAtFinalCheck makes the keyring unavailable after the previous
// credential is read from it, just before the new one is stored.
func breakKeyringAtFinalCheck(t *testing.T, tenant *stubTenant) {
	t.Cleanup(keyring.MockInit)
	tenant.onFinalCheck = func() { keyring.MockInitWithError(keyring.ErrUnsupportedPlatform) }
}

// refusedOverKeyring checks a login or rotate whose previous credential is in
// a keyring that failed before the new one was stored: a file copy would be
// shadowed by the keyring copy, so the new client is deleted and the previous
// one, its metadata and the file store are left as they were.
func refusedOverKeyring(t *testing.T, tenant *stubTenant, baseURL, stderr string) {
	t.Helper()
	if !hasEvent(tenant.events, "delete pc-1 ") || hasEvent(tenant.events, "delete pc-old ") {
		t.Errorf("events = %v, want the new client deleted and the previous one kept", tenant.events)
	}
	service := config.KeychainService(baseURL)
	if m, err := keychain.LoadMeta(service); err != nil || m.ClientID != "old-1@tenant/pcc" || m.ID != "pc-old" {
		t.Errorf("meta = %+v (%v), want the previous credential's", m, err)
	}
	if path, _ := keychain.FilePath(service); fileExists(path) {
		t.Errorf("a file credential was written at %s", path)
	}
	if !strings.Contains(stderr, "retry when the keyring is available") {
		t.Errorf("stderr = %q, want the keyring guidance", stderr)
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestLoginRefusesAFileCopyOverAKeyringCredential(t *testing.T) {
	freshContext(t)
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	breakKeyringAtFinalCheck(t, tenant)
	r := runLogin(t, tenant, loginScope{}, "", false, seedPrevious(t, "old-1@tenant/pcc", oldPersonal))
	if r.err == nil {
		t.Fatalf("login succeeded; stdout %q", r.out)
	}
	refusedOverKeyring(t, tenant, r.baseURL, r.err.Error())
}

func TestRotateRefusesAFileCopyOverAKeyringCredential(t *testing.T) {
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	breakKeyringAtFinalCheck(t, tenant)
	r, baseURL := runRotate(t, tenant, seedPrevious(t, "old-1@tenant/pcc", oldPersonal))
	if r.exit == 0 {
		t.Fatalf("rotate succeeded; stdout %q", r.stdout)
	}
	refusedOverKeyring(t, tenant, baseURL, r.stderr)
}

// On a host with no keyring (headless Linux, CI) the previous credential was
// never in the keyring, so nothing can shadow the new one: revoke as usual.
func noKeyring(t *testing.T) {
	t.Cleanup(keyring.MockInit)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
}

func TestLoginRevokesThePreviousClientWithoutAKeyring(t *testing.T) {
	freshContext(t)
	noKeyring(t)
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	r := runLogin(t, tenant, loginScope{}, "", false, seedPrevious(t, "old-1@tenant/pcc", oldPersonal))
	if r.err != nil || r.leftover != nil {
		t.Fatalf("login: err %v leftover %v", r.err, r.leftover)
	}
	if !hasEvent(tenant.events, "delete pc-old ") || strings.Contains(r.errOut, "keyring copy") {
		t.Errorf("events = %v stderr = %q, want the previous client revoked", tenant.events, r.errOut)
	}
}

func TestRotateRevokesThePreviousClientWithoutAKeyring(t *testing.T) {
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	seed := seedPrevious(t, "old-1@tenant/pcc", oldPersonal)
	// runRotate resets the keyring mock, so break it inside the seed.
	r, _ := runRotate(t, tenant, func(baseURL string) { noKeyring(t); seed(baseURL) })
	if r.exit != 0 {
		t.Fatalf("rotate: exit %d err %v", r.exit, r.err)
	}
	if !hasEvent(tenant.events, "delete pc-old ") || strings.Contains(r.stderr, "keyring copy") {
		t.Errorf("events = %v stderr = %q, want the previous client revoked", tenant.events, r.stderr)
	}
}

// A keyring that is unavailable before login starts must not be mistaken for
// "no previous credential": login falls back to the file store and revokes the
// recorded client by id, so the old credential does not stay active.
func TestRotateReplacesAKeyringCredentialItCannotRead(t *testing.T) {
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	seed := seedPrevious(t, "old-1@tenant/pcc", oldPersonal)
	r, _ := runRotate(t, tenant, func(baseURL string) {
		seed(baseURL)
		keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
		t.Cleanup(keyring.MockInit)
	})
	if r.exit != 0 || r.err != nil {
		t.Fatalf("rotate: exit %d err %v stderr %q", r.exit, r.err, r.stderr)
	}
	if !hasEvent(tenant.events, "delete pc-old ") {
		t.Errorf("events = %v, want the unreadable previous client revoked by id", tenant.events)
	}
	if strings.Contains(r.stderr, "keyring copy") {
		t.Errorf("stderr = %q, want no shadow warning", r.stderr)
	}
}

func TestLoginReplacesAKeyringCredentialItCannotRead(t *testing.T) {
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	seed := seedPrevious(t, "old-1@tenant/pcc", oldPersonal)
	r := runLogin(t, tenant, loginScope{}, "", false, func(baseURL string) {
		seed(baseURL)
		keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
		t.Cleanup(keyring.MockInit)
	})
	if r.err != nil {
		t.Fatalf("login failed: %v", r.err)
	}
	if !hasEvent(tenant.events, "delete pc-old ") {
		t.Errorf("events = %v, want the unreadable previous client revoked by id", tenant.events)
	}
	if r.err != nil && strings.Contains(r.err.Error(), "keyring copy") {
		t.Errorf("err = %v, want no shadow refusal", r.err)
	}
}

// The --client-id path also falls back to the file store. It cannot revoke the
// previous client, so it warns and leaves the new credential usable.
func TestLoginWithCredentialsFallsBackFromAKeyringCredentialItCannotRead(t *testing.T) {
	p0Clear(t)
	t.Setenv("C1I_URL", p0TestBase)
	p0Store(t, "old-id", "old-sec", &keychain.Meta{ClientID: "old-id", ID: "pc-old", Kind: keychain.MetaKindPersonalClient})
	srv := newP0Server(t, "old-id")
	stubCredentialClient(t, srv.srv)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	t.Cleanup(keyring.MockInit)

	r := runCLI(t, nil, nil, "auth", "login", "--client-id", "new-id", "--client-secret", "new-sec")
	if r.exit != 0 || r.err != nil {
		t.Fatalf("login: exit %d err %v stderr %q", r.exit, r.err, r.stderr)
	}
	if !strings.Contains(r.stderr, "still active") {
		t.Errorf("stderr = %q, want the previous-client warning", r.stderr)
	}
	path, err := keychain.FilePath(config.KeychainService(p0TestBase))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("file credential missing at %s: %v", path, err)
	}
	m, err := keychain.LoadMeta(config.KeychainService(p0TestBase))
	if err != nil || m.Backend != string(keychain.BackendFile) || m.ClientID != "new-id" || !m.KeyringResidual {
		t.Errorf("meta = %+v (%v), want a file-backed new-id record with the keyring residual", m, err)
	}
}

// File-backed metadata with no file credential must not lock a headless host
// out of login: no keyring copy can exist to shadow the new credential.
func TestFirstStoredIdentityIgnoresFileMetadataWhenTheFileIsGone(t *testing.T) {
	p0Clear(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	t.Cleanup(keyring.MockInit)
	p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})
	service := config.KeychainService(p0TestBase)
	path, err := keychain.FilePath(service)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := firstStoredIdentity(p0TestBase); ok || !errors.Is(err, keychain.ErrKeyringUnavailable) {
		t.Fatalf("firstStoredIdentity = ok %v err %v, want an unknown keyring credential", ok, err)
	}
}

// A same-client-id re-login must record the backend it actually used. Restoring
// the pre-login snapshot leaves every later command reading the other store.
func TestLoginWithCredentialsSameClientTracksTheNewBackend(t *testing.T) {
	for _, tc := range []struct {
		name         string
		startKeyring bool
		runKeyring   bool
		want         keychain.Backend
	}{
		{name: "keyring to file", startKeyring: true, runKeyring: false, want: keychain.BackendFile},
		{name: "file to keyring", startKeyring: false, runKeyring: true, want: keychain.BackendKeyring},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p0Clear(t)
			t.Setenv("C1I_URL", p0TestBase)
			if tc.startKeyring {
				keyring.MockInit()
			} else {
				keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
			}
			t.Cleanup(keyring.MockInit)
			p0Store(t, "same-id", "old-sec", &keychain.Meta{ClientID: "same-id", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})
			srv := newP0Server(t, "same-id")
			stubCredentialClient(t, srv.srv)
			if tc.runKeyring {
				keyring.MockInit()
			} else {
				keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
			}
			r := runCLI(t, nil, nil, "auth", "login", "--client-id", "same-id", "--client-secret", "new-sec")
			if r.exit != 0 || r.err != nil {
				t.Fatalf("login: exit %d err %v stderr %q", r.exit, r.err, r.stderr)
			}
			service := config.KeychainService(p0TestBase)
			m, err := keychain.LoadMeta(service)
			if err != nil || m.Backend != string(tc.want) {
				t.Fatalf("meta = %+v (%v), want backend %s", m, err, tc.want)
			}
			if tc.want == keychain.BackendFile && !m.KeyringResidual {
				t.Errorf("meta = %+v, want the keyring residual preserved", m)
			}
			id, _, backend, err := keychain.LoadStored(service)
			if err != nil || id != "same-id" || backend != tc.want {
				t.Fatalf("LoadStored = %q/%s (%v), want same-id/%s", id, backend, err, tc.want)
			}
		})
	}
}

// Logout must not treat a secret-less unreadable-keyring identity as revoked:
// it keeps the metadata and exits non-zero so a rerun can revoke it.
func TestLogoutKeepsMetadataWhenTheKeyringIsUnreadable(t *testing.T) {
	p0Clear(t)
	t.Setenv("C1I_URL", p0TestBase)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	r := runCLI(t, nil, nil, "auth", "logout")
	if r.exit == 0 || r.err == nil {
		t.Fatalf("logout exit %d err %v; want a failure", r.exit, r.err)
	}
	if !strings.Contains(r.stderr, "keyring") {
		t.Errorf("stderr = %q, want the keyring cause", r.stderr)
	}
	if _, err := keychain.LoadMeta(config.KeychainService(p0TestBase)); err != nil {
		t.Errorf("metadata was removed: %v", err)
	}
}

// Rotate must not silently skip a previous credential it cannot read: doing so
// would leave that live client active and still claim a clean rotation.
func TestRotateFailsWhenThePreviousCredentialCannotBeRead(t *testing.T) {
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	seed := seedPrevious(t, "old-1@tenant/pcc", oldPersonal)
	r, baseURL := runRotate(t, tenant, func(baseURL string) {
		noKeyring(t)
		seed(baseURL)
		path, err := keychain.FilePath(config.KeychainService(baseURL))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	})
	if r.exit == 0 || r.err == nil {
		t.Fatalf("rotate exit %d err %v; want a read failure", r.exit, r.err)
	}
	if len(tenant.events) != 0 {
		t.Errorf("events = %v, want no new client before the previous one is readable", tenant.events)
	}
	if !strings.Contains(r.stderr, "reading the previous credential") {
		t.Errorf("stderr = %q, want the read-failure cause", r.stderr)
	}
	_ = baseURL
}

// After a file fallback, logout must not erase the metadata while the old
// keyring copy is still unreachable: the residual marker makes it refuse.
func TestLogoutRefusesAfterFileFallbackWithResidualKeyring(t *testing.T) {
	p0Clear(t)
	t.Setenv("C1I_URL", p0TestBase)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	p0Store(t, "old-id", "old-sec", &keychain.Meta{ClientID: "old-id", ID: "pc-old", Kind: keychain.MetaKindPersonalClient})
	srv := newP0Server(t, "old-id")
	stubCredentialClient(t, srv.srv)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)

	r := runCLI(t, nil, nil, "auth", "login", "--client-id", "new-id", "--client-secret", "new-sec")
	if r.exit != 0 || r.err != nil {
		t.Fatalf("login: exit %d err %v stderr %q", r.exit, r.err, r.stderr)
	}
	r = runCLI(t, nil, nil, "auth", "logout")
	if r.exit == 0 || r.err == nil {
		t.Fatalf("logout exit %d err %v; want a refusal with a residual keyring copy", r.exit, r.err)
	}
	if !strings.Contains(r.stderr, "keyring") {
		t.Errorf("stderr = %q, want the keyring cause", r.stderr)
	}
	if _, err := keychain.LoadMeta(config.KeychainService(p0TestBase)); err != nil {
		t.Errorf("metadata removed: %v", err)
	}
	if _, err := os.Stat(mustFilePath(t)); err != nil {
		t.Errorf("file credential removed: %v", err)
	}
}

func mustFilePath(t *testing.T) string {
	t.Helper()
	path, err := keychain.FilePath(config.KeychainService(p0TestBase))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// Legacy metadata (no backend field) with a recorded client is still an
// unreachable keyring credential; rotate must revoke it by id.
func TestRotateRevokesLegacyMetadataWithoutABackend(t *testing.T) {
	tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
	seed := seedPrevious(t, "old-1@tenant/pcc", oldPersonal)
	r, _ := runRotate(t, tenant, func(baseURL string) {
		seed(baseURL)
		service := config.KeychainService(baseURL)
		m, err := keychain.LoadMeta(service)
		if err != nil {
			t.Fatal(err)
		}
		m.Backend = ""
		if err := keychain.StoreMeta(service, m); err != nil {
			t.Fatal(err)
		}
		keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
		t.Cleanup(keyring.MockInit)
	})
	if r.exit != 0 || r.err != nil {
		t.Fatalf("rotate: exit %d err %v stderr %q", r.exit, r.err, r.stderr)
	}
	if !hasEvent(tenant.events, "delete pc-old ") {
		t.Errorf("events = %v, want the legacy previous client revoked by id", tenant.events)
	}
}

// An unreadable provided credential has no personal client to revoke; logout
// must fail with the keyring cause, not an empty client-id message.
func TestLogoutUnreadableProvidedCredentialMessage(t *testing.T) {
	p0Clear(t)
	t.Setenv("C1I_URL", p0TestBase)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	p0Store(t, "provided-id", "secret", &keychain.Meta{ClientID: "provided-id", Kind: keychain.MetaKindProvided})
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	r := runCLI(t, nil, nil, "auth", "logout")
	if r.exit == 0 || r.err == nil {
		t.Fatalf("logout exit %d err %v; want a refusal", r.exit, r.err)
	}
	if strings.Contains(r.stderr, "personal client  ") || strings.Contains(r.stderr, "revoke client  ") {
		t.Errorf("stderr = %q, want no empty personal-client id", r.stderr)
	}
	if !strings.Contains(r.stderr, "keyring") {
		t.Errorf("stderr = %q, want the keyring cause", r.stderr)
	}
}

// A metadata-less credential from 0.12 can be in an unreachable keyring. Rotate
// must not claim there was nothing to revoke.
func TestRotateWarnsWhenAKeyringCredentialMayBeHidden(t *testing.T) {
	tenant := &stubTenant{t: t}
	r, _ := runRotate(t, tenant, func(string) { noKeyring(t) })
	if r.exit != 0 || r.err != nil {
		t.Fatalf("rotate: exit %d err %v stderr %q", r.exit, r.err, r.stderr)
	}
	if !strings.Contains(r.stderr, "older keyring credential may still be active") {
		t.Errorf("stderr = %q, want the unknown-previous warning", r.stderr)
	}
	if strings.Contains(r.stdout, "No previous credential was stored") {
		t.Errorf("stdout = %q, want no false clean-rotation claim", r.stdout)
	}
}

func TestLoginWarnsWhenAKeyringCredentialMayBeHidden(t *testing.T) {
	tenant := &stubTenant{t: t}
	r := runLogin(t, tenant, loginScope{}, "", false, func(string) { noKeyring(t) })
	if r.err != nil {
		t.Fatalf("login: %v", r.err)
	}
	if !strings.Contains(r.errOut, "could not rule out an older keyring credential") {
		t.Errorf("stderr = %q, want the unknown-previous warning", r.errOut)
	}
}

// stdoutFailures are the write failures every auth stdout check must survive:
// a full disk and a reader that closed the pipe.
var stdoutFailures = []error{errStdoutFull, syscall.EPIPE}

// A failed prompt write creates no credential and fails the login.
func TestLoginPromptWriteFailureCreatesNoCredential(t *testing.T) {
	for _, werr := range stdoutFailures {
		t.Run(werr.Error(), func(t *testing.T) {
			freshContext(t)
			tenant := &stubTenant{t: t}
			r := runLoginTo(t, &failAfterWriter{err: werr}, tenant, loginScope{}, "", false, nil, "", false)
			tenant.mu.Lock()
			created := len(tenant.created)
			tenant.mu.Unlock()
			if created != 0 {
				t.Errorf("%d credential(s) created, want 0", created)
			}
			if got := runExitCode(authLoginCmd, r.err); got != exitError {
				t.Errorf("exit = %d (err %v), want %d", got, r.err, exitError)
			}
		})
	}
}

// The same for rotate, with and without an env credential (whose note rotate
// writes before the prompt): the previous credential stays stored.
func TestRotatePromptWriteFailureCreatesNoCredential(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  []string
	}{
		{"no-env", nil},
		{"env-set", []string{"C1I_CLIENT_ID", "old-1@tenant/pcc", "C1I_CLIENT_SECRET", "old-sec"}},
	} {
		for _, werr := range stdoutFailures {
			t.Run(tc.name+"/"+werr.Error(), func(t *testing.T) {
				tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
				r, baseURL := runRotateTo(t, &failAfterWriter{err: werr}, tenant, seedPrevious(t, "old-1@tenant/pcc", oldPersonal), tc.env...)
				tenant.mu.Lock()
				created := len(tenant.created)
				tenant.mu.Unlock()
				if created != 0 {
					t.Errorf("%d credential(s) created, want 0", created)
				}
				if r.exit != exitError {
					t.Errorf("exit = %d (err %v), want %d", r.exit, r.err, exitError)
				}
				if got := storedFor(baseURL); got != "old-1@tenant/pcc" {
					t.Errorf("stored = %q, want the previous credential kept", got)
				}
			})
		}
	}
}

// A failed write after the new credential is stored (the expiry line or the
// revoke confirmation) still replaces the previous client and exits 1 with
// applied: true.
func TestLoginWriteFailureAfterStoreStillReplacesThePrevious(t *testing.T) {
	for _, phrase := range []string{"expire", "Revoked the previous"} {
		for _, werr := range stdoutFailures {
			t.Run(phrase+"/"+werr.Error(), func(t *testing.T) {
				freshContext(t)
				tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
				out := &failAfterWriter{phrase: phrase, err: werr}
				r := runLoginTo(t, out, tenant, loginScope{}, "", false, seedPrevious(t, "old-1@tenant/pcc", oldPersonal), "", false)
				tenant.mu.Lock()
				events := tenant.events
				tenant.mu.Unlock()
				if !hasEvent(events, "delete pc-old ") {
					t.Errorf("events = %v, want the previous client revoked", events)
				}
				if got := storedFor(r.baseURL); got == "" || got == "old-1@tenant/pcc" {
					t.Errorf("stored = %q, want the new credential", got)
				}
				if got := runExitCode(authLoginCmd, r.err); got != exitError {
					t.Errorf("exit = %d (err %v), want %d", got, r.err, exitError)
				}
				var me *mutationError
				if !errors.As(r.err, &me) || me.applied != appliedTrue {
					t.Errorf("err = %T %v, want a mutationError with applied: true", r.err, r.err)
				}
			})
		}
	}
}

// The same for rotate, run through the root so the exit is the real one.
func TestRotateWriteFailureAfterStoreStillRevokesThePrevious(t *testing.T) {
	for _, phrase := range []string{"expire", "Revoked the previous"} {
		for _, werr := range stdoutFailures {
			t.Run(phrase+"/"+werr.Error(), func(t *testing.T) {
				tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
				out := &failAfterWriter{phrase: phrase, err: werr}
				r, _ := runRotateTo(t, out, tenant, seedPrevious(t, "old-1@tenant/pcc", oldPersonal))
				if !hasEvent(tenant.events, "delete pc-old ") {
					t.Errorf("events = %v, want the previous client revoked", tenant.events)
				}
				if r.exit != exitError || !strings.Contains(r.stderr, "writing output") {
					t.Errorf("exit = %d stderr = %q, want %d naming the failed write", r.exit, r.stderr, exitError)
				}
				var me *mutationError
				if !errors.As(r.err, &me) || me.applied != appliedTrue {
					t.Errorf("err = %T %v, want a mutationError with applied: true", r.err, r.err)
				}
			})
		}
	}
}
