package keychain

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/zalando/go-keyring"
)

// A failed Store must leave the previous credential and its metadata whole.
func TestStoreFileFailureKeepsPreviousCredentialAndMeta(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	t.Cleanup(keyring.MockInit)
	old := Meta{ClientID: "old", ID: "pc-old", Kind: MetaKindPersonalClient}
	if _, err := Store(testService, "old", "old-secret"); err != nil {
		t.Fatal(err)
	}
	if err := StoreMeta(testService, old); err != nil {
		t.Fatal(err)
	}
	p, err := FilePath(testService)
	if err != nil {
		t.Fatal(err)
	}
	// A read-only credentials dir fails the new write.
	if err := os.Chmod(filepath.Dir(p), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(p), 0o700) })

	if _, err := Store(testService, "new", "new-secret"); err == nil {
		t.Fatal("Store succeeded into a read-only dir")
	}
	if id, sec, _, err := LoadStored(testService); err != nil || id != "old" || sec != "old-secret" {
		t.Errorf("stored = %q/%q (%v), want the previous credential", id, sec, err)
	}
	if m, err := LoadMeta(testService); err != nil || m.ID != old.ID {
		t.Errorf("meta = %+v (%v), want the previous metadata", m, err)
	}
}

func TestStoreKeyringFailureKeepsPreviousCredentialAndMeta(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	old := Meta{ClientID: "old", ID: "pc-old", Kind: MetaKindPersonalClient}
	if _, err := Store(testService, "old", "old-secret"); err != nil {
		t.Fatal(err)
	}
	if err := StoreMeta(testService, old); err != nil {
		t.Fatal(err)
	}
	orig := keyringSet
	keyringSet = func(service, user, password string) error {
		if user == acctClientSecret {
			return errors.New("keyring write refused")
		}
		return orig(service, user, password)
	}
	t.Cleanup(func() { keyringSet = orig })

	if _, err := Store(testService, "new", "new-secret"); err == nil {
		t.Fatal("Store succeeded with a refused secret write")
	}
	if id, sec, _, err := LoadStored(testService); err != nil || id != "old" || sec != "old-secret" {
		t.Errorf("stored = %q/%q (%v), want the previous credential", id, sec, err)
	}
	if m, err := LoadMeta(testService); err != nil || m.ID != old.ID {
		t.Errorf("meta = %+v (%v), want the previous metadata", m, err)
	}
}

// If the previous id cannot be read, Store cannot put it back, so it must not
// overwrite it.
func TestStoreKeyringLeavesAnUnreadablePreviousID(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	if _, err := Store(testService, "old", "old-secret"); err != nil {
		t.Fatal(err)
	}
	origGet, origSet := keyringGet, keyringSet
	keyringGet = func(string, string) (string, error) { return "", errors.New("keyring read refused") }
	keyringSet = func(service, user, password string) error {
		if user == acctClientSecret {
			return errors.New("keyring write refused")
		}
		return origSet(service, user, password)
	}
	t.Cleanup(func() { keyringGet, keyringSet = origGet, origSet })

	if _, err := Store(testService, "new", "new-secret"); err == nil {
		t.Fatal("Store succeeded")
	}
	if id, sec, _, err := LoadStored(testService); err != nil || id != "old" || sec != "old-secret" {
		t.Errorf("stored = %q/%q (%v), want the previous credential", id, sec, err)
	}
}

// StoreKeyringOnly never falls back to the file store.
func TestStoreKeyringOnlyRefusesTheFileFallback(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	t.Cleanup(keyring.MockInit)
	keyring.MockInit()
	if b, err := StoreKeyringOnly(testService, "id", "sec"); err != nil || b != BackendKeyring {
		t.Fatalf("keyring store = %v (%v), want keyring", b, err)
	}
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	if _, err := StoreKeyringOnly(testService, "id2", "sec2"); !errors.Is(err, ErrKeyringRequired) {
		t.Fatalf("store err = %v, want ErrKeyringRequired", err)
	}
	if _, _, _, err := LoadStored(testService); !errors.Is(err, ErrNoCredentials) {
		t.Errorf("LoadStored err = %v, want nothing written to the file store", err)
	}
	if b, err := Store(testService, "id3", "sec3"); err != nil || b != BackendFile {
		t.Errorf("Store = %v (%v), want the file fallback", b, err)
	}
}
