package cmd

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/ConductorOne/c1i/internal/tokensource"
	"github.com/spf13/cobra"
	"github.com/zalando/go-keyring"
)

// stubLogoutServer answers the personal-client read with getStatus/getBody and
// counts deletes, which answer deleteStatus.
func stubLogoutServer(t *testing.T, getStatus int, getBody string, deleteStatus int) *int {
	t.Helper()
	deletes := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deletes++
			w.WriteHeader(deleteStatus)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(getStatus)
		_, _ = w.Write([]byte(getBody))
	}))
	t.Cleanup(srv.Close)
	stubCredentialClient(t, srv)
	return &deletes
}

const livePC1 = `{"client":{"id":"pc-1","clientId":"cid","deletedAt":null}}`

func credentialAndMetaKept(t *testing.T) {
	t.Helper()
	service := config.KeychainService(p0TestBase)
	if id, _, _, err := keychain.LoadStored(service); err != nil || id != "cid" {
		t.Errorf("stored credential = %q (%v), want it kept", id, err)
	}
	if m, err := keychain.LoadMeta(service); err != nil || m.ID != "pc-1" {
		t.Errorf("metadata = %+v (%v), want it kept", m, err)
	}
}

func credentialAndMetaRemoved(t *testing.T) {
	t.Helper()
	service := config.KeychainService(p0TestBase)
	if _, _, _, err := keychain.LoadStored(service); err == nil {
		t.Error("credential survived logout")
	}
	if _, err := keychain.LoadMeta(service); err == nil {
		t.Error("metadata survived logout")
	}
}

func TestLogoutKeepsCredentialWhenRevokeFails(t *testing.T) {
	tests := []struct {
		name                 string
		getStatus, delStatus int
		getBody              string
		want                 int
	}{
		{"delete forbidden", 200, 403, livePC1, exitAuth},
		{"delete 5xx", 200, 500, livePC1, exitServer},
		{"read forbidden", 403, 200, `{"code":7,"message":"Permission denied"}`, exitAuth},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p0Clear(t)
			stubLogoutServer(t, tt.getStatus, tt.getBody, tt.delStatus)
			t.Setenv("C1I_URL", p0TestBase)
			t.Setenv("C1I_MAX_RETRIES", "0")
			p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})

			r := runCLI(t, nil, nil, "auth", "logout")
			if r.exit != tt.want {
				t.Fatalf("exit = %d, want %d (err %v)", r.exit, tt.want, r.err)
			}
			for _, want := range []string{"nothing was removed", "c1i auth logout", "pc-1"} {
				if !strings.Contains(r.stderr, want) {
					t.Errorf("stderr = %q, want %q", r.stderr, want)
				}
			}
			if strings.Contains(r.stdout, "Removed credentials") {
				t.Errorf("stdout = %q, claims a removal", r.stdout)
			}
			credentialAndMetaKept(t)
		})
	}
}

// tokenRejected fails every request the way a client_credentials grant
// refused with status does.
type tokenRejected struct{ status int }

func (r tokenRejected) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, &tokensource.TokenError{StatusCode: r.status}
}

func stubTokenRejected(t *testing.T, status int) {
	t.Helper()
	orig := newCredentialClient
	newCredentialClient = func(_ *cobra.Command, _, _, _ string) (*client.Client, error) {
		return client.NewForTesting(p0TestBase, &http.Client{Transport: tokenRejected{status}}, client.WithMaxRetries(0)), nil
	}
	t.Cleanup(func() { newCredentialClient = orig })
}

func TestLogoutRemovesAnAlreadyInvalidCredential(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T)
	}{
		{"read 401", func(t *testing.T) {
			stubLogoutServer(t, 401, `{"code":16,"message":"unauthenticated"}`, 200)
		}},
		{"token rejected 401", func(t *testing.T) { stubTokenRejected(t, http.StatusUnauthorized) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p0Clear(t)
			tt.setup(t)
			t.Setenv("C1I_URL", p0TestBase)
			p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})

			r := runCLI(t, nil, nil, "auth", "logout")
			if r.exit != 0 {
				t.Fatalf("exit = %d, want 0 (err %v, stderr %q)", r.exit, r.err, r.stderr)
			}
			if !strings.Contains(r.stdout+r.stderr, "already invalid") {
				t.Errorf("output = %q %q, want an already-invalid note", r.stdout, r.stderr)
			}
			if strings.Contains(r.stdout, "Revoked") {
				t.Errorf("stdout = %q, claims a revoke", r.stdout)
			}
			credentialAndMetaRemoved(t)
		})
	}
}

func TestLogoutTreatsAGoneClientAsRevoked(t *testing.T) {
	tests := []struct {
		name      string
		getStatus int
		getBody   string
	}{
		{"404", 404, `{"code":5,"message":"not found"}`},
		{"soft-deleted", 200, `{"client":{"id":"pc-1","clientId":"cid","deletedAt":"2026-01-01T00:00:00Z"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p0Clear(t)
			deletes := stubLogoutServer(t, tt.getStatus, tt.getBody, 200)
			t.Setenv("C1I_URL", p0TestBase)
			p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})

			r := runCLI(t, nil, nil, "auth", "logout")
			if r.exit != 0 {
				t.Fatalf("exit = %d, want 0 (err %v)", r.exit, r.err)
			}
			if *deletes != 0 {
				t.Errorf("deletes = %d, want 0 for a client already gone", *deletes)
			}
			if !strings.Contains(r.stderr, "already revoked") {
				t.Errorf("stderr = %q, want the already-revoked warning", r.stderr)
			}
			credentialAndMetaRemoved(t)
		})
	}
}

// writeAliasFile writes raw as the file credential of the first alias key.
func writeAliasFile(t *testing.T, raw string) string {
	t.Helper()
	services := config.KeychainServices(p0TestBase)
	if len(services) < 2 {
		t.Fatalf("no alias key for %s", p0TestBase)
	}
	p, err := keychain.FilePath(services[1])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(p) })
	return p
}

func TestLogoutRemovesACorruptAliasFile(t *testing.T) {
	for _, raw := range []string{`{"client_id":"x"}`, `not json`} {
		t.Run(raw, func(t *testing.T) {
			p0Clear(t)
			deletes := stubLogoutServer(t, 200, livePC1, 200)
			t.Setenv("C1I_URL", p0TestBase)
			p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})
			alias := writeAliasFile(t, raw)

			r := runCLI(t, nil, nil, "auth", "logout")
			if r.exit != 0 {
				t.Fatalf("exit = %d, want 0 (err %v)", r.exit, r.err)
			}
			if *deletes != 1 {
				t.Errorf("deletes = %d, want the primary revoked", *deletes)
			}
			if !strings.Contains(r.stderr, "unusable") {
				t.Errorf("stderr = %q, want a warning about the alias file", r.stderr)
			}
			if _, err := os.Stat(alias); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("alias file still present (%v)", err)
			}
			credentialAndMetaRemoved(t)
		})
	}
}

func TestStoredIdentitiesSkipsACorruptAliasForRotate(t *testing.T) {
	p0Clear(t)
	p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})
	alias := writeAliasFile(t, `{"client_id":"x"}`)

	var errOut bytes.Buffer
	restoreCmdWriters(t)
	authRotateCmd.SetErr(&errOut)
	removeUnusableAliases(authRotateCmd, p0TestBase)
	id, ok, err := firstStoredIdentity(p0TestBase)
	if err != nil || !ok || id.clientID != "cid" {
		t.Fatalf("identity = %+v ok=%v err=%v, want the primary credential", id, ok, err)
	}
	if _, err := os.Stat(alias); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("alias file still present (%v)", err)
	}
	if !strings.Contains(errOut.String(), "unusable") {
		t.Errorf("stderr = %q, want a warning about the alias file", errOut.String())
	}
}

func TestStoredIdentitiesFailsOnAnUnreadableStore(t *testing.T) {
	p0Clear(t)
	keyring.MockInitWithError(errors.New("keyring locked"))
	if _, err := storedIdentities(p0TestBase); err == nil {
		t.Fatal("an unreadable keyring was reported as empty")
	}
}

// A 400 or 403 from the token endpoint (a WAF, an IP allow-list,
// invalid_scope) says nothing about whether the client is still live.
func TestLogoutKeepsCredentialWhenTheMintIsRefusedOtherwise(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusBadRequest} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			p0Clear(t)
			stubTokenRejected(t, status)
			t.Setenv("C1I_URL", p0TestBase)
			p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})

			r := runCLI(t, nil, nil, "auth", "logout")
			if r.exit != exitAuth {
				t.Fatalf("exit = %d, want %d (err %v)", r.exit, exitAuth, r.err)
			}
			if strings.Contains(r.stdout, "already invalid") {
				t.Errorf("stdout = %q, called a refused mint already invalid", r.stdout)
			}
			credentialAndMetaKept(t)
		})
	}
}

// A scoped credential may be refused deleting itself; once the user revokes
// it in C1.ai, its mint 401s and a rerun removes it.
func TestLogoutGuidesAScopedCredentialThatCannotRevokeItself(t *testing.T) {
	p0Clear(t)
	stubLogoutServer(t, 200, livePC1, 403)
	t.Setenv("C1I_URL", p0TestBase)
	p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})

	r := runCLI(t, nil, nil, "auth", "logout")
	if r.exit != exitAuth {
		t.Fatalf("exit = %d, want %d (err %v)", r.exit, exitAuth, r.err)
	}
	if !strings.Contains(r.stderr, "scoped credential may be unable to revoke itself") || !strings.Contains(r.stderr, "pc-1") {
		t.Errorf("stderr = %q, want the scoped-credential guidance", r.stderr)
	}
	credentialAndMetaKept(t)

	stubTokenRejected(t, http.StatusUnauthorized)
	r = runCLI(t, nil, nil, "auth", "logout")
	if r.exit != 0 {
		t.Fatalf("rerun exit = %d, want 0 (err %v)", r.exit, r.err)
	}
	if !strings.Contains(r.stdout, "already invalid") {
		t.Errorf("rerun stdout = %q, want the already-invalid note", r.stdout)
	}
	credentialAndMetaRemoved(t)
}

// Only the unusable alias file goes: the alias's metadata (and any keyring
// entry, unreachable right now) must survive for a later revoke.
func TestRemoveUnusableAliasesKeepsTheAliasMetadata(t *testing.T) {
	p0Clear(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	alias := config.KeychainServices(p0TestBase)[1]
	t.Cleanup(func() { _ = keychain.DeleteMeta(alias) })
	if err := keychain.StoreMeta(alias, keychain.Meta{ClientID: "alias-cid", ID: "pc-alias", Kind: keychain.MetaKindPersonalClient}); err != nil {
		t.Fatal(err)
	}
	file := writeAliasFile(t, `{"client_id":"x"}`)

	restoreCmdWriters(t)
	authRotateCmd.SetErr(&bytes.Buffer{})
	removeUnusableAliases(authRotateCmd, p0TestBase)
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("alias file still present (%v)", err)
	}
	if m, err := keychain.LoadMeta(alias); err != nil || m.ID != "pc-alias" {
		t.Errorf("alias meta = %+v (%v), want it kept", m, err)
	}
}
