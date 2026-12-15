package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/spf13/cobra"
)

var authRotateCmd = &cobra.Command{
	Use:   "rotate",
	Short: "Replace the stored credential with a newly created one",
	Long: `Create a new browser-login credential, store it, and revoke the previous
personal client c1i created and recorded. The new credential expires after 30 days by
default (--expires, or --no-expiry for an offline install). After it is stored,
c1i prints the credential's expiry, or that it does not expire.

Rotation is the recovery path for a credential that may have leaked and the
normal way to extend one that is about to expire. It needs a browser; the
previous credential stays active until the new one is stored, and a failed
revoke leaves it active and exits non-zero.

--dry-run is rejected (exit 2): a rotation cannot be previewed.`,
	RunE: func(cmd *cobra.Command, args []string) (rerr error) {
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
		// Nothing has changed yet; the device-flow prompt fails a closed pipe.
		_ = noteEnvCredentials(cmd)
		if refused, err := keychain.FileCredentialRefused(); err != nil {
			return err
		} else if refused {
			return fmt.Errorf("no OS keyring is available and C1I_REFUSE_FILE_CREDENTIAL is set; refusing to start a login that cannot store the credential")
		}

		removeUnusableAliases(cmd, baseURL)
		previous, havePrevious, err := firstStoredIdentity(baseURL)
		previousUnknown := err != nil && errors.Is(err, keychain.ErrKeyringUnavailable)
		if err != nil {
			// The unreadable-keyring case returns a recorded identity, not an
			// error. Any error here is a real read failure (a corrupt or
			// unreadable store): rotating would leave its live client active
			// with no way to revoke it, so fail before creating anything.
			if errors.Is(err, keychain.ErrKeyringUnavailable) {
				notice(cmd, noticeInfo, fmt.Sprintf("Warning: the stored credential's keyring is unavailable (%v); c1i will rotate and store the new credential in the file store", err), nil)
			} else {
				return fmt.Errorf("reading the previous credential: %w", err)
			}
		}

		expires, err := credentialExpiry(cmd)
		if err != nil {
			return err
		}
		if expires == "" {
			notice(cmd, noticeInfo, "Warning: the new credential will not expire; prefer --expires for a bounded lifetime", nil)
		}
		in := newLineReader(os.Stdin)
		if !scope.requested() && isTerminal() {
			if scope.choose, err = askToChooseRoles(cmd, in); err != nil {
				return err
			}
		}

		keyringOnly := havePrevious && previous.backend == keychain.BackendKeyring && !previous.unreadable
		leftover, grant, err := loginWithBrowser(cmd, in, baseURL, scope, expires, keyringOnly)
		if err != nil {
			if grant.deviceToken == "" {
				return joinLeftover(err, leftover)
			}
			// The new credential is stored but reporting it failed: finish
			// the rotation, then report both.
			reportErr := err
			defer func() { rerr = errors.Join(reportErr, rerr) }()
		}
		if havePrevious {
			client.ClearCachedTokenFor(baseURL, previous.clientID, previous.clientSecret)
		}
		if !havePrevious {
			if previousUnknown {
				notice(cmd, noticeInfo, "Warning: no identifiable previous credential was stored; an older keyring credential may still be active. Check personal clients in C1.ai", nil)
				return leftover
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "No previous credential was stored; nothing to revoke."); err != nil {
				return joinLeftover(appliedAfter(newCredentialStored, wrapOutputErr(err)), leftover)
			}
			return leftover
		}
		if reason := rotateSkipReason(previous, true); reason != "" {
			notice(cmd, noticeInfo, fmt.Sprintf("The previous credential (client id %s) %s, so c1i did not revoke it; delete it under personal clients in C1.ai if needed", printable(previous.clientID), reason), nil)
			return leftover
		}

		if uses, err := envUsesPrevious(cmd, previous); uses {
			return joinLeftover(appliedAfter(newCredentialStored, err), leftover)
		}

		outcome, revokeLeftover, revokeErr := revokePreviousClient(cmd, baseURL, grant.deviceToken, previous)
		if revokeErr != nil {
			return joinLeftover(joinLeftover(fmt.Errorf("the new credential is stored, but the previous one (%s) was not revoked: %w; delete it under personal clients in C1.ai", printable(previous.meta.ID), revokeErr), revokeLeftover), leftover)
		}
		if revokeLeftover != nil {
			return joinLeftover(revokeLeftover, leftover)
		}
		switch outcome {
		case previousAlreadyRevoked:
			return joinLeftover(appliedAfter(newCredentialStored, notePreviousAlreadyRevoked(cmd, previous)), leftover)
		case previousNotVisible:
			// The old client may still be live, so the rotation is not done.
			return joinLeftover(fmt.Errorf("the new credential is stored, but %s", previousNotVisibleText(previous)), leftover)
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Revoked the previous C1 personal client %s.\n", printable(previous.meta.ID)); err != nil {
			return joinLeftover(&mutationError{err: fmt.Errorf("the previous credential was revoked but %w", wrapOutputErr(err)), applied: appliedTrue}, leftover)
		}
		return leftover
	},
}

// previousOutcome is what revokePreviousClient did.
type previousOutcome int

const (
	previousRevoked        previousOutcome = iota
	previousAlreadyRevoked                 // readable with deletedAt set
	previousNotVisible                     // 404: deleted, or another user approved
)

// revokePreviousClient revokes previous's personal client after a browser
// login. The new credential may be scoped too narrowly to delete a personal
// client, so it goes through a temporary all-roles helper made from the
// device-flow token, and verifies the target before deleting it.
func revokePreviousClient(cmd *cobra.Command, baseURL, deviceToken string, previous storedIdentity) (outcome previousOutcome, leftover, err error) {
	leftover, err = withHelper(cmd.Context(), cmd, baseURL, deviceToken, globalTransportOptions(), func(h *client.Client) error {
		state, ok, err := lookupPersonalClient(cmd.Context(), h, previous.meta.ID, previous.clientID)
		switch {
		case err != nil:
			return err
		case state == clientDeleted:
			outcome = previousAlreadyRevoked
			return nil
		case state == clientNotFound:
			outcome = previousNotVisible
			return nil
		case !ok:
			return fmt.Errorf("the recorded personal client %s does not match the stored credential; not revoked", printable(previous.meta.ID))
		}
		return deletePersonalClient(cmd.Context(), h, previous.meta.ID)
	})
	return outcome, leftover, err
}

// previousNotVisibleText explains a previous client the approving user could
// not find: it may still be live.
func previousNotVisibleText(previous storedIdentity) string {
	return fmt.Sprintf("the previous personal client %s was not found as the approving user (already deleted, or you approved as a different user?); it may still be active, so check personal clients in C1.ai", printable(previous.meta.ID))
}

func notePreviousAlreadyRevoked(cmd *cobra.Command, previous storedIdentity) error {
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "The previous C1 personal client %s was already revoked.\n", printable(previous.meta.ID)); err != nil {
		return wrapOutputErr(err)
	}
	return nil
}

// envUsesPrevious notes, and reports, that C1I_CLIENT_ID names the previous
// credential: revoking it would break the env credential.
func envUsesPrevious(cmd *cobra.Command, previous storedIdentity) (bool, error) {
	if !envUses(previous.clientID) {
		return false, nil
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Note: C1I_CLIENT_ID is the previous credential (client id %s), so c1i did not revoke it; it is still active in C1.ai.\n", printable(previous.clientID)); err != nil {
		return true, wrapOutputErr(err)
	}
	return true, nil
}

// rotateSkipReason explains why rotate will not revoke the previous credential.
func rotateSkipReason(previous storedIdentity, havePrevious bool) string {
	switch {
	case !havePrevious:
		return "is not stored"
	case !previous.hasMeta:
		return "has no recorded metadata"
	case previous.meta.Kind == keychain.MetaKindProvided:
		return "was provided with --client-id"
	case previous.meta.Kind != keychain.MetaKindPersonalClient || !previous.metaMatches() || previous.meta.ID == "":
		return "has metadata that does not match it"
	}
	return ""
}

func init() {
	authRotateCmd.Flags().Bool("choose-roles", false, "Choose the new credential's roles from a menu after approval (needs a terminal)")
	addRepeatableStringFlag(authRotateCmd, "scoped-role", "Restrict the new credential to a role, by name (e.g. basic-user) or ID (repeatable)")
	authRotateCmd.Flags().String("expires", defaultCredentialExpiry, "Lifetime of the new credential (720h, 30d, or none); default 30 days")
	authRotateCmd.Flags().Bool("no-expiry", false, "Create the new credential without an expiry (not recommended)")
	markChangesState(authRotateCmd)
	authCmd.AddCommand(authRotateCmd)
}
