package keychain

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrNoMeta means no credential metadata was recorded for a service. Logins
// made before this file existed have none; the credential itself is still
// usable.
var ErrNoMeta = errors.New("no credential metadata")

// Meta is non-secret bookkeeping about a stored credential, written beside the
// file credential or in the config dir. It lets `auth status` report the
// credential's class and expiry, and `auth logout`/`auth rotate` name the
// personal client to revoke without a live lookup.
type Meta struct {
	ClientID string `json:"clientId"`
	ID       string `json:"id,omitempty"`
	Kind     string `json:"kind,omitempty"`
	// Backend records where this credential was stored (keyring or file).
	// The keyring-at-start guard must not treat file metadata as an
	// unreachable keyring copy.
	Backend string `json:"backend,omitempty"`
	// KeyringResidual records that the file fallback could not remove an
	// older keyring copy. Logout must not delete the file/metadata while that
	// copy is unreachable, or the old credential reappears when the keyring
	// recovers.
	KeyringResidual bool `json:"keyringResidual,omitempty"`
	// FileResidual records that a keyring store could not remove an older
	// file copy. LoadStored must not fall back to that known-stale file when
	// the keyring is later unavailable.
	FileResidual    bool     `json:"fileResidual,omitempty"`
	Scopes          []string `json:"scopes,omitempty"`
	ExpiresTime     string   `json:"expiresTime,omitempty"`
	RequestedExpiry string   `json:"requestedExpiry,omitempty"`
	CreatedAt       string   `json:"createdAt,omitempty"`
}

// MetaKind values. A browser login creates a personal client; --client-id
// stores a credential c1i did not create and cannot revoke.
const (
	MetaKindPersonalClient = "personal_client"
	MetaKindProvided       = "provided"
)

// MetaPath returns the path metadata is stored at for service. It is a
// sibling of the file credential, so a keyring login still records metadata
// in the config dir; the contents are non-secret.
func MetaPath(service string) (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "c1i", "credentials", "meta", sanitizeService(service)+".json"), nil
}

// StoreMeta writes metadata atomically with 0600 permissions.
func StoreMeta(service string, m Meta) error {
	p, err := MetaPath(service)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("creating credentials dir: %w", err)
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".tmp-*")
	if err != nil {
		return fmt.Errorf("creating metadata temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("setting metadata temp file permissions: %w", err)
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing metadata: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing metadata temp file: %w", err)
	}
	if err := os.Rename(tmpName, p); err != nil {
		return fmt.Errorf("finalizing metadata: %w", err)
	}
	return nil
}

// LoadMeta reads metadata for service. ErrNoMeta means none was recorded.
func LoadMeta(service string) (Meta, error) {
	p, err := MetaPath(service)
	if err != nil {
		return Meta{}, err
	}
	b, err := os.ReadFile(p) // #nosec G304 -- service is sanitized before the join
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Meta{}, ErrNoMeta
		}
		return Meta{}, fmt.Errorf("reading credential metadata: %w", err)
	}
	var m Meta
	if err := json.Unmarshal(b, &m); err != nil {
		return Meta{}, fmt.Errorf("parsing credential metadata: %w", err)
	}
	return m, nil
}

// DeleteMeta removes metadata for service. A missing file is not an error.
func DeleteMeta(service string) error {
	p, err := MetaPath(service)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("deleting credential metadata: %w", err)
	}
	return nil
}
