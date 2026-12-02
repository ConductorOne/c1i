package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/ConductorOne/c1i/internal/login"
	"github.com/spf13/cobra"
)

// storedMeta returns the first credential metadata recorded across a tenant's
// key aliases, and the service name it was found under.
func storedMeta(baseURL string) (keychain.Meta, string, bool) {
	for _, service := range config.KeychainServices(baseURL) {
		if m, err := keychain.LoadMeta(service); err == nil {
			return m, service, true
		}
	}
	return keychain.Meta{}, "", false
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
		notice(cmd, noticeInfo, fmt.Sprintf("Warning: the credential was stored but its metadata could not be written (%v); 'c1i auth status' will not show its expiry and 'c1i auth logout' may not revoke it", err), nil)
	}
}

// storedCreds returns the keyring or file credential for baseURL, ignoring
// env-var credentials so logout/rotate act on the stored identity.
func storedCreds(baseURL string) (string, string, bool) {
	for _, service := range config.KeychainServices(baseURL) {
		if id, sec, _, err := keychain.LoadStored(service); err == nil && id != "" {
			return id, sec, true
		}
	}
	return "", "", false
}

// personalClientRow is the subset of a personal client the CLI needs.
type personalClientRow struct {
	ID       string `json:"id"`
	ClientID string `json:"clientId"`
}

// listPersonalClients pages through the caller's own personal clients.
func listPersonalClients(ctx context.Context, c *client.Client) ([]personalClientRow, error) {
	spec := pageSpec[personalClientRow]{
		Route: "GET /api/v1/iam/personal_clients",
		Fetch: getPage(ctx, "/api/v1/iam/personal_clients", nil),
		Parse: parseList[personalClientRow],
		ID:    func(r personalClientRow) string { return r.ID },
	}
	return collectPages(c, spec)
}

// findPersonalClientID resolves a stored client id to the personal client's
// resource id, for credentials recorded before metadata existed.
func findPersonalClientID(ctx context.Context, c *client.Client, clientID string) (string, error) {
	clients, err := listPersonalClients(ctx, c)
	if err != nil {
		return "", err
	}
	for _, pc := range clients {
		if pc.ClientID == clientID {
			return pc.ID, nil
		}
	}
	return "", nil
}
