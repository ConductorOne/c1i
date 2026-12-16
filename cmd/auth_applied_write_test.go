package cmd

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
)

// requireApplied fails unless err is a mutationError with applied: true.
func requireApplied(t *testing.T, err error) {
	t.Helper()
	var me *mutationError
	if !errors.As(err, &me) || me.applied != appliedTrue {
		t.Errorf("err = %T %v, want a mutationError with applied: true", err, err)
	}
}

// Every stdout write a browser login makes after storing the new credential
// reports applied: true when it fails, whichever path handled the previous.
func TestLoginEveryWriteAfterStoreIsApplied(t *testing.T) {
	for _, tc := range []struct {
		phrase  string
		deleted bool
		keep    bool
		env     bool
	}{
		{phrase: "already revoked", deleted: true},
		{phrase: "still active", keep: true},
		{phrase: "C1I_CLIENT_ID is the previous", env: true},
	} {
		for _, werr := range stdoutFailures {
			t.Run(tc.phrase+"/"+werr.Error(), func(t *testing.T) {
				freshContext(t)
				if tc.env {
					t.Setenv("C1I_CLIENT_ID", "old-1@tenant/pcc")
					t.Setenv("C1I_CLIENT_SECRET", "old-sec")
				}
				tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
				if tc.deleted {
					tenant.deleted = map[string]bool{"pc-old": true}
				}
				out := &failAfterWriter{phrase: tc.phrase, err: werr}
				r := runLoginTo(t, out, tenant, loginScope{}, "", false, seedPrevious(t, "old-1@tenant/pcc", oldPersonal), "", tc.keep)
				if got := storedFor(r.baseURL); got == "" || got == "old-1@tenant/pcc" {
					t.Errorf("stored = %q, want the new credential", got)
				}
				err := joinLeftover(r.err, r.leftover)
				if got := runExitCode(authLoginCmd, err); got != exitError {
					t.Errorf("exit = %d (err %v), want %d", got, err, exitError)
				}
				requireApplied(t, err)
			})
		}
	}
}

// A credential login's writes after its store: the stored confirmation, the
// env-credential note and the save-URL prompt.
func TestLoginTrailingWritesAfterStoreAreApplied(t *testing.T) {
	for _, tc := range []struct {
		phrase string
		env    bool
		tty    bool
	}{
		{phrase: "Credentials verified"},
		{phrase: "take precedence", env: true},
		{phrase: "as default URL", tty: true},
	} {
		for _, werr := range stdoutFailures {
			t.Run(tc.phrase+"/"+werr.Error(), func(t *testing.T) {
				p0Clear(t)
				t.Setenv("C1I_URL", p0TestBase)
				if tc.env {
					t.Setenv("C1I_CLIENT_ID", "env-id")
					t.Setenv("C1I_CLIENT_SECRET", "env-sec")
				}
				orig := isTerminal
				isTerminal = func() bool { return tc.tty }
				t.Cleanup(func() { isTerminal = orig })
				srv := newP0Server(t, "new-id")
				stubCredentialClient(t, srv.srv)
				out := &failAfterWriter{phrase: tc.phrase, err: werr}
				r := runCLI(t, nil, out, "--error-format", "json", "auth", "login", "--client-id", "new-id", "--client-secret", "new-sec")
				if r.exit != exitError {
					t.Errorf("exit = %d (err %v), want %d", r.exit, r.err, exitError)
				}
				requireApplied(t, r.err)
				if !strings.Contains(r.stderr, `"applied":true`) {
					t.Errorf("stderr = %q, want applied: true", r.stderr)
				}
			})
		}
	}
}

// Rotate's other writes after the store report applied: true too.
func TestRotateEveryWriteAfterStoreIsApplied(t *testing.T) {
	for _, tc := range []struct {
		phrase  string
		seed    bool
		deleted bool
		env     bool
	}{
		{phrase: "No previous credential"},
		{phrase: "already revoked", seed: true, deleted: true},
		{phrase: "C1I_CLIENT_ID is the previous", seed: true, env: true},
	} {
		for _, werr := range stdoutFailures {
			t.Run(tc.phrase+"/"+werr.Error(), func(t *testing.T) {
				tenant := &stubTenant{t: t, existing: map[string]string{"pc-old": "old-1@tenant/pcc"}}
				if tc.deleted {
					tenant.deleted = map[string]bool{"pc-old": true}
				}
				seed := func(string) {}
				if tc.seed {
					seed = seedPrevious(t, "old-1@tenant/pcc", oldPersonal)
				}
				var env []string
				if tc.env {
					env = []string{"C1I_CLIENT_ID", "old-1@tenant/pcc", "C1I_CLIENT_SECRET", "old-sec"}
				}
				out := &failAfterWriter{phrase: tc.phrase, err: werr}
				r, _ := runRotateTo(t, out, tenant, seed, env...)
				if r.exit != exitError || !strings.Contains(r.stderr, "writing output") {
					t.Errorf("exit = %d stderr = %q, want %d naming the failed write", r.exit, r.stderr, exitError)
				}
				requireApplied(t, r.err)
			})
		}
	}
}

// Logout's writes after it removed and revoked the credential are applied.
func TestLogoutWriteAfterRemovalIsApplied(t *testing.T) {
	for _, phrase := range []string{"Removed credentials", "Revoked the C1 personal client"} {
		for _, werr := range stdoutFailures {
			t.Run(phrase+"/"+werr.Error(), func(t *testing.T) {
				p0Clear(t)
				deletes := stubLogoutServer(t, 200, livePC1, 200)
				t.Setenv("C1I_URL", p0TestBase)
				p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})
				out := &failAfterWriter{phrase: phrase, err: werr}
				r := runCLI(t, nil, out, "--error-format", "json", "auth", "logout")
				if *deletes != 1 {
					t.Errorf("deletes = %d, want the client revoked", *deletes)
				}
				credentialAndMetaRemoved(t)
				if r.exit != exitError {
					t.Errorf("exit = %d (err %v), want %d", r.exit, r.err, exitError)
				}
				requireApplied(t, r.err)
				if !strings.Contains(r.stderr, `"applied":true`) {
					t.Errorf("stderr = %q, want applied: true", r.stderr)
				}
			})
		}
	}
}

// A write failing after a partial revoke keeps the revoke failure: its exit
// code and the client still active.
func TestLogoutWriteAfterPartialRevokeKeepsTheRevokeError(t *testing.T) {
	for _, werr := range stdoutFailures {
		t.Run(werr.Error(), func(t *testing.T) {
			p0Clear(t)
			t.Setenv("C1I_URL", p0TestBase)
			t.Setenv("C1I_MAX_RETRIES", "0")
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/pc-2"):
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{}`))
				case r.Method == http.MethodDelete:
					_, _ = w.Write([]byte(`{}`))
				case strings.HasSuffix(r.URL.Path, "/pc-2"):
					_, _ = w.Write([]byte(`{"client":{"id":"pc-2","clientId":"cid2","deletedAt":null}}`))
				default:
					_, _ = w.Write([]byte(livePC1))
				}
			}))
			t.Cleanup(srv.Close)
			stubCredentialClient(t, srv)
			p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient})
			alias := config.KeychainServices(p0TestBase)[1]
			backend, err := keychain.Store(alias, "cid2", "secret2")
			if err != nil {
				t.Fatal(err)
			}
			if err := keychain.StoreMeta(alias, keychain.Meta{ClientID: "cid2", ID: "pc-2", Kind: keychain.MetaKindPersonalClient, Backend: string(backend)}); err != nil {
				t.Fatal(err)
			}

			out := &failAfterWriter{phrase: "Revoked the C1 personal client", err: werr}
			r := runCLI(t, nil, out, "--error-format", "json", "auth", "logout")
			if r.exit != exitServer {
				t.Errorf("exit = %d (err %v), want %d", r.exit, r.err, exitServer)
			}
			requireApplied(t, r.err)
			var lre *logoutRevokeError
			if !errors.As(r.err, &lre) || len(lre.ids) != 1 || lre.ids[0] != "pc-2" {
				t.Errorf("err = %v, want the revoke failure naming pc-2", r.err)
			}
			if !strings.Contains(r.stderr, "pc-2") || !strings.Contains(r.stderr, `"applied":true`) {
				t.Errorf("stderr = %q, want pc-2 named and applied: true", r.stderr)
			}
		})
	}
}

// A failed "Upgraded" line follows a replaced binary, so it is applied.
func TestUpgradeWriteAfterReplaceIsApplied(t *testing.T) {
	for _, werr := range stdoutFailures {
		t.Run(werr.Error(), func(t *testing.T) {
			sig, d := newFakeSigstore(t), newFakeDist(t)
			d.publish(t, sig, release{target: "v0.7.0", manifestSemver: "v0.7.0", archive: tarGz(t, []byte("NEW BINARY"))})
			exe := useDist(t, d, sig.root, "v0.6.0")
			resetCmds(t, upgradeCmd)
			out := &failAfterWriter{phrase: "Upgraded c1i", err: werr}
			var stderr bytes.Buffer
			restoreCmdWriters(t)
			rootCmd.SetOut(out)
			rootCmd.SetErr(&stderr)
			t.Cleanup(func() { rootCmd.SetOut(nil); rootCmd.SetErr(nil); rootCmd.SetIn(nil) })
			upgradeCmd.SetContext(t.Context())
			rootCmd.SetArgs([]string{"upgrade", "-y"})
			err := executeRoot()
			if got := readFile(t, exe); got != "NEW BINARY" {
				t.Errorf("binary = %q, want the release's", got)
			}
			if got := runExitCode(upgradeCmd, err); got != exitError {
				t.Errorf("exit = %d (err %v), want %d", got, err, exitError)
			}
			requireApplied(t, err)
		})
	}
}
