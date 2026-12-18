package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/ConductorOne/c1i/internal/login"
	"github.com/ConductorOne/c1i/internal/transport"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var authLoginCmd = &cobra.Command{
	Use:   "login",
	Short: "Authenticate to C1 via browser or API credentials",
	Long: `Authenticate to C1. By default, opens your browser for OAuth device flow login.
Alternatively, pass --client-id and --client-secret to store credentials directly.

Credentials are stored in the OS keyring when available, otherwise as a 0600
file under your config directory. For non-interactive / CI use, you can skip
storage entirely and pass credentials each invocation via the C1I_CLIENT_ID
and C1I_CLIENT_SECRET environment variables (combined with C1I_URL).

Browser login creates a personal client with all of your roles. It expires
after 30 days by default (--expires, or --no-expiry for an offline install).
After it is stored, c1i prints the credential's expiry, or that it does not
expire.

To limit it:

  --choose-roles         pick roles from a menu after you approve in the browser
  --scoped-role <role>   name a role (repeatable): a role ID, or a name such as
                         basic-user, "Basic User" or system:user

A terminal login with no stored credential asks which you want; Enter keeps all
of your roles and --choose-roles=false skips the question. --choose-roles and
--scoped-role can't be combined.

A browser login revokes the personal client c1i created and recorded at the previous login
once the new credential is stored; --keep-previous keeps it active. A failed
revoke only warns. A credential supplied with --client-id for a client c1i did not create is never revoked.

A name that matches no role you can scope to exits 2 before your credential is
created; role IDs go to C1 as given. Login checks the new credential before
storing it and deletes it if the check fails. README's Authentication section
has the full rules and exit codes. --dry-run is rejected (exit 2): a login
can't be previewed.

If a previous login used a mixed-case URL and commands now report "not
authenticated", re-run this command: the keychain key is derived from a
lower-cased host, so a credential stored under the old mixed-case key is no
longer found.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if dryRunActive() {
			return &usageError{fmt.Errorf("--dry-run is unsupported for auth login: it cannot preview or suppress creating and storing a credential")}
		}
		scope, err := loginScopeFromFlags(cmd)
		if err != nil {
			return err
		}
		clientID, _ := cmd.Flags().GetString("client-id")
		clientSecret, _ := cmd.Flags().GetString("client-secret")
		if (clientID != "" || clientSecret != "") && (scope.choose || len(scope.roles) > 0) {
			return &usageError{fmt.Errorf("--choose-roles and --scoped-role apply only to browser login, not --client-id/--client-secret")}
		}
		noExpirySet := false
		if f := cmd.Flags().Lookup("no-expiry"); f != nil {
			noExpirySet, _ = cmd.Flags().GetBool("no-expiry")
		}
		if keep, _ := cmd.Flags().GetBool("keep-previous"); keep && (clientID != "" || clientSecret != "") {
			return &usageError{fmt.Errorf("--keep-previous applies only to browser login; --client-id never revokes the previous credential")}
		}
		if (clientID != "" || clientSecret != "") && (flagGiven(cmd, "expires") || noExpirySet) {
			return &usageError{fmt.Errorf("--expires and --no-expiry apply only to browser login, not --client-id/--client-secret")}
		}
		expires, err := credentialExpiry(cmd)
		if err != nil {
			return err
		}
		if expires == "" && (clientID == "" && clientSecret == "") {
			notice(cmd, noticeInfo, "Warning: this credential will not expire; prefer --expires for a bounded lifetime", nil)
		}
		if scope.choose && !isTerminal() {
			return &usageError{fmt.Errorf("--choose-roles needs an interactive terminal; pass --scoped-role instead")}
		}

		baseURL, source, err := GetBaseURLWithSource()
		if err != nil {
			return err
		}
		warnPartialEnvCredentials(cmd)
		if refused, err := keychain.FileCredentialRefused(); err != nil {
			return err
		} else if refused {
			return fmt.Errorf("no OS keyring is available and C1I_REFUSE_FILE_CREDENTIAL is set; refusing to start a login that cannot store the credential")
		}

		// One reader for every prompt: separate buffered readers on stdin would
		// each swallow input meant for the next.
		in := newLineReader(os.Stdin)
		if baseURL == "" {
			if !isTerminal() {
				return &usageError{fmt.Errorf("url is required: set --url flag, C1I_URL env var, or url in ~/.c1i.yaml")}
			}
			baseURL, err = promptForURL(cmd, in)
			if err != nil {
				return err
			}
		}

		var loginErr, leftover error
		if clientID != "" && clientSecret != "" {
			loginErr = loginWithCredentials(cmd, baseURL, clientID, clientSecret)
		} else if clientID != "" || clientSecret != "" {
			return &usageError{fmt.Errorf("both --client-id and --client-secret are required for credential login")}
		} else {
			keepPrevious, _ := cmd.Flags().GetBool("keep-previous")
			leftover, loginErr = browserLogin(cmd, in, baseURL, scope, expires, keepPrevious)
		}
		if loginErr != nil {
			return joinLeftover(loginErr, leftover)
		}

		if err := noteEnvCredentials(cmd); err != nil {
			return joinLeftover(appliedAfter(loginStored, err), leftover)
		}
		if source != URLSourceConfig && isTerminal() {
			if err := offerSaveURL(cmd, in, baseURL); err != nil {
				return joinLeftover(appliedAfter(loginStored, err), leftover)
			}
		}

		// The login stored its credential; a helper it couldn't delete still
		// fails the command.
		return leftover
	},
}

func init() {
	authLoginCmd.Flags().String("client-id", "", "C1 API client ID (skip browser login)")
	authLoginCmd.Flags().String("client-secret", "", "C1 API client secret (skip browser login)")
	allowEmpty(authLoginCmd, emptyIsOmitted, "client-secret")
	authLoginCmd.Flags().Bool("choose-roles", false, "Choose the browser-login credential's roles from a menu after approval (needs a terminal); =false skips the role question")
	addRepeatableStringFlag(authLoginCmd, "scoped-role", "Restrict the browser-login credential to a role, by name (e.g. basic-user) or ID (repeatable)")
	authLoginCmd.Flags().String("expires", defaultCredentialExpiry, "Lifetime of the browser-login credential (720h, 30d, or none); default 30 days")
	authLoginCmd.Flags().Bool("no-expiry", false, "Create the browser-login credential without an expiry (not recommended)")
	authLoginCmd.Flags().Bool("keep-previous", false, "Keep the previous personal client c1i created instead of revoking it after a browser login")
	markChangesState(authLoginCmd)
	authCmd.AddCommand(authLoginCmd)
}

// isTerminal reports whether stdin is an interactive terminal. It gates every
// login prompt, so it must be false under a redirect: os.ModeCharDevice alone
// is not enough, as /dev/null is also a character device -- term.IsTerminal
// issues the TTY ioctl that tells them apart. A var so tests can stub it.
var isTerminal = func() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// promptForURL reads a URL interactively from in.
func promptForURL(cmd *cobra.Command, in *lineReader) (string, error) {
	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(out, "Enter your C1 URL (e.g. mycompany.conductor.one or mycompany.c1eu.ai): ")

	line, err := in.readLine(cmd.Context())
	if errors.Is(err, io.EOF) {
		return "", &usageError{fmt.Errorf("url is required: set --url flag, C1I_URL env var, or url in ~/.c1i.yaml")}
	}
	if err != nil {
		return "", err
	}

	raw := strings.TrimSpace(line)
	if raw == "" {
		return "", &usageError{fmt.Errorf("url is required: set --url flag, C1I_URL env var, or url in ~/.c1i.yaml")}
	}

	url, warnings, err := config.ParseURL(raw)
	if err != nil {
		return "", &usageError{fmt.Errorf("%w (from interactive login prompt)", err)}
	}
	warnAboutURL(warnings)
	return url, nil
}

// offerSaveURL asks to save baseURL as the default. EOF or Ctrl-C declines:
// the login has already succeeded. The error is a failed stdout write.
func offerSaveURL(cmd *cobra.Command, in *lineReader, baseURL string) error {
	out := cmd.OutOrStdout()
	if _, err := fmt.Fprintf(out, "Save %s as default URL in ~/.c1i.yaml? [Y/n] ", baseURL); err != nil {
		return wrapOutputErr(err)
	}

	line, err := in.readLine(cmd.Context())
	if err != nil {
		_, werr := fmt.Fprintln(out)
		return wrapOutputErr(werr)
	}

	answer := strings.TrimSpace(strings.ToLower(line))
	if answer != "" && answer != "y" && answer != "yes" {
		return nil
	}

	if err := config.SaveToConfigFile("url", baseURL); err != nil {
		_, werr := fmt.Fprintf(out, "Warning: the URL was not saved: %v\n", err)
		return wrapOutputErr(werr)
	}

	_, err = fmt.Fprintf(out, "URL saved to ~/.c1i.yaml\n")
	return wrapOutputErr(err)
}

// warnPartialEnvCredentials says why commands that need credentials exit 2 while exactly one
// credential env var is set; login and logout, the recovery path, still run.
func warnPartialEnvCredentials(cmd *cobra.Command) {
	if keychain.EnvCredentialsPartial() {
		notice(cmd, "credentials", "Warning: only one of C1I_CLIENT_ID and C1I_CLIENT_SECRET is set; commands that need credentials will exit 2 until both or neither are set", nil)
	}
}

// noteEnvCredentials warns that env credentials override the stored login.
func noteEnvCredentials(cmd *cobra.Command) error {
	if keychain.EnvCredentialsSet() {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "Note: C1I_CLIENT_ID/C1I_CLIENT_SECRET are set in your environment and take precedence over this login; unset them to use it.")
		return wrapOutputErr(err)
	}
	return nil
}

// loginStored names what a write failing after a login's store leaves
// applied.
const loginStored = "the new credential was stored"

// previousClientRevoked names what a write failing after the previous
// client's revoke leaves applied.
const previousClientRevoked = "the previous credential was revoked"

// joinLeftover adds a helper credential login couldn't delete to its error.
func joinLeftover(err, leftover error) error {
	if leftover == nil {
		return err
	}
	return errors.Join(err, leftover)
}

// browserLogin asks, when no credential is stored for the tenant, whether to
// scope the new one, and names the stored credential this login leaves active
// in C1. leftover reports a helper credential it couldn't delete.
func browserLogin(cmd *cobra.Command, in *lineReader, baseURL string, scope loginScope, expires string, keepPrevious bool) (leftover, err error) {
	previousIdentity, havePreviousIdentity, err := firstStoredIdentity(baseURL)
	if err != nil {
		notice(cmd, noticeInfo, fmt.Sprintf("Warning: could not read the stored credential (%v); continuing", err), nil)
		if previousIdentity.clientID == "" {
			notice(cmd, noticeInfo, "Warning: could not rule out an older keyring credential; if one exists, it was not revoked", nil)
		}
	}
	if previousIdentity.unreadable {
		notice(cmd, noticeInfo, fmt.Sprintf("Warning: the previous credential (client id %s) is in the OS keyring, which is unavailable now; this login will store the new credential in the file store and revoke the previous client by its recorded id", printable(previousIdentity.clientID)), nil)
	}
	previous := storedClientID(baseURL)
	if previous == "" && !scope.requested() && isTerminal() {
		if scope.choose, err = askToChooseRoles(cmd, in); err != nil {
			return nil, err
		}
	}
	keyringOnly := havePreviousIdentity && previousIdentity.backend == keychain.BackendKeyring && !previousIdentity.unreadable
	leftover, grant, err := loginWithBrowser(cmd, in, baseURL, scope, expires, keyringOnly)
	// A grant with an error means the credential is stored but reporting it
	// failed; the previous client is still replaced.
	stored := err == nil || grant.deviceToken != ""
	if stored && havePreviousIdentity && previousIdentity.clientSecret != "" {
		client.ClearCachedTokenFor(baseURL, previousIdentity.clientID, previousIdentity.clientSecret)
	}
	switch {
	case previous == "":
	case stored:
		revokeLeftover, revokeOutErr := replacePrevious(cmd, baseURL, grant, previousIdentity, havePreviousIdentity, previous, keepPrevious)
		leftover = errors.Join(leftover, revokeLeftover)
		err = errors.Join(err, revokeOutErr)
	case storedClientID(baseURL) == "":
		// The store failed after the previous credential became unreachable.
		err = fmt.Errorf("%w; your previous credential (client id %s) is no longer stored here but is still active in C1.ai", err, printable(previous))
	}
	return leftover, err
}

// replacePrevious revokes the c1i-managed personal client a browser login
// replaced. Anything else (provided, legacy, --keep-previous, or the client
// C1I_CLIENT_ID uses) stays active with a note, and a failed revoke only warns:
// the new login already succeeded. outErr is a stdout write that failed after
// the new credential was stored; it is always applied.
func replacePrevious(cmd *cobra.Command, baseURL string, grant browserGrant, prev storedIdentity, havePrev bool, previousID string, keep bool) (leftover, outErr error) {
	out := cmd.OutOrStdout()
	if keep || rotateSkipReason(prev, havePrev) != "" || prev.clientID == storedClientID(baseURL) {
		_, werr := fmt.Fprintf(out, "Your previous credential (client id %s) is still active in C1.ai.\n", printable(previousID))
		return nil, appliedAfter(loginStored, wrapOutputErr(werr))
	}
	if uses, err := envUsesPrevious(cmd, prev); uses {
		return nil, appliedAfter(loginStored, err)
	}
	outcome, leftover, err := revokePreviousClient(cmd, baseURL, grant.deviceToken, prev)
	if err != nil {
		notice(cmd, noticeInfo, fmt.Sprintf("Warning: the previous credential (client id %s, personal client %s) was not revoked (%v); delete it under personal clients in C1.ai", printable(prev.clientID), printable(prev.meta.ID), err), nil)
		return leftover, nil
	}
	switch outcome {
	case previousAlreadyRevoked:
		return leftover, appliedAfter(loginStored, notePreviousAlreadyRevoked(cmd, prev))
	case previousNotVisible:
		notice(cmd, noticeInfo, "Warning: "+previousNotVisibleText(prev), nil)
		return leftover, nil
	}
	_, werr := fmt.Fprintf(out, "Revoked the previous C1 personal client %s.\n", printable(prev.meta.ID))
	return leftover, appliedAfter(previousClientRevoked, wrapOutputErr(werr))
}

// browserGrant is what a successful browser login leaves for revoking the
// previous credential.
type browserGrant struct {
	deviceToken string
}

// keyringOnly refuses the file fallback; see keychain.StoreKeyringOnly.
func loginWithBrowser(cmd *cobra.Command, in *lineReader, baseURL string, scope loginScope, expires string, keyringOnly bool) (leftover error, grant browserGrant, err error) {
	ctx := cmd.Context()
	out := cmd.OutOrStdout()

	opts := globalTransportOptions()

	code, err := login.StartDeviceFlow(ctx, baseURL, opts...)
	if err != nil {
		return nil, browserGrant{}, err
	}

	// The user must see the code before anything is created.
	if _, err := fmt.Fprintf(out, "Opening browser to authenticate...\n\nIf your browser does not open, visit:\n  %s\n\nVerify this code matches: %s\n\n", escapeControl(code.VerificationURI), escapeControl(code.UserCode)); err != nil {
		return nil, browserGrant{}, wrapOutputErr(err)
	}
	_ = openBrowser(code.VerificationURI)
	if _, err := fmt.Fprintf(out, "Waiting for approval...\n"); err != nil {
		return nil, browserGrant{}, wrapOutputErr(err)
	}

	deviceToken, err := login.PollForToken(ctx, baseURL, code, opts...)
	if err != nil {
		return nil, browserGrant{}, err
	}

	ids, names := splitScopedRoles(scope.roles)
	var named []menuRole
	if scope.choose || len(names) > 0 {
		var offered []menuRole
		leftover, err = withHelper(ctx, cmd, baseURL, deviceToken, opts, func(c *client.Client) error {
			var rerr error
			offered, rerr = readRoles(ctx, c)
			return rerr
		})
		if err != nil {
			return leftover, browserGrant{}, err
		}
		if scope.choose {
			named, err = promptForRoles(cmd, in, offered)
		} else {
			named, err = matchRoles(names, offered)
		}
		if err != nil {
			return leftover, browserGrant{}, err
		}
		for _, r := range named {
			ids = append(ids, r.ID)
		}
		ids = dedupe(ids)
	}
	pcc := login.PersonalClientOptions{DisplayName: credentialName(ids, named), ScopedRoles: ids, Expires: expires}
	creds, err := login.CreatePersonalClient(ctx, baseURL, deviceToken, pcc, opts...)
	if err != nil {
		return leftover, browserGrant{}, err
	}
	outErr, err := keepNewCredential(cmd, baseURL, deviceToken, opts, creds, ids, expires, keyringOnly)
	if err != nil {
		return leftover, browserGrant{}, err
	}
	// From here the credential is stored: a returned error carries the grant.
	grant = browserGrant{deviceToken: deviceToken}
	if outErr == nil {
		outErr = reportScope(cmd, creds.ScopedRoles, named)
	}
	if outErr == nil {
		outErr = reportCredentialExpiry(cmd, creds, expires)
	}
	return leftover, grant, appliedAfter(loginStored, outErr)
}

// reportCredentialExpiry makes the issued credential's lifetime visible at the
// point it is stored. The server timestamp is preferred; a requested lifetime
// without a returned timestamp is still called out, and an empty request is
// explicitly non-expiring.
func reportCredentialExpiry(cmd *cobra.Command, creds *login.Credentials, requested string) error {
	out := cmd.OutOrStdout()
	switch {
	case creds.ExpiresTime != "":
		_, err := fmt.Fprintf(out, "Credential expires: %s.\n", printable(creds.ExpiresTime))
		return wrapOutputErr(err)
	case requested != "":
		_, err := fmt.Fprintln(out, "Credential was issued with an expiry (the server did not return its timestamp).")
		return wrapOutputErr(err)
	default:
		_, err := fmt.Fprintln(out, "Credential does not expire.")
		return wrapOutputErr(err)
	}
}

// keepNewCredential checks a just-created credential and stores it. If either
// fails, the credential is deleted so nothing unwanted is left behind. outErr
// is a write that failed after the store; the credential is kept.
func keepNewCredential(cmd *cobra.Command, baseURL, accessToken string, opts []transport.Option, creds *login.Credentials, requested []string, expires string, keyringOnly bool) (outErr, err error) {
	c, introspect, problem := verifyCredential(cmd, baseURL, creds.ClientID, creds.ClientSecret)
	switch {
	case !scopeWithin(requested, creds.ScopedRoles):
		problem = &nonJSONResponseError{fmt.Errorf("C1 scoped the new credential to %s, not the requested %s", printable(strings.Join(creds.ScopedRoles, ", ")), strings.Join(requested, ", "))}
	case len(requested) > 0 && hasNoAccess(introspect, problem):
		problem = &usageError{fmt.Errorf("the requested roles give the credential no access: a scoped credential keeps only the overlap between its roles and your own")}
	}
	backend := keychain.Backend("")
	if problem == nil {
		backend, outErr, problem = storeCredential(cmd, baseURL, creds.ClientID, creds.ClientSecret, keyringOnly)
	}
	if problem == nil {
		rememberCredential(cmd, baseURL, creds, keychain.MetaKindPersonalClient, backend, expires)
		return outErr, nil
	}
	if errors.Is(problem, context.Canceled) {
		notice(cmd, noticeInfo, fmt.Sprintf("Deleting the new credential (%s)...", printable(creds.ID)), nil)
	}
	outcome, leftover := discardCredential(cmd, baseURL, accessToken, opts, c, creds)
	return nil, joinLeftover(fmt.Errorf("%w; %s", problem, outcome), leftover)
}

// discardCredential deletes a credential login won't keep, using c when it
// works and otherwise a temporary helper (one scoped to nothing can't delete
// itself). It returns what happened, and a helper it couldn't delete.
func discardCredential(cmd *cobra.Command, baseURL, accessToken string, opts []transport.Option, c *client.Client, creds *login.Credentials) (outcome string, leftover error) {
	const deleted = "the new credential was deleted"
	if c != nil && deletePersonalClient(cmd.Context(), c, creds.ID) == nil {
		return deleted, nil
	}
	// Cleanup runs even after Ctrl-C.
	ctx, cancel := detached(cmd.Context())
	defer cancel()
	leftover, err := withHelper(ctx, cmd, baseURL, accessToken, opts, func(h *client.Client) error {
		return deletePersonalClient(ctx, h, creds.ID)
	})
	if err != nil {
		return fmt.Sprintf("the new credential (%s) could not be deleted, so delete it under your personal clients in C1.ai", printable(creds.ID)), leftover
	}
	return deleted, leftover
}

func loginWithCredentials(cmd *cobra.Command, baseURL, clientID, clientSecret string) error {
	previous := storedClientID(baseURL)
	previousIdentity, havePrevious, err := firstStoredIdentity(baseURL)
	if err != nil {
		notice(cmd, noticeInfo, fmt.Sprintf("Warning: could not read the stored credential (%v); continuing", err), nil)
	}
	if _, _, err := verifyCredential(cmd, baseURL, clientID, clientSecret); err != nil {
		return err
	}
	keyringOnly := havePrevious && previousIdentity.backend == keychain.BackendKeyring && !previousIdentity.unreadable
	backend, outErr, err := storeCredential(cmd, baseURL, clientID, clientSecret, keyringOnly)
	if err != nil {
		return err
	}
	if havePrevious && (previousIdentity.clientID != clientID || previousIdentity.clientSecret != clientSecret) {
		client.ClearCachedTokenFor(baseURL, previousIdentity.clientID, previousIdentity.clientSecret)
	}
	switch {
	case previous != "" && previous != clientID:
		notice(cmd, noticeInfo, fmt.Sprintf("Warning: your previous credential (client id %s) is still active in C1.ai, and c1i cannot revoke it after this login; delete it under personal clients in C1.ai if needed", printable(previous)), nil)
		rememberCredential(cmd, baseURL, &login.Credentials{ClientID: clientID}, keychain.MetaKindProvided, backend)
	case havePrevious && previousIdentity.metaMatches() && previousIdentity.meta.Kind == keychain.MetaKindPersonalClient:
		// Re-storing the same client with --client-id keeps its recorded
		// ownership, so a later logout can still revoke it. Record the backend
		// that was actually used: restoring the pre-login snapshot would point
		// at the store the credential is no longer in.
		m := previousIdentity.meta
		m.Backend = string(backend)
		if cur, cerr := keychain.LoadMeta(config.KeychainService(baseURL)); cerr == nil {
			m.FileResidual = cur.FileResidual
		} else {
			m.FileResidual = false
		}
		if backend == keychain.BackendFile {
			// Store has already recorded whether an unreachable keyring copy
			// remains; the pre-login snapshot predates that record.
			if cur, cerr := keychain.LoadMeta(config.KeychainService(baseURL)); cerr == nil {
				m.KeyringResidual = cur.KeyringResidual
			}
		} else {
			m.KeyringResidual = false
		}
		if err := keychain.StoreMeta(config.KeychainService(baseURL), m); err != nil {
			notice(cmd, noticeInfo, fmt.Sprintf("Warning: the credential was stored but its previous metadata could not be restored (%v); 'c1i auth logout' will not revoke it", err), nil)
		}
	default:
		rememberCredential(cmd, baseURL, &login.Credentials{ClientID: clientID}, keychain.MetaKindProvided, backend)
	}
	return outErr
}

// verifyCredential proves credentials work before they replace a stored one,
// returning their client (nil if it couldn't be built) and introspect body.
func verifyCredential(cmd *cobra.Command, baseURL, clientID, clientSecret string) (*client.Client, []byte, error) {
	c, err := newCredentialClient(cmd, baseURL, clientID, clientSecret)
	if err != nil {
		return nil, nil, fmt.Errorf("credential verification failed: %w", err)
	}
	introspect, err := c.Get(cmd.Context(), "/api/v1/auth/introspect", nil)
	if err != nil {
		return c, nil, fmt.Errorf("credential verification failed: %w", err)
	}
	return c, introspect, nil
}

// storeCredential stores the credential and says where. outErr is a failed
// confirmation write after the store, so it is always applied.
func storeCredential(cmd *cobra.Command, baseURL, clientID, clientSecret string, keyringOnly bool) (backend keychain.Backend, outErr, err error) {
	service := config.KeychainService(baseURL)
	store := keychain.Store
	if keyringOnly {
		store = keychain.StoreKeyringOnly
	}
	backend, err = store(service, clientID, clientSecret)
	if errors.Is(err, keychain.ErrKeyringRequired) {
		return "", nil, fmt.Errorf("failed to store credentials: the previous credential is in the OS keyring, which is unavailable now (%w); c1i will not store the new one in a file the keyring copy would shadow, so retry when the keyring is available", err)
	}
	if err != nil {
		return "", nil, fmt.Errorf("failed to store credentials: %w", err)
	}

	out := cmd.OutOrStdout()
	var werr error
	if backend == keychain.BackendFile {
		path, _ := keychain.FilePath(service)
		_, werr = fmt.Fprintf(out, "Credentials verified and saved for %s.\nNo OS keyring available — stored as a 0600 file at %s\n", baseURL, path)
	} else {
		_, werr = fmt.Fprintf(out, "Credentials verified and stored in the %s for %s.\n", keyringName(), baseURL)
	}
	return backend, appliedAfter(loginStored, wrapOutputErr(werr)), nil
}

// openBrowser is a var so tests can drive the device flow without launching one.
var openBrowser = func(url string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", url).Start() // #nosec G204 -- no shell is invoked; opening the login URL is the point
	case "linux":
		return exec.Command("xdg-open", url).Start() // #nosec G204 -- no shell is invoked; opening the login URL is the point
	default:
		return nil
	}
}
