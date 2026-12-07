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
	if _, _, _, err := LoadStored(testService); !errors.Is(err, ErrKeyringUnavailable) {
		t.Errorf("LoadStored err = %v, want the keyring credential recorded and no file fallback", err)
	}
	if b, err := Store(testService, "id3", "sec3"); err != nil || b != BackendFile {
		t.Errorf("Store = %v (%v), want the file fallback", b, err)
	}
}

// A credential written to the file store after a keyring failure must stay
// visible once the keyring recovers: metadata, not store order, decides which
// copy is current.
func TestRecordedBackendKeepsTheFileCredentialAfterKeyringRecovers(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)

	if b, err := Store(testService, "old-keyring", "old-secret"); err != nil || b != BackendKeyring {
		t.Fatalf("seed keyring = %v (%v)", b, err)
	}
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	if b, err := Store(testService, "new-file", "new-secret"); err != nil || b != BackendFile {
		t.Fatalf("fallback store = %v (%v)", b, err)
	}
	keyring.MockInit()

	id, sec, backend, err := LoadStored(testService)
	if err != nil || id != "new-file" || sec != "new-secret" || backend != BackendFile {
		t.Fatalf("LoadStored = %q/%q/%s (%v), want the file credential", id, sec, backend, err)
	}
	if got := StoredClientID(testService); got != "new-file" {
		t.Errorf("StoredClientID = %q, want the file credential", got)
	}
}

// A file fallback over an unreachable keyring copy records the residual so
// logout cannot claim a clean removal while the old credential can reappear.
func TestFileFallbackRecordsKeyringResidualAndLogoutRefuses(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	if _, err := Store(testService, "old-keyring", "old-secret"); err != nil {
		t.Fatal(err)
	}
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	if _, err := Store(testService, "new-file", "new-secret"); err != nil {
		t.Fatal(err)
	}
	m, err := LoadMeta(testService)
	if err != nil || m.Backend != string(BackendFile) || !m.KeyringResidual {
		t.Fatalf("meta = %+v (%v), want file with keyring residual", m, err)
	}
	if _, err := Delete(testService); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("Delete err = %v, want a refusal while the keyring copy is unreachable", err)
	}
	if id, _, _, err := LoadStored(testService); err != nil || id != "new-file" {
		t.Fatalf("credential removed by a refused logout: %q (%v)", id, err)
	}
	keyring.MockInit()
	if _, err := Delete(testService); err != nil {
		t.Fatalf("Delete after keyring recovery: %v", err)
	}
	if _, _, _, err := LoadStored(testService); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("LoadStored after logout = %v, want no credential", err)
	}
}

// Recording a different client must drop the old client's ownership fields.
func TestRecordBackendClearsAnotherClientsOwnership(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	t.Cleanup(keyring.MockInit)
	if _, err := Store(testService, "old", "old-secret"); err != nil {
		t.Fatal(err)
	}
	if err := StoreMeta(testService, Meta{ClientID: "old", ID: "pc-old", Kind: MetaKindPersonalClient}); err != nil {
		t.Fatal(err)
	}
	if _, err := Store(testService, "new", "new-secret"); err != nil {
		t.Fatal(err)
	}
	m, err := LoadMeta(testService)
	if err != nil {
		t.Fatal(err)
	}
	if m.ClientID != "new" || m.ID != "" || m.Kind != "" || m.Backend != string(BackendFile) {
		t.Fatalf("meta = %+v, want the new client with no old ownership", m)
	}
}

// If neither the backend record nor the old file can be updated/removed after
// a keyring store, Store must fail rather than report a login the next command
// cannot resolve.
func TestStoreKeyringCleanupFailureIsReported(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	t.Cleanup(keyring.MockInit)
	if _, err := Store(testService, "old", "old-secret"); err != nil {
		t.Fatal(err)
	}
	credPath, err := FilePath(testService)
	if err != nil {
		t.Fatal(err)
	}
	metaPath, err := MetaPath(testService)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(credPath), 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(metaPath), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Dir(credPath), 0o700)
		_ = os.Chmod(filepath.Dir(metaPath), 0o700)
	})
	keyring.MockInit()
	if _, err := Store(testService, "new", "new-secret"); err == nil {
		t.Fatal("Store reported success with a stale backend record and an undeleted file")
	}
}

// Legacy metadata plus an existing file credential is the normal headless
// upgrade path; it must not be mistaken for a residual keyring copy, or logout
// would be permanently impossible on a host with no keyring.
func TestLegacyFileMetadataDoesNotBlockLogout(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	t.Cleanup(keyring.MockInit)
	if _, err := Store(testService, "old", "old-secret"); err != nil {
		t.Fatal(err)
	}
	if err := StoreMeta(testService, Meta{ClientID: "old", ID: "pc-old", Kind: MetaKindPersonalClient}); err != nil {
		t.Fatal(err)
	}
	if _, err := Store(testService, "new", "new-secret"); err != nil {
		t.Fatal(err)
	}
	m, err := LoadMeta(testService)
	if err != nil || m.KeyringResidual {
		t.Fatalf("meta = %+v (%v), want no residual for a legacy file credential", m, err)
	}
	if _, err := Delete(testService); err != nil {
		t.Fatalf("Delete: %v, want a headless logout to work", err)
	}
}

// Legacy metadata with no file credential can only describe a keyring copy;
// the file fallback records the residual and refuses until the keyring returns.
func TestLegacyKeyringMetadataRecordsResidual(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	if _, err := Store(testService, "old-keyring", "old-secret"); err != nil {
		t.Fatal(err)
	}
	if err := StoreMeta(testService, Meta{ClientID: "old-keyring", ID: "pc-old", Kind: MetaKindPersonalClient}); err != nil {
		t.Fatal(err)
	}
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	if _, err := Store(testService, "new-file", "new-secret"); err != nil {
		t.Fatal(err)
	}
	if m, err := LoadMeta(testService); err != nil || !m.KeyringResidual {
		t.Fatalf("meta = %+v (%v), want a keyring residual", m, err)
	}
	if _, err := Delete(testService); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("Delete err = %v, want a refusal", err)
	}
	keyring.MockInit()
	if _, err := Delete(testService); err != nil {
		t.Fatalf("Delete after keyring recovery: %v", err)
	}
}

// If the old file copy survives a keyring store, mark it stale so a later
// keyring outage cannot serve the superseded credential.
func TestKeyringStoreMarksSurvivingFileStale(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	if _, err := Store(testService, "old-file", "old-secret"); err != nil {
		t.Fatal(err)
	}
	credPath, err := FilePath(testService)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(credPath)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	keyring.MockInit()
	if _, err := Store(testService, "new-keyring", "new-secret"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := LoadMeta(testService)
	if err != nil || !m.FileResidual {
		t.Fatalf("meta = %+v (%v), want a stale-file marker", m, err)
	}
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	if id, _, _, err := LoadStored(testService); err == nil || id != "" {
		t.Fatalf("LoadStored = %q (%v), want the stale file refused", id, err)
	}
	keyring.MockInit()
	if _, err := Delete(testService); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(keyring.MockInit)
}

// A stale file backend record must not hide a keyring credential the host
// cannot currently read: logout has to see the keyring cause, not "nothing".
func TestStaleFileBackendStillSurfacesAnUnavailableKeyring(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	if _, err := Store(testService, "keyring-id", "keyring-secret"); err != nil {
		t.Fatal(err)
	}
	if err := StoreMeta(testService, Meta{ClientID: "keyring-id", ID: "pc-1", Kind: MetaKindPersonalClient, Backend: string(BackendFile)}); err != nil {
		t.Fatal(err)
	}
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	if _, _, _, err := LoadStored(testService); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("LoadStored err = %v, want ErrKeyringUnavailable", err)
	}
}

// A released-c1i record has no backend. With no file credential it can only
// be in the keyring, so logout must refuse rather than delete its record.
func TestDeleteRefusesLegacyKeyringMetadata(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	if _, err := Store(testService, "cid", "csecret"); err != nil {
		t.Fatal(err)
	}
	if err := StoreMeta(testService, Meta{ClientID: "cid", Kind: MetaKindProvided}); err != nil {
		t.Fatal(err)
	}
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	if _, err := Delete(testService); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("Delete err = %v, want a refusal", err)
	}
	if _, err := LoadMeta(testService); err != nil {
		t.Errorf("metadata deleted: %v", err)
	}
}

// A missing file with a recorded keyring residual must not revive the
// superseded keyring credential.
func TestMissingFileDoesNotReviveResidualKeyring(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	if _, err := Store(testService, "old-keyring", "old-secret"); err != nil {
		t.Fatal(err)
	}
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	if _, err := Store(testService, "new-file", "new-secret"); err != nil {
		t.Fatal(err)
	}
	keyring.MockInit()
	if _, err := DeleteFile(testService); err != nil {
		t.Fatal(err)
	}
	if id, _, _, err := LoadStored(testService); id != "" || !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("LoadStored = %q (%v), want the residual refused", id, err)
	}
	if got := StoredClientID(testService); got != "" {
		t.Errorf("StoredClientID = %q, want no superseded keyring id", got)
	}
}

// Corrupt metadata must not abort a file-only fallback: there is no keyring
// copy to protect, and the new record replaces the unusable one.
func TestCorruptMetaDoesNotAbortFileFallback(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	t.Cleanup(keyring.MockInit)
	metaPath, err := MetaPath(testService)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(metaPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Store(testService, "cid", "secret"); err != nil {
		t.Fatalf("Store: %v", err)
	}
	if id, _, _, err := LoadStored(testService); err != nil || id != "cid" {
		t.Fatalf("LoadStored = %q (%v), want the new file credential", id, err)
	}
}

// An unwritable metadata directory on a file-only host is not a reason to
// abort the login: the legacy keyring→file load path still finds the file.
func TestUnwritableMetaDoesNotAbortFileFallback(t *testing.T) {
	clearEnv(t)
	withTempConfigDir(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	t.Cleanup(keyring.MockInit)
	metaPath, err := MetaPath(testService)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(metaPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := Store(testService, "cid", "secret"); err != nil {
		t.Fatalf("Store: %v", err)
	}
	if id, _, _, err := LoadStored(testService); err != nil || id != "cid" {
		t.Fatalf("LoadStored = %q (%v), want the new file credential", id, err)
	}
}
