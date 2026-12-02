package cmd

import (
	"fmt"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/spf13/cobra"
)

var authLogoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Remove stored C1 credentials for the current URL",
	Long: `Remove credentials stored for the current C1 URL from both the OS
keyring and the file fallback, including older copies of the same tenant's
credentials (a :443 name, the legacy *.conductor.one short name).
Environment variables (C1I_CLIENT_ID, C1I_CLIENT_SECRET) are not affected.
--dry-run is rejected (exit 2): a logout cannot be previewed, and it deletes
the stored credential.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if dryRunActive() {
			return &usageError{fmt.Errorf("--dry-run is unsupported for auth logout (including via C1I_DRY_RUN): it cannot preview or suppress deleting a stored credential")}
		}
		baseURL, err := GetBaseURL()
		if err != nil {
			return err
		}
		warnPartialEnvCredentials(cmd)
		// Capture the stored identity before deleting it: LoadStored ignores
		// env credentials, so logout revokes what it actually stored.
		credID, credSecret, haveStored := storedCreds(baseURL)
		meta, _, haveMeta := storedMeta(baseURL)
		client.ClearCachedToken(baseURL)

		revokedID, provided, revokeErr := revokeStoredCredential(cmd, baseURL, credID, credSecret, haveStored, meta, haveMeta)

		// Every key the credentials may live under, or a fallback would log
		// the next command straight back in. One line, whichever were removed.
		removed := false
		var firstErr error
		for _, service := range config.KeychainServices(baseURL) {
			r, err := keychain.Delete(service)
			if err != nil && firstErr == nil {
				firstErr = err
			}
			removed = removed || r
		}
		if firstErr != nil {
			return fmt.Errorf("logout: %w", firstErr)
		}

		out := cmd.OutOrStdout()
		if removed {
			if _, err := fmt.Fprintf(out, "Removed credentials for %s.\n", baseURL); err != nil {
				return wrapOutputErr(err)
			}
		} else {
			if _, err := fmt.Fprintf(out, "No stored credentials to remove for %s.\n", baseURL); err != nil {
				return wrapOutputErr(err)
			}
		}
		if revokedID != "" {
			if _, err := fmt.Fprintf(out, "Revoked the C1 personal client %s.\n", printable(revokedID)); err != nil {
				return wrapOutputErr(err)
			}
		}
		if provided {
			if _, err := fmt.Fprintln(out, "Note: the stored credential was provided with --client-id; c1i cannot revoke it. Delete it under personal clients in C1.ai if needed."); err != nil {
				return wrapOutputErr(err)
			}
		}
		if keychain.EnvCredentialsSet() {
			if _, err := fmt.Fprintln(out, "Note: C1I_CLIENT_ID/C1I_CLIENT_SECRET are still set in your environment and take precedence; unset them to fully log out."); err != nil {
				return wrapOutputErr(err)
			}
		}
		if revokeErr != nil {
			return fmt.Errorf("local credentials were removed, but the C1 credential was not revoked: %w; delete it under personal clients in C1.ai", revokeErr)
		}
		return nil
	},
}

func init() {
	authCmd.AddCommand(authLogoutCmd)
}

// revokeStoredCredential deletes the personal client a stored credential names.
// A credential supplied with --client-id is not c1i's to revoke. For logins
// made before metadata existed, the personal client is looked up by client id.
func revokeStoredCredential(cmd *cobra.Command, baseURL, clientID, clientSecret string, haveStored bool, meta keychain.Meta, haveMeta bool) (revokedID string, provided bool, err error) {
	if !haveStored {
		return "", false, nil
	}
	if haveMeta && meta.Kind == keychain.MetaKindProvided {
		return "", true, nil
	}
	c, err := newCredentialClient(cmd, baseURL, clientID, clientSecret)
	if err != nil {
		if !haveMeta {
			notice(cmd, noticeInfo, fmt.Sprintf("Warning: could not check whether the stored credential is a personal client (%v); it was not revoked", err), nil)
			return "", false, nil
		}
		return "", false, err
	}
	id := ""
	if haveMeta && meta.Kind == keychain.MetaKindPersonalClient && meta.ClientID == clientID {
		id = meta.ID
	}
	if id == "" {
		if id, err = findPersonalClientID(cmd.Context(), c, clientID); err != nil {
			if !haveMeta {
				notice(cmd, noticeInfo, fmt.Sprintf("Warning: could not look up the stored credential among your personal clients (%v); it was not revoked", err), nil)
				return "", false, nil
			}
			return "", false, err
		}
	}
	if id == "" {
		return "", false, nil
	}
	if err := deletePersonalClient(cmd.Context(), c, id); err != nil {
		return "", false, err
	}
	return id, false, nil
}
