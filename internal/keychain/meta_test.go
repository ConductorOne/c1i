package keychain

import (
	"errors"
	"os"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestMetaRoundTripAndDelete(t *testing.T) {
	withTempConfigDir(t)
	clearEnv(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)

	m := Meta{ClientID: "cid", ID: "pc-1", Kind: MetaKindPersonalClient, ExpiresTime: "2027-01-01T00:00:00Z"}
	if err := StoreMeta(testService, m); err != nil {
		t.Fatal(err)
	}
	got, err := LoadMeta(testService)
	if err != nil {
		t.Fatal(err)
	}
	if got.ClientID != m.ClientID || got.ID != m.ID || got.Kind != m.Kind || got.ExpiresTime != m.ExpiresTime {
		t.Fatalf("LoadMeta = %+v, want %+v", got, m)
	}
	if err := DeleteMeta(testService); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadMeta(testService); !errors.Is(err, ErrNoMeta) {
		t.Fatalf("after delete: %v, want ErrNoMeta", err)
	}
}

func TestDeleteCredentialAlsoDeletesMeta(t *testing.T) {
	withTempConfigDir(t)
	clearEnv(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)

	if _, err := Store(testService, testID, testSecret); err != nil {
		t.Fatal(err)
	}
	if err := StoreMeta(testService, Meta{ClientID: testID, Kind: MetaKindPersonalClient}); err != nil {
		t.Fatal(err)
	}
	if _, err := Delete(testService); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadMeta(testService); !errors.Is(err, ErrNoMeta) {
		t.Fatalf("metadata survived delete: %v", err)
	}
}

func TestLoadStoredIgnoresEnv(t *testing.T) {
	withTempConfigDir(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	t.Cleanup(keyring.MockInit)
	t.Setenv(envClientID, "env-id")
	t.Setenv(envClientSecret, "env-secret")

	if _, err := Store(testService, testID, testSecret); err != nil {
		t.Fatal(err)
	}
	if id, _, _, err := Load(testService); err != nil || id != "env-id" {
		t.Fatalf("Load = %q, %v; want env credentials", id, err)
	}
	id, sec, backend, err := LoadStored(testService)
	if err != nil {
		t.Fatal(err)
	}
	if id != testID || sec != testSecret || backend != BackendFile {
		t.Fatalf("LoadStored = %q/%q/%s, want %q/%q/%s", id, sec, backend, testID, testSecret, BackendFile)
	}
}

func TestStoreRefusesFileFallbackWhenAsked(t *testing.T) {
	dir := withTempConfigDir(t)
	clearEnv(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	t.Cleanup(keyring.MockInit)
	t.Setenv(envRefuseFileCredential, "1")

	if _, err := Store(testService, testID, testSecret); err == nil {
		t.Fatal("Store succeeded, want refusal")
	}
	if _, err := os.Stat(dir + "/c1i/credentials"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("credentials dir exists after refusal: %v", err)
	}
}

func TestStoreRejectsInvalidRefuseValue(t *testing.T) {
	withTempConfigDir(t)
	clearEnv(t)
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)
	t.Cleanup(keyring.MockInit)
	t.Setenv(envRefuseFileCredential, "maybe")

	if _, err := Store(testService, testID, testSecret); err == nil {
		t.Fatal("Store succeeded, want an error for the invalid setting")
	}
}
