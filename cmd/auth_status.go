package cmd

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/spf13/cobra"
)

var authStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Check whether valid C1 credentials are stored and working",
	Long: `Check the current credential and the tenant it targets.

Prints text, not JSON: the tenant, the credential source, and the credential
class/expiry when metadata is available. It has no --json or --verbose flag;
use "auth whoami" (JSON by default) for the identity summary, or
"auth whoami --verbose" for the full roles/permissions arrays.

The API test mints a fresh bearer instead of reusing the on-disk token cache,
so a revoked or expired client fails here even when a cached bearer would
still work. This one check writes a client_credentials audit event.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		baseURL, err := GetBaseURL()
		if err != nil {
			return err
		}

		// Resolve the active credential once: status must report the source
		// and verify that same credential, not whatever client.New selects.
		// keychain.Load checks env vars first, then the keyring, then the file.
		var service string
		var backend keychain.Backend
		var clientID, clientSecret string
		var loadErr error
		for _, k := range config.KeychainServices(baseURL) {
			id, secret, b, err := keychain.Load(k)
			if err == nil {
				service, backend, clientID, clientSecret, loadErr = k, b, id, secret, nil
				break
			}
			// Keep the most useful diagnosis: prefer a real store/keyring
			// error over the plain "nothing under this alias" miss.
			if loadErr == nil || (errors.Is(loadErr, keychain.ErrNoCredentials) && !errors.Is(err, keychain.ErrNoCredentials)) {
				loadErr = err
			}
		}
		if loadErr != nil {
			return &client.AuthError{Err: fmt.Errorf("not authenticated: %w", loadErr)}
		}

		// Mint a fresh bearer: the cached one can outlive a revoked or expired
		// client, and status must not report that credential as authenticated.
		c, err := newCredentialClient(cmd, baseURL, clientID, clientSecret)
		if err != nil {
			return fmt.Errorf("credentials found but API test failed: %w", err)
		}
		body := map[string]any{"pageSize": 1}
		if _, err := c.Post(cmd.Context(), "/api/v1/search/users", body); err != nil {
			// Recorded expiry belongs to a stored credential, not env vars:
			// env credentials are never stored and have no managed lifetime.
			if backend != keychain.BackendEnv {
				if expired, ok := recordedExpiry(service, clientID); ok && !time.Now().Before(expired) {
					return fmt.Errorf("credential expired at %s; API test failed: %w", printable(expired.Format(time.RFC3339)), err)
				}
			}
			return fmt.Errorf("credentials found but API test failed: %w", err)
		}

		out := cmd.OutOrStdout()
		if _, err := fmt.Fprintf(out, "Authenticated to %s.\n", baseURL); err != nil {
			return wrapOutputErr(err)
		}
		if loadErr == nil {
			switch backend {
			case keychain.BackendEnv:
				if _, err := fmt.Fprintln(out, "Source: environment variables (C1I_CLIENT_ID, C1I_CLIENT_SECRET)"); err != nil {
					return wrapOutputErr(err)
				}
			case keychain.BackendKeyring:
				if _, err := fmt.Fprintf(out, "Source: %s\n", keyringName()); err != nil {
					return wrapOutputErr(err)
				}
			case keychain.BackendFile:
				if path, perr := keychain.FilePath(service); perr == nil {
					if _, err := fmt.Fprintf(out, "Source: file %s\n", path); err != nil {
						return wrapOutputErr(err)
					}
				} else {
					if _, err := fmt.Fprintln(out, "Source: file fallback"); err != nil {
						return wrapOutputErr(err)
					}
				}
			}
			if backend != keychain.BackendEnv {
				if err := writeCredentialMeta(out, service, clientID); err != nil {
					return wrapOutputErr(err)
				}
			} else if _, err := fmt.Fprintln(out, "Credential: environment variables (no managed expiry)"); err != nil {
				return wrapOutputErr(err)
			}
		}
		return nil
	},
}

// recordedExpiry returns the expiry recorded beside a stored credential.
func recordedExpiry(service, clientID string) (time.Time, bool) {
	m, err := keychain.LoadMeta(service)
	if err != nil || m.ExpiresTime == "" || m.ClientID != clientID {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, m.ExpiresTime)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// writeCredentialMeta reports the credential's class and expiry. Logins made
// before metadata existed have none; the credential still works.
func writeCredentialMeta(out io.Writer, service, clientID string) error {
	m, err := keychain.LoadMeta(service)
	if err != nil || (m.ID == "" && m.Kind == "") {
		return nil
	}
	if m.ClientID != clientID {
		if _, err := fmt.Fprintln(out, "Credential: stored client (recorded metadata does not match; re-run 'c1i auth login')"); err != nil {
			return err
		}
		return nil
	}
	switch m.Kind {
	case keychain.MetaKindPersonalClient:
		name := m.ID
		if name == "" {
			name = m.ClientID
		}
		expiry := "no expiry"
		if m.ExpiresTime != "" {
			expiry = "expires " + printable(m.ExpiresTime)
		} else if m.RequestedExpiry != "" {
			expiry = "expiry requested (" + printable(m.RequestedExpiry) + "); server returned no timestamp"
		}
		if _, err := fmt.Fprintf(out, "Credential: personal client %s (%s)\n", printable(name), expiry); err != nil {
			return err
		}
	case keychain.MetaKindProvided:
		if _, err := fmt.Fprintln(out, "Credential: client credentials provided at login (no managed expiry)"); err != nil {
			return err
		}
	default:
		if _, err := fmt.Fprintln(out, "Credential: stored client (class not recorded)"); err != nil {
			return err
		}
	}
	if m.CreatedAt != "" {
		if _, err := fmt.Fprintf(out, "Created: %s\n", printable(m.CreatedAt)); err != nil {
			return err
		}
	}
	return nil
}

func init() {
	authCmd.AddCommand(authStatusCmd)
}
