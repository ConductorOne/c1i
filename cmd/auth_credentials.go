package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/ConductorOne/c1i/internal/login"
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
		id, sec, _, err := keychain.LoadStored(service)
		if err != nil {
			// A readable store with no credential is normal; an unreachable
			// keyring is not, and must not make logout claim there was nothing.
			if !errors.Is(err, keychain.ErrNoCredentials) && firstErr == nil {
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
		})
	}
	return out, firstErr
}

// firstStoredIdentity returns the first alias holding a credential.
func firstStoredIdentity(baseURL string) (storedIdentity, bool, error) {
	ids, err := storedIdentities(baseURL)
	if len(ids) == 0 {
		return storedIdentity{}, false, err
	}
	return ids[0], true, err
}

// rememberCredential records non-secret metadata beside the stored credential.
// It is best-effort: a credential that works is not thrown away because the
// metadata file could not be written, but the user is told what is missing.
func rememberCredential(cmd *cobra.Command, baseURL string, creds *login.Credentials, kind string) {
	m := keychain.Meta{
		ClientID:    creds.ClientID,
		ID:          creds.ID,
		Kind:        kind,
		Scopes:      creds.ScopedRoles,
		ExpiresTime: creds.ExpiresTime,
	}
	if kind == keychain.MetaKindPersonalClient {
		m.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := keychain.StoreMeta(config.KeychainService(baseURL), m); err != nil {
		notice(cmd, noticeInfo, fmt.Sprintf("Warning: the credential was stored but its metadata could not be written (%v); 'c1i auth status' will not show its expiry and 'c1i auth logout' will not revoke it", err), nil)
	}
}

// personalClientMatches reports whether id is a personal client whose clientId
// is clientID. It refuses to delete on a stale or tampered metadata record.
func personalClientMatches(ctx context.Context, c *client.Client, id, clientID string) (exists, matches bool, err error) {
	data, err := c.Get(ctx, client.Path("/api/v1/iam/personal_clients/%s", id), nil)
	if err != nil {
		if exitCode(err) == exitNotFound {
			return false, false, nil
		}
		return false, false, err
	}
	var resp struct {
		Client struct {
			ClientID  string          `json:"clientId"`
			DeletedAt json.RawMessage `json:"deletedAt"`
		} `json:"client"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return false, false, &nonJSONResponseError{fmt.Errorf("personal client response: %w", err)}
	}
	if isRevokedAt(resp.Client.DeletedAt) {
		// Deletion is a soft delete: a revoked client stays readable with
		// deletedAt set, so treat it as already gone.
		return false, false, nil
	}
	return true, resp.Client.ClientID == clientID, nil
}

// revokeStoredCredentials deletes the personal clients c1i recorded as its own.
// A credential supplied with --client-id is not c1i's to revoke, and one with
// no metadata (created before metadata existed) is left alone with a warning.
func revokeStoredCredentials(cmd *cobra.Command, baseURL string, identities []storedIdentity) (revoked []string, provided bool, err error) {
	seen := map[string]bool{}
	for _, id := range identities {
		switch {
		case !id.hasMeta:
			notice(cmd, noticeInfo, fmt.Sprintf("Warning: the stored credential (client id %s) has no recorded metadata, so c1i did not revoke it; delete it under personal clients in C1.ai if needed", printable(id.clientID)), nil)
			continue
		case id.meta.Kind == keychain.MetaKindProvided:
			provided = true
			continue
		case id.meta.Kind != keychain.MetaKindPersonalClient || !id.metaMatches() || id.meta.ID == "":
			notice(cmd, noticeInfo, fmt.Sprintf("Warning: the recorded metadata does not match the stored credential (client id %s), so c1i did not revoke it", printable(id.clientID)), nil)
			continue
		}
		if seen[id.meta.ID] {
			continue
		}
		seen[id.meta.ID] = true
		c, berr := newCredentialClient(cmd, baseURL, id.clientID, id.clientSecret)
		if berr != nil {
			err = errors.Join(err, berr)
			continue
		}
		exists, ok, oerr := personalClientMatches(cmd.Context(), c, id.meta.ID, id.clientID)
		if oerr != nil {
			err = errors.Join(err, fmt.Errorf("checking personal client %s: %w", printable(id.meta.ID), oerr))
			continue
		}
		if !exists {
			notice(cmd, noticeInfo, fmt.Sprintf("Warning: the recorded personal client %s was not found; assuming it is already revoked", printable(id.meta.ID)), nil)
			continue
		}
		if !ok {
			notice(cmd, noticeInfo, fmt.Sprintf("Warning: the recorded personal client %s does not match the stored credential, so c1i did not revoke it", printable(id.meta.ID)), nil)
			continue
		}
		if derr := deletePersonalClient(cmd.Context(), c, id.meta.ID); derr != nil {
			err = errors.Join(err, derr)
			continue
		}
		revoked = append(revoked, id.meta.ID)
	}
	return revoked, provided, err
}
