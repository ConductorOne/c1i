package cmd

import (
	"strings"
	"testing"

	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
)

func seedPrevious(t *testing.T, clientID string, meta *keychain.Meta) func(string) {
	return func(baseURL string) {
		service := config.KeychainService(baseURL)
		if _, err := keychain.Store(service, clientID, "old-sec"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = keychain.DeleteMeta(service) })
		if meta != nil {
			if err := keychain.StoreMeta(service, *meta); err != nil {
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
