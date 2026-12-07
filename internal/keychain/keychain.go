// Package keychain stores and retrieves C1 API credentials. It tries three
// backends, in order: environment variables (read-only), the OS keyring
// (Keychain on macOS, Credential Manager on Windows, Secret Service on
// Linux), and a 0600 file under os.UserConfigDir(). The file backend is used
// when the OS keyring is unavailable — typical on headless Linux servers,
// containers, CI runners, and WSL without a desktop environment.
package keychain

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zalando/go-keyring"

	"github.com/ConductorOne/c1i/internal/envbool"
)

// Backend identifies where credentials were read from or written to.
type Backend string

const (
	BackendEnv     Backend = "env"
	BackendKeyring Backend = "keyring"
	BackendFile    Backend = "file"
)

const (
	envClientID     = "C1I_CLIENT_ID"
	envClientSecret = "C1I_CLIENT_SECRET" // #nosec G101 -- env var name, not a credential value

	// envRefuseFileCredential makes a missing OS keyring a hard failure instead
	// of a silent fall back to the 0600 file store. Opt-in: headless Linux,
	// containers and CI have no keyring and rely on the file store.
	envRefuseFileCredential = "C1I_REFUSE_FILE_CREDENTIAL" // #nosec G101 -- env var name, not a credential value

	acctClientID     = "client_id"
	acctClientSecret = "client_secret"
)

// ErrNoCredentials indicates the file backend has no stored credential for a
// service. It lets Load tell "never logged in" (file store genuinely empty)
// apart from "credential exists in the keyring but the keyring is currently
// unreachable" — loadFile's error text alone can't be classified with
// errors.Is, so it wraps this sentinel.
var ErrNoCredentials = errors.New("no credentials found")

// ErrKeyringUnavailable marks LoadStored falling back from an OS keyring that
// is currently unreachable. It is distinct from ErrNoCredentials: a credential
// may exist in the keyring but be unreadable right now.
var ErrKeyringUnavailable = errors.New("OS keyring is unavailable")

// ErrInvalidRefuseFileCredential marks an unparsable
// C1I_REFUSE_FILE_CREDENTIAL value. It is a usage error, not a generic failure.
var ErrInvalidRefuseFileCredential = errors.New("invalid C1I_REFUSE_FILE_CREDENTIAL")

// ErrCorruptCredential marks a credential file that was read but cannot be
// used (unparseable or missing a field), as opposed to a store that cannot be
// read at all.
var ErrCorruptCredential = errors.New("unusable credential file")

// ErrPartialEnv means exactly one of C1I_CLIENT_ID/C1I_CLIENT_SECRET is set.
// Falling through to stored credentials would act as a different identity than
// the one the caller half-configured.
// ErrKeyringRequired is StoreKeyringOnly finding no usable keyring.
var ErrKeyringRequired = errors.New("the OS keyring is unavailable")

var ErrPartialEnv = errors.New("only one of " + envClientID + " and " + envClientSecret + " is set; set both or neither")

// Store persists credentials. Tries the OS keyring first; falls back to a
// 0600 file when no keyring is available. Env vars are never written.
// Returns the backend used so callers can inform the user. A failed Store
// leaves the previous credential and its metadata as they were; the old copies
// are removed only once the new credential is fully written.
func Store(service, clientID, clientSecret string) (Backend, error) {
	return store(service, clientID, clientSecret, true)
}

// StoreKeyringOnly is Store without the file fallback, for replacing a
// credential held in the keyring: a file copy would be shadowed by the old
// keyring copy once the keyring recovers. It fails with ErrKeyringRequired
// and leaves everything as it was.
func StoreKeyringOnly(service, clientID, clientSecret string) (Backend, error) {
	return store(service, clientID, clientSecret, false)
}

func store(service, clientID, clientSecret string, allowFile bool) (Backend, error) {
	refuse, err := refuseFileCredential()
	if err != nil {
		return "", err
	}
	// Try the keyring before deleting anything: a user who set
	// C1I_REFUSE_FILE_CREDENTIAL must not lose a working file credential to a
	// refused login.
	if err := storeKeyring(service, clientID, clientSecret); err == nil {
		// Record where the credential lives before removing the other copy.
		// If both the record and the cleanup fail, report the failure instead
		// of claiming a login whose credential the next command cannot find.
		recErr := recordBackend(service, clientID, BackendKeyring, false)
		_, delErr := deleteFile(service)
		if delErr != nil {
			// Mark the surviving file as stale so a later keyring outage
			// cannot silently fall back to the superseded credential.
			if markErr := recordBackendState(service, clientID, BackendKeyring, false, true); markErr != nil && recErr != nil {
				return BackendKeyring, fmt.Errorf("stored the credential in the OS keyring but could not record or remove the old file copy: %w", errors.Join(recErr, delErr, markErr))
			}
		}
		return BackendKeyring, nil
	} else if !isKeyringUnavailable(err) {
		return "", fmt.Errorf("storing in keyring: %w", err)
	} else if !allowFile {
		return "", fmt.Errorf("%w: %v", ErrKeyringRequired, err)
	}
	if refuse {
		return "", fmt.Errorf("no OS keyring is available and %s is set; refusing to store the credential in a 0600 file", envRefuseFileCredential)
	}

	// An older keyring copy cannot be deleted while the keyring is
	// unavailable. Decide the residual before writing the file: after the
	// write, loadFile would see the new credential instead of the old state.
	priorKeyring := false
	if m, err := LoadMeta(service); err == nil {
		priorKeyring = m.Backend == string(BackendKeyring) || m.KeyringResidual
		if m.Backend == "" && (m.ID != "" || m.Kind != "") {
			// Legacy metadata has no backend. A surviving file credential
			// means it was file-backed; no file before this store means the
			// previous credential could only have been in the keyring.
			if _, _, ferr := loadFile(service); errors.Is(ferr, ErrNoCredentials) {
				priorKeyring = true
			}
		}
	}
	// Keep the old file so a failed store can put it back.
	prevID, prevSecret, prevErr := loadFile(service)
	// The rename replaces any older file copy. Clearing the keyring copy after
	// is best-effort: the keyring is unavailable here, so it usually fails.
	if err := storeFile(service, clientID, clientSecret); err != nil {
		return "", err
	}
	recErr := recordBackend(service, clientID, BackendFile, priorKeyring)
	delErr := errors.Join(keyring.Delete(service, acctClientID), keyring.Delete(service, acctClientSecret))
	if priorKeyring && recErr == nil && delErr == nil {
		// The residual was cleared above only if the deletes succeed; they
		// did, so there is no keyring copy left.
		_ = recordBackend(service, clientID, BackendFile, false)
	}
	if recErr != nil && priorKeyring {
		// Without a keyring copy to protect, the file itself is the only
		// credential and the legacy keyring→file load path still finds it.
		// Roll back only when a residual keyring copy needs the record.
		if prevErr == nil {
			_ = storeFile(service, prevID, prevSecret)
		} else {
			_, _ = deleteFile(service)
		}
		return BackendFile, fmt.Errorf("stored the credential in the file store but could not record the keyring residual: %w", errors.Join(recErr, delErr))
	}
	return BackendFile, nil
}

// recordBackend writes the minimum metadata LoadStored needs to choose the
// right store. It preserves any richer metadata the caller wrote earlier.
func recordBackend(service, clientID string, backend Backend, residual bool) error {
	return recordBackendState(service, clientID, backend, residual, false)
}

func recordBackendState(service, clientID string, backend Backend, residual, fileResidual bool) error {
	m, err := LoadMeta(service)
	if err != nil {
		// Corrupt or unreadable metadata must not block a new credential:
		// overwrite it with a fresh record.
		m = Meta{}
	}
	if m.ClientID != "" && m.ClientID != clientID {
		// Ownership fields describe the old client; keeping them would make
		// the new credential look like it owns the old personal client.
		m.ID, m.Kind, m.Scopes, m.ExpiresTime, m.RequestedExpiry, m.CreatedAt = "", "", nil, "", "", ""
	}
	m.ClientID = clientID
	m.Backend = string(backend)
	m.KeyringResidual = residual
	m.FileResidual = fileResidual
	return StoreMeta(service, m)
}

// recordedBackend returns the backend recorded in metadata, if any. Metadata
// written by older versions has no backend and keeps the legacy keyring-first
// fallback.
func recordedBackend(service string) (Backend, bool) {
	m, err := LoadMeta(service)
	if err != nil || m.Backend == "" {
		return "", false
	}
	return Backend(m.Backend), true
}

// Load returns credentials for service. Precedence: env vars (both set; one
// alone is ErrPartialEnv), OS keyring, file fallback. Returns the backend used.
func Load(service string) (string, string, Backend, error) {
	id, sec := os.Getenv(envClientID), os.Getenv(envClientSecret)
	if id != "" && sec != "" {
		return id, sec, BackendEnv, nil
	}
	if envPartial(id, sec) {
		return "", "", "", ErrPartialEnv
	}
	return LoadStored(service)
}

// LoadStored returns the keyring or file credential for service, ignoring
// env-var credentials. Logout and rotate must act on the stored identity even
// when C1I_CLIENT_ID/C1I_CLIENT_SECRET select a different one.
func LoadStored(service string) (string, string, Backend, error) {
	// Metadata, when present, decides where the credential lives. Falling back
	// to the other store after a keyring/file switch would let a stale copy
	// shadow the credential the user just wrote.
	if backend, ok := recordedBackend(service); ok {
		switch backend {
		case BackendKeyring:
			id, sec, err := loadKeyring(service)
			if err == nil {
				return id, sec, BackendKeyring, nil
			}
			// Metadata can be stale after a failed metadata write or a store
			// switch. Fall back to a readable file rather than strand a
			// working credential; a healthy keyring still wins.
			if errors.Is(err, keyring.ErrNotFound) || isKeyringUnavailable(err) {
				if m, merr := LoadMeta(service); merr == nil && m.FileResidual {
					// A known-stale file copy must not stand in for the
					// keyring credential.
				} else if id, sec, ferr := loadFile(service); ferr == nil {
					return id, sec, BackendFile, nil
				}
			}
			if errors.Is(err, keyring.ErrNotFound) {
				return "", "", "", fmt.Errorf("the recorded credential is not in the OS keyring: %w", ErrNoCredentials)
			}
			if isKeyringUnavailable(err) {
				return "", "", "", fmt.Errorf("the recorded credential is in the OS keyring, which is unavailable now (%w; %w)", ErrKeyringUnavailable, err)
			}
			return "", "", "", fmt.Errorf("loading from keyring: %w", err)
		case BackendFile:
			id, sec, err := loadFile(service)
			if err == nil {
				return id, sec, BackendFile, nil
			}
			if errors.Is(err, ErrNoCredentials) {
				if m, merr := LoadMeta(service); merr == nil && m.KeyringResidual {
					return "", "", "", fmt.Errorf("the file credential for %s is missing, and the OS keyring still holds a superseded copy: %w", service, ErrNoCredentials)
				}
				id, sec, kerr := loadKeyring(service)
				if kerr == nil {
					return id, sec, BackendKeyring, nil
				}
				if isKeyringUnavailable(kerr) {
					return "", "", "", fmt.Errorf("no file credential is stored for %s, and the OS keyring is currently unavailable (%w; %w; %w)", service, ErrNoCredentials, ErrKeyringUnavailable, kerr)
				}
			}
			return "", "", "", err
		}
	}
	id, sec, keyringErr := loadKeyring(service)
	unavailable := false
	switch {
	case keyringErr == nil:
		return id, sec, BackendKeyring, nil
	case errors.Is(keyringErr, keyring.ErrNotFound):
		// Fall through to file: nothing was ever stored.
	case isKeyringUnavailable(keyringErr):
		// Fall through to file, but remember why: a credential may exist in
		// the keyring and simply be unreachable right now. If the file store
		// also comes up empty, that distinction changes what we tell the user.
		unavailable = true
	default:
		return "", "", "", fmt.Errorf("loading from keyring: %w", keyringErr)
	}

	id, sec, fileErr := loadFile(service)
	if fileErr != nil {
		if unavailable && errors.Is(fileErr, ErrNoCredentials) {
			return "", "", "", fmt.Errorf(
				"no credentials found for %s in the file store, and the OS keyring is currently unavailable (%w; %w; %w) — "+
					"if a credential was saved to the keyring earlier, it is unreachable until the keyring is "+
					"available again; running 'c1i auth login' now stores a new credential in the file store, "+
					"not the keyring",
				service, ErrNoCredentials, ErrKeyringUnavailable, keyringErr)
		}
		return "", "", "", fileErr
	}
	return id, sec, BackendFile, nil
}

// StoredClientID returns the client id saved in the keyring or file store,
// ignoring env-var credentials, which are never stored.
// It returns "" when nothing is stored.
func StoredClientID(service string) string {
	if backend, ok := recordedBackend(service); ok {
		switch backend {
		case BackendKeyring:
			id, _, err := loadKeyring(service)
			if err == nil {
				return id
			}
			if m, merr := LoadMeta(service); merr != nil || !m.FileResidual {
				if fid, _, ferr := loadFile(service); ferr == nil {
					return fid
				}
			}
			// The keyring may be temporarily unreachable; the metadata still
			// names the credential, which lets login/rotate revoke it later.
			if isKeyringUnavailable(err) {
				if m, merr := LoadMeta(service); merr == nil {
					return m.ClientID
				}
			}
			return ""
		case BackendFile:
			id, _, err := loadFile(service)
			if err == nil {
				return id
			}
			if errors.Is(err, ErrNoCredentials) {
				if m, merr := LoadMeta(service); merr == nil && m.KeyringResidual {
					return ""
				}
				if kid, _, kerr := loadKeyring(service); kerr == nil {
					return kid
				}
			}
			return ""
		}
	}
	if id, _, err := loadKeyring(service); err == nil {
		return id
	} else if isKeyringUnavailable(err) {
		if m, merr := LoadMeta(service); merr == nil && m.ClientID != "" {
			return m.ClientID
		}
	}
	if id, _, err := loadFile(service); err == nil {
		return id
	}
	return ""
}

// Delete removes credentials from every writable backend (keyring + file).
// Env vars are not touched. Best-effort: missing entries are not errors.
// Keyring delete errors are swallowed (the entry may simply not exist or the
// keyring may be unavailable); file errors are surfaced because they indicate
// a local FS problem the caller should know about. The returned bool reports
// whether anything was actually removed, so callers can distinguish a real
// logout from a no-op.
func Delete(service string) (bool, error) {
	m, merr := LoadMeta(service)
	idErr := keyring.Delete(service, acctClientID)
	secErr := keyring.Delete(service, acctClientSecret)
	keyringGone := (idErr == nil || errors.Is(idErr, keyring.ErrNotFound)) && (secErr == nil || errors.Is(secErr, keyring.ErrNotFound))
	legacyKeyring := false
	if merr == nil && m.Backend == "" && m.ClientID != "" {
		// Metadata from older c1i has no backend. With no file credential,
		// the recorded credential can only be in the keyring.
		if _, _, ferr := loadFile(service); errors.Is(ferr, ErrNoCredentials) {
			legacyKeyring = true
		}
	}
	if !keyringGone && (m.Backend == string(BackendKeyring) || m.KeyringResidual || legacyKeyring) {
		return false, fmt.Errorf("the OS keyring is unavailable and still holds a credential copy: %w", ErrKeyringUnavailable)
	}
	removed := idErr == nil
	if secErr == nil {
		removed = true
	}
	fileRemoved, err := deleteFile(service)
	if metaErr := DeleteMeta(service); metaErr != nil && err == nil {
		err = metaErr
	}
	return removed || fileRemoved, err
}

// CanRemove reports whether Delete can clear the recorded keyring copy for
// service right now. Logout checks it before revoking a personal client, so a
// refusal cannot leave a revoked client stored.
func CanRemove(service string) error {
	m, err := LoadMeta(service)
	if err != nil {
		return nil
	}
	keyringNeeded := m.Backend == string(BackendKeyring) || m.KeyringResidual
	if m.Backend == "" && m.ClientID != "" {
		if _, _, ferr := loadFile(service); errors.Is(ferr, ErrNoCredentials) {
			keyringNeeded = true
		}
	}
	if !keyringNeeded {
		return nil
	}
	if _, _, kerr := loadKeyring(service); kerr == nil || errors.Is(kerr, keyring.ErrNotFound) {
		return nil
	}
	return fmt.Errorf("the OS keyring is unavailable and still holds a credential copy: %w", ErrKeyringUnavailable)
}

// EnvClientID returns C1I_CLIENT_ID, which selects the credential in use when
// both env vars are set.
func EnvClientID() string { return os.Getenv(envClientID) }

// DeleteFile removes only the file-backend credential for service, leaving its
// keyring entry and metadata.
func DeleteFile(service string) (bool, error) { return deleteFile(service) }

func envPartial(id, sec string) bool { return (id != "") != (sec != "") }

// refuseFileCredential reports whether the user forbade the file fallback.
// An unparseable value is a hard error at the store, not a silent false.
func refuseFileCredential() (bool, error) {
	v := os.Getenv(envRefuseFileCredential)
	if v == "" {
		return false, nil
	}
	b, err := envbool.Parse(v)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrInvalidRefuseFileCredential, err)
	}
	return b, nil
}

// EnvCredentialsPartial reports whether exactly one credential env var is set,
// the state Load rejects with ErrPartialEnv.
func EnvCredentialsPartial() bool {
	return envPartial(os.Getenv(envClientID), os.Getenv(envClientSecret))
}

// EnvCredentialsSet reports whether both credential env vars are set. When they
// are, Load uses them regardless of keyring/file contents, and Delete cannot
// remove them — so callers (e.g. logout) can warn the user accordingly.
func EnvCredentialsSet() bool {
	return os.Getenv(envClientID) != "" && os.Getenv(envClientSecret) != ""
}

// FilePath returns the path the file backend uses for service, even if no
// file currently exists. Useful for telling the user where credentials were
// written when the keyring was unavailable.
func FilePath(service string) (string, error) {
	return filePath(service)
}

// GetSecret reads a non-credential secret from the OS keyring. Internal
// packages use it for short-lived secrets that share the same keychain policy
// as C1 credentials.
func GetSecret(service, account string) (string, error) {
	return keyring.Get(service, account)
}

// SetSecret stores a non-credential secret in the OS keyring.
func SetSecret(service, account, value string) error {
	return keyring.Set(service, account, value)
}

// DeleteSecret removes a non-credential secret from the OS keyring.
func DeleteSecret(service, account string) error {
	return keyring.Delete(service, account)
}

// IsUnavailable reports whether an OS-keyring error warrants falling back to
// the secured file store (for example, a headless Linux host without Secret
// Service). Other keyring failures should not silently downgrade storage.
func IsUnavailable(err error) bool {
	return isKeyringUnavailable(err)
}

// IsNotFound reports whether an OS-keyring lookup found no entry.
func IsNotFound(err error) bool {
	return errors.Is(err, keyring.ErrNotFound)
}

// keyringGet and keyringSet are vars so tests can fail one call.
var (
	keyringGet = keyring.Get
	keyringSet = keyring.Set
)

// storeKeyring writes the id/secret pair. If the secret write fails, the id
// is put back as it was, so a half-written pair never replaces a whole one.
func storeKeyring(service, clientID, clientSecret string) error {
	prevID, prevErr := keyringGet(service, acctClientID)
	if prevErr != nil && !errors.Is(prevErr, keyring.ErrNotFound) {
		// The previous id cannot be put back, so don't overwrite it.
		return prevErr
	}
	if err := keyringSet(service, acctClientID, clientID); err != nil {
		return err
	}
	if err := keyringSet(service, acctClientSecret, clientSecret); err != nil {
		if prevErr == nil {
			_ = keyringSet(service, acctClientID, prevID)
		} else {
			_ = keyring.Delete(service, acctClientID)
		}
		return err
	}
	return nil
}

func loadKeyring(service string) (string, string, error) {
	id, err := keyring.Get(service, acctClientID)
	if err != nil {
		return "", "", err
	}
	sec, err := keyring.Get(service, acctClientSecret)
	if err != nil {
		return "", "", err
	}
	return id, sec, nil
}

// isKeyringUnavailable reports whether err indicates the OS has no usable
// keyring backend (no D-Bus session, no Secret Service provider, etc.) — as
// opposed to a real failure like a corrupt entry. Linux is the messy case:
// go-keyring returns ErrUnsupportedPlatform in some versions but bubbles up
// raw D-Bus errors in others, so we also string-match the well-known cases.
func isKeyringUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, keyring.ErrUnsupportedPlatform) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "org.freedesktop.secrets") ||
		strings.Contains(msg, "Cannot autolaunch D-Bus") ||
		strings.Contains(msg, "DBUS_SESSION_BUS_ADDRESS") ||
		strings.Contains(msg, "dbus-launch") ||
		strings.Contains(msg, "no usable backend")
}

type fileCreds struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// ConfigDir is os.UserConfigDir, refusing a relative result: a relative HOME
// or %AppData% would put credentials and tokens under the working directory.
func ConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locating config dir: %w", err)
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("locating config dir: %q is not an absolute path", dir)
	}
	return dir, nil
}

func filePath(service string) (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "c1i", "credentials", sanitizeService(service)+".json"), nil
}

// sanitizeService maps a service name (e.g. "c1i/example.conductor.one") to a
// safe filename component. Service names originate from a parsed URL host so
// in practice contain only letters/digits/dots/hyphens plus the "c1i/" prefix,
// but we strip path separators and ".." defensively to keep the file under
// the credentials directory regardless of caller input.
func sanitizeService(s string) string {
	r := strings.NewReplacer(
		string(filepath.Separator), "_",
		"/", "_",
		"\\", "_",
		":", "_",
		"..", "_",
	)
	return r.Replace(s)
}

func storeFile(service, clientID, clientSecret string) error {
	p, err := filePath(service)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("creating credentials dir: %w", err)
	}
	b, err := json.Marshal(fileCreds{ClientID: clientID, ClientSecret: clientSecret}) // #nosec G117 -- serializing for the 0600 credentials file, not logging or a response
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".tmp-*")
	if err != nil {
		return fmt.Errorf("creating credential temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("setting credential temp file permissions: %w", err)
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing credentials: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing credential temp file: %w", err)
	}
	if err := os.Rename(tmpName, p); err != nil {
		return fmt.Errorf("finalizing credentials: %w", err)
	}
	return nil
}

func loadFile(service string) (string, string, error) {
	p, err := filePath(service)
	if err != nil {
		return "", "", err
	}
	b, err := os.ReadFile(p) // #nosec G304 -- service derives from --url, but sanitizeService strips path-traversal characters before the join
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", fmt.Errorf("%w for %s: run 'c1i auth login'", ErrNoCredentials, service)
		}
		return "", "", fmt.Errorf("reading credentials: %w", err)
	}
	var c fileCreds
	if err := json.Unmarshal(b, &c); err != nil {
		return "", "", fmt.Errorf("%w: parsing credentials: %w", ErrCorruptCredential, err)
	}
	if c.ClientID == "" || c.ClientSecret == "" {
		return "", "", fmt.Errorf("%w: credentials file %s is incomplete", ErrCorruptCredential, p)
	}
	return c.ClientID, c.ClientSecret, nil
}

// deleteFile removes the file-backend credential for service. The returned
// bool reports whether a file was actually removed (false if none existed).
func deleteFile(service string) (bool, error) {
	p, err := filePath(service)
	if err != nil {
		return false, err
	}
	if err := os.Remove(p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("deleting credentials: %w", err)
	}
	return true, nil
}

// FileCredentialRefused reports whether a login must fail before it starts:
// the user forbade the file fallback and no OS keyring is usable.
func FileCredentialRefused() (bool, error) {
	refuse, err := refuseFileCredential()
	if err != nil || !refuse {
		return false, err
	}
	_, getErr := keyring.Get("c1i/__preflight__", "preflight")
	if getErr == nil || errors.Is(getErr, keyring.ErrNotFound) {
		return false, nil
	}
	if isKeyringUnavailable(getErr) {
		return true, nil
	}
	return false, fmt.Errorf("checking the OS keyring: %w", getErr)
}
