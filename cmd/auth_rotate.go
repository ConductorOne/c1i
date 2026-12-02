package cmd

import (
	"fmt"
	"os"

	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/spf13/cobra"
)

var authRotateCmd = &cobra.Command{
	Use:   "rotate",
	Short: "Replace the stored credential with a newly created one",
	Long: `Create a new browser-login credential, store it, and revoke the previous
personal client c1i created. The new credential expires after 30 days by
default (--expires, or --no-expiry for an offline install).

Rotation is the recovery path for a credential that may have leaked and the
normal way to extend one that is about to expire. It needs a browser; the
previous credential stays active until the new one is stored, and a failed
revoke leaves it active and exits non-zero.

--dry-run is rejected (exit 2): a rotation cannot be previewed.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if dryRunActive() {
			return &usageError{fmt.Errorf("--dry-run is unsupported for auth rotate: it cannot preview creating and revoking credentials")}
		}
		scope, err := loginScopeFromFlags(cmd)
		if err != nil {
			return err
		}
		if scope.choose && !isTerminal() {
			return &usageError{fmt.Errorf("--choose-roles needs an interactive terminal; pass --scoped-role instead")}
		}
		baseURL, err := GetBaseURL()
		if err != nil {
			return err
		}
		if baseURL == "" {
			return &usageError{fmt.Errorf("url is required: set --url flag, C1I_URL env var, or url in ~/.c1i.yaml")}
		}
		warnPartialEnvCredentials(cmd)
		noteEnvCredentials(cmd)

		previousClientID := storedClientID(baseURL)
		previousMeta, _, havePreviousMeta := storedMeta(baseURL)

		expires, err := credentialExpiry(cmd)
		if err != nil {
			return err
		}
		in := newLineReader(os.Stdin)
		if !scope.requested() && isTerminal() {
			if scope.choose, err = askToChooseRoles(cmd, in); err != nil {
				return err
			}
		}

		leftover, err := loginWithBrowser(cmd, in, baseURL, scope, expires)
		if err != nil {
			return joinLeftover(err, leftover)
		}
		if previousClientID == "" {
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "No previous credential was stored; nothing to revoke."); err != nil {
				return wrapOutputErr(err)
			}
			return leftover
		}
		if err := revokePreviousCredential(cmd, baseURL, previousClientID, previousMeta, havePreviousMeta); err != nil {
			return err
		}
		return leftover
	},
}

// revokePreviousCredential deletes the personal client a rotation replaced.
// Runs with the new credential already stored; a failure leaves the old
// credential active and is reported, never silently ignored.
func revokePreviousCredential(cmd *cobra.Command, baseURL, previousClientID string, previousMeta keychain.Meta, havePreviousMeta bool) error {
	newID, newSecret, ok := storedCreds(baseURL)
	if !ok {
		return fmt.Errorf("the new credential was stored but could not be read back to revoke the previous one (client id %s)", printable(previousClientID))
	}
	c, err := newCredentialClient(cmd, baseURL, newID, newSecret)
	if err != nil {
		return fmt.Errorf("the new credential was stored, but using it to revoke the previous one failed: %w", err)
	}
	previousID := ""
	if havePreviousMeta && previousMeta.ClientID == previousClientID && previousMeta.Kind == keychain.MetaKindPersonalClient {
		previousID = previousMeta.ID
	}
	if previousID == "" {
		previousID, err = findPersonalClientID(cmd.Context(), c, previousClientID)
		if err != nil {
			return fmt.Errorf("the new credential is stored, but the previous one (client id %s) could not be looked up: %w; delete it under personal clients in C1.ai", printable(previousClientID), err)
		}
	}
	if previousID == "" {
		notice(cmd, noticeInfo, fmt.Sprintf("The previous credential (client id %s) is still active and no matching personal client was found; delete it in C1.ai if it was created there.", printable(previousClientID)), nil)
		return nil
	}
	if err := deletePersonalClient(cmd.Context(), c, previousID); err != nil {
		return fmt.Errorf("the new credential is stored, but the previous one (%s) was not revoked: %w; delete it under personal clients in C1.ai", printable(previousID), err)
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Revoked the previous C1 personal client %s.\n", printable(previousID)); err != nil {
		return wrapOutputErr(err)
	}
	return nil
}

func init() {
	authRotateCmd.Flags().Bool("choose-roles", false, "Choose the new credential's roles from a menu after approval (needs a terminal)")
	addRepeatableStringFlag(authRotateCmd, "scoped-role", "Restrict the new credential to a role, by name (e.g. basic-user) or ID (repeatable)")
	authRotateCmd.Flags().String("expires", defaultCredentialExpiry, "Lifetime of the new credential (720h, 30d, or none); default 30 days")
	authRotateCmd.Flags().Bool("no-expiry", false, "Create the new credential without an expiry (not recommended)")
	authCmd.AddCommand(authRotateCmd)
}
