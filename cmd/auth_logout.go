package cmd

import (
	"errors"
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
Logout also revokes the personal client c1i created at login. A credential
stored by an older c1i (or supplied with --client-id) has no recorded owner,
so it is left alone with a warning; delete it under personal clients in C1.ai.
If the revoke fails, nothing is removed and logout exits with the API error's
code; rerun it, or revoke the client in C1.ai and then log out. A personal
client the credential cannot find (404) is kept, and logout exits 4: check it
in C1.ai. An expired or deleted credential (its token request answers 400
invalid_client or 401) is removed as already invalid. The client C1I_CLIENT_ID
names is not revoked; its stored copy is removed with a note.
With no stored credential, logout prints "No stored credentials to remove" and
exits 0 when the file store is readable. If the OS keyring is unavailable and
the file store is empty, it exits 1: it cannot rule out an unreachable keyring
credential and will not claim a logout it could not perform.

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
		removeUnusableAliases(cmd, baseURL)
		// Revoke before deleting: revokeStoredCredentials reads the stored
		// identity and ignores env credentials.
		identities, err := storedIdentities(baseURL)
		if err != nil {
			// A keyring that is temporarily unavailable must not hide usable
			// file-backed credentials, but it must still block a logout that
			// has nothing else to act on.
			if len(identities) == 0 || !errors.Is(err, keychain.ErrKeyringUnavailable) {
				return fmt.Errorf("logout: %w", err)
			}
			notice(cmd, noticeInfo, "Warning: the OS keyring is unavailable; continuing with file-backed credentials", nil)
		}
		// Refuse before revoking if a residual keyring copy cannot be cleared:
		// otherwise logout would delete the client but leave its dead
		// credential stored behind the refusal.
		for _, service := range config.KeychainServices(baseURL) {
			if err := keychain.CanRemove(service); err != nil {
				return fmt.Errorf("logout: %w", err)
			}
		}
		revoke := revokeStoredCredentials(cmd, baseURL, identities)
		out := cmd.OutOrStdout()
		if revoke.err != nil {
			// Keep the credential and its metadata so a rerun can still
			// revoke it.
			revokeErr := &logoutRevokeError{ids: revoke.failed, selfDeleteDenied: revoke.selfDeleteDenied, err: revoke.err}
			for _, id := range revoke.revoked {
				if _, err := fmt.Fprintf(out, "Revoked the C1 personal client %s.\n", printable(id)); err != nil {
					return errors.Join(appliedAfter("logout revoked a personal client", wrapOutputErr(err)), revokeErr)
				}
			}
			return revokeErr
		}
		for _, identity := range identities {
			client.ClearCachedTokenFor(baseURL, identity.clientID, identity.clientSecret)
		}
		client.ClearCachedToken(baseURL)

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

		// A write that fails once something was removed or revoked is applied.
		outErr := func(err error) error {
			if removed || len(revoke.revoked) > 0 {
				return appliedAfter("logout removed or revoked the credential", wrapOutputErr(err))
			}
			return wrapOutputErr(err)
		}
		if removed {
			if _, err := fmt.Fprintf(out, "Removed credentials for %s.\n", baseURL); err != nil {
				return outErr(err)
			}
		} else {
			if _, err := fmt.Fprintf(out, "No stored credentials to remove for %s.\n", baseURL); err != nil {
				return outErr(err)
			}
		}
		for _, id := range revoke.revoked {
			if _, err := fmt.Fprintf(out, "Revoked the C1 personal client %s.\n", printable(id)); err != nil {
				return outErr(err)
			}
		}
		for _, id := range revoke.invalid {
			if _, err := fmt.Fprintf(out, "Note: C1.ai no longer accepts the credential for personal client %s (it was already invalid: expired or deleted), so there was nothing to revoke.\n", printable(id)); err != nil {
				return outErr(err)
			}
		}
		for _, id := range revoke.envKept {
			if _, err := fmt.Fprintf(out, "Note: C1I_CLIENT_ID uses personal client %s, so c1i did not revoke it; it is still active in C1.ai.\n", printable(id)); err != nil {
				return outErr(err)
			}
		}
		if revoke.provided {
			notice(cmd, noticeInfo, "Warning: the stored credential was provided with --client-id; c1i cannot revoke it. Delete it under personal clients in C1.ai if needed", nil)
		}
		if keychain.EnvCredentialsSet() {
			if _, err := fmt.Fprintln(out, "Note: C1I_CLIENT_ID/C1I_CLIENT_SECRET are still set in your environment and take precedence; unset them to fully log out."); err != nil {
				return outErr(err)
			}
		}
		return nil
	},
}

func init() {
	markChangesState(authLogoutCmd)
	authCmd.AddCommand(authLogoutCmd)
}
