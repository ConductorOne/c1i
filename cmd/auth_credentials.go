package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/ConductorOne/c1i/internal/login"
	"github.com/ConductorOne/c1i/internal/tokensource"
	"github.com/spf13/cobra"
)

// storedIdentity is one stored credential plus the metadata recorded beside
// it. Metadata is read from the same key alias as the credential, so a stale
// meta from another alias can never be paired with this credential.
type storedIdentity struct {
	clientID     string
	clientSecret string
	meta         keychain.Meta
	hasMeta      bool
	backend      keychain.Backend
}

// metaMatches reports whether the recorded metadata describes this credential.
func (s storedIdentity) metaMatches() bool {
	return s.hasMeta && s.meta.ClientID == s.clientID
}

// storedIdentities returns every key alias that holds a stored credential.
// Env-var credentials are ignored: logout/rotate act on what c1i stored.
func storedIdentities(baseURL string) ([]storedIdentity, error) {
	var out []storedIdentity
	var firstErr error
	for _, service := range config.KeychainServices(baseURL) {
		id, sec, backend, err := keychain.LoadStored(service)
		if err != nil {
			// A readable store with no credential is normal; an unreachable
			// keyring is not, and must not make logout claim there was nothing.
			// An unusable alias file is not the credential in use, so it must
			// not block acting on the primary one.
			skip := (errors.Is(err, keychain.ErrNoCredentials) && !errors.Is(err, keychain.ErrKeyringUnavailable)) || errors.Is(err, keychain.ErrCorruptCredential)
			if !skip && firstErr == nil {
				firstErr = err
			}
			continue
		}
		if id == "" {
			continue
		}
		m, merr := keychain.LoadMeta(service)
		out = append(out, storedIdentity{
			clientID:     id,
			clientSecret: sec,
			meta:         m,
			hasMeta:      merr == nil,
			backend:      backend,
		})
	}
	return out, firstErr
}

// removeUnusableAliases deletes an alias key's unparseable or incomplete
// credential file, which storedIdentities skips, so it is not left behind.
// Only the file goes: the alias's metadata may belong to a keyring entry that
// is unreachable right now.
func removeUnusableAliases(cmd *cobra.Command, baseURL string) {
	for _, service := range config.KeychainServices(baseURL) {
		_, _, _, err := keychain.LoadStored(service)
		if !errors.Is(err, keychain.ErrCorruptCredential) {
			continue
		}
		if _, derr := keychain.DeleteFile(service); derr != nil {
			notice(cmd, noticeInfo, fmt.Sprintf("Warning: skipped an unusable stored credential for %s (%v) and could not remove it: %v", service, err, derr), nil)
			continue
		}
		notice(cmd, noticeInfo, fmt.Sprintf("Warning: removed an unusable stored credential for %s (%v)", service, err), nil)
	}
}

// envUses reports whether the env credential is clientID. C1I_CLIENT_ID alone
// is not usable, so then the stored copy is the only one that reaches it.
func envUses(clientID string) bool {
	return keychain.EnvCredentialsSet() && keychain.EnvClientID() == clientID
}

// firstStoredIdentity returns the first alias holding a credential.
//
// A keyring that is unavailable while the file store is empty is usually a
// no-previous-credential state (a headless first login). It is not when the
// config directory still holds metadata for this tenant: metadata lives
// outside the keyring, so its presence means a credential was stored and is
// currently unreachable. Login and rotate must fail rather than write a file
// copy that the recovering keyring would shadow.
func firstStoredIdentity(baseURL string) (storedIdentity, bool, error) {
	ids, err := storedIdentities(baseURL)
	if len(ids) == 0 {
		if errors.Is(err, keychain.ErrKeyringUnavailable) && storedKeyringMetaExists(baseURL) {
			return storedIdentity{}, false, err
		}
		if errors.Is(err, keychain.ErrNoCredentials) {
			return storedIdentity{}, false, nil
		}
		return storedIdentity{}, false, err
	}
	return ids[0], true, nil
}

// storedKeyringMetaExists reports whether any alias for baseURL records a
// credential that was stored in the OS keyring. File-backed metadata is not a
// reason to refuse: a file credential cannot shadow a keyring copy. Missing or
// unreadable metadata also does not block, so a stale metadata file cannot
// permanently lock a headless host out of login.
func storedKeyringMetaExists(baseURL string) bool {
	for _, service := range config.KeychainServices(baseURL) {
		m, err := keychain.LoadMeta(service)
		if err == nil && m.Backend == string(keychain.BackendKeyring) {
			return true
		}
	}
	return false
}

// keyringUnavailableLoginError explains the guard's only recovery: restore the
// keyring, or remove the metadata if it is stale. It deliberately does not tell
// the user to run "auth login", which this guard refuses.
func keyringUnavailableLoginError(baseURL string) error {
	path, err := keychain.MetaPath(config.KeychainService(baseURL))
	if err != nil {
		return fmt.Errorf("the OS keyring is unavailable and a stored credential is recorded; make the keyring available before logging in (a file copy would be shadowed when it recovers)")
	}
	return fmt.Errorf("the OS keyring is unavailable and a stored credential is recorded; make the keyring available before logging in (a file copy would be shadowed when it recovers), or delete %s if no keyring credential exists there", path)
}

// rememberCredential records non-secret metadata beside the stored credential.
// It is best-effort: a credential that works is not thrown away because the
// metadata file could not be written, but the user is told what is missing.
func rememberCredential(cmd *cobra.Command, baseURL string, creds *login.Credentials, kind string, backend keychain.Backend, requestedExpiry ...string) {
	m := keychain.Meta{
		ClientID:    creds.ClientID,
		ID:          creds.ID,
		Kind:        kind,
		Backend:     string(backend),
		Scopes:      creds.ScopedRoles,
		ExpiresTime: creds.ExpiresTime,
	}
	if len(requestedExpiry) > 0 {
		m.RequestedExpiry = requestedExpiry[0]
	}
	if kind == keychain.MetaKindPersonalClient {
		m.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := keychain.StoreMeta(config.KeychainService(baseURL), m); err != nil {
		notice(cmd, noticeInfo, fmt.Sprintf("Warning: the credential was stored but its metadata could not be written (%v); 'c1i auth status' will not show its expiry and 'c1i auth logout' will not revoke it", err), nil)
	}
}

// clientLookup is what a read of a recorded personal client found.
type clientLookup int

const (
	clientLive     clientLookup = iota
	clientDeleted               // readable with deletedAt set: already revoked
	clientNotFound              // 404: gone, or not visible to this caller
)

// lookupPersonalClient reads personal client id and reports whether its
// clientId is clientID. It refuses to delete on a stale or tampered metadata
// record.
func lookupPersonalClient(ctx context.Context, c *client.Client, id, clientID string) (state clientLookup, matches bool, err error) {
	data, err := c.Get(ctx, client.Path("/api/v1/iam/personal_clients/%s", id), nil)
	if err != nil {
		if exitCode(err) == exitNotFound {
			return clientNotFound, false, nil
		}
		return clientLive, false, err
	}
	var resp struct {
		Client struct {
			ClientID  string          `json:"clientId"`
			DeletedAt json.RawMessage `json:"deletedAt"`
		} `json:"client"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return clientLive, false, &nonJSONResponseError{fmt.Errorf("personal client response: %w", err)}
	}
	if isRevokedAt(resp.Client.DeletedAt) {
		// Deletion is a soft delete: a revoked client stays readable.
		return clientDeleted, false, nil
	}
	return clientLive, resp.Client.ClientID == clientID, nil
}

// revokeOutcome is what revokeStoredCredentials did. err holds only failures
// that leave the credential usable; one C1 no longer accepts is in invalid.
type revokeOutcome struct {
	revoked  []string
	invalid  []string
	failed   []string
	envKept  []string // personal clients C1I_CLIENT_ID still uses
	provided bool
	// selfDeleteDenied: a credential was refused deleting itself, as a
	// scoped one may be.
	selfDeleteDenied bool
	err              error
}

// credentialRejected reports whether err means C1 no longer accepts the
// credential itself: its token mint answered invalid_client (see
// TokenError.InvalidClient) or a request answered 401. Any other mint 400 or
// 403 (a WAF, an IP allow-list, invalid_scope) says nothing about the client.
func credentialRejected(err error) bool {
	var tokErr *tokensource.TokenError
	if errors.As(err, &tokErr) {
		return tokErr.InvalidClient()
	}
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnauthorized
}

// revokeStoredCredentials deletes the personal clients c1i recorded as its own.
// A credential supplied with --client-id is not c1i's to revoke, and one with
// no metadata (created before metadata existed) is left alone with a warning.
func revokeStoredCredentials(cmd *cobra.Command, baseURL string, identities []storedIdentity) revokeOutcome {
	var o revokeOutcome
	seen := map[string]bool{}
	fail := func(id storedIdentity, err error) {
		if credentialRejected(err) {
			o.invalid = append(o.invalid, id.meta.ID)
			return
		}
		o.failed = append(o.failed, id.meta.ID)
		o.err = errors.Join(o.err, err)
	}
	for _, id := range identities {
		switch {
		case !id.hasMeta:
			notice(cmd, noticeInfo, fmt.Sprintf("Warning: the stored credential (client id %s) has no recorded metadata, so c1i did not revoke it; delete it under personal clients in C1.ai if needed", printable(id.clientID)), nil)
			continue
		case id.meta.Kind == keychain.MetaKindProvided:
			o.provided = true
			continue
		case id.meta.Kind != keychain.MetaKindPersonalClient || !id.metaMatches() || id.meta.ID == "":
			notice(cmd, noticeInfo, fmt.Sprintf("Warning: the recorded metadata does not match the stored credential (client id %s), so c1i did not revoke it", printable(id.clientID)), nil)
			continue
		}
		if seen[id.meta.ID] {
			continue
		}
		seen[id.meta.ID] = true
		if envUses(id.clientID) {
			o.envKept = append(o.envKept, id.meta.ID)
			continue
		}
		c, berr := newCredentialClient(cmd, baseURL, id.clientID, id.clientSecret)
		if berr != nil {
			fail(id, berr)
			continue
		}
		state, ok, oerr := lookupPersonalClient(cmd.Context(), c, id.meta.ID, id.clientID)
		if oerr != nil {
			fail(id, fmt.Errorf("checking personal client %s: %w", printable(id.meta.ID), oerr))
			continue
		}
		switch state {
		case clientDeleted:
			notice(cmd, noticeInfo, fmt.Sprintf("Warning: the recorded personal client %s is deleted; assuming it is already revoked", printable(id.meta.ID)), nil)
			continue
		case clientNotFound:
			// The token mint just succeeded, so the client is live: a 404
			// says only that this credential cannot read it.
			fail(id, &refNotFoundError{msg: fmt.Sprintf("personal client %s could not be found with this credential; check it under personal clients in C1.ai", printable(id.meta.ID))})
			continue
		}
		if !ok {
			notice(cmd, noticeInfo, fmt.Sprintf("Warning: the recorded personal client %s does not match the stored credential, so c1i did not revoke it", printable(id.meta.ID)), nil)
			continue
		}
		if derr := deletePersonalClient(cmd.Context(), c, id.meta.ID); derr != nil {
			var apiErr *client.APIError
			if errors.As(derr, &apiErr) && apiErr.StatusCode == http.StatusForbidden {
				o.selfDeleteDenied = true
			}
			fail(id, derr)
			continue
		}
		o.revoked = append(o.revoked, id.meta.ID)
	}
	return o
}
