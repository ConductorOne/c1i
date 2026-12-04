package cmd

import (
	"errors"
	"fmt"
	"io"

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
"auth whoami --verbose" for the full roles/permissions arrays.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		baseURL, err := GetBaseURL()
		if err != nil {
			return err
		}

		c, err := newClient(cmd, baseURL)
		if err != nil {
			return fmt.Errorf("not authenticated: %w", err)
		}

		// Probe Load directly to learn which backend served the credentials;
		// client.New does its own Load but doesn't expose the backend. It runs
		// after New, which may have moved an older key's credential to the
		// current one, so the key reported is the one that still exists.
		var service string
		var backend keychain.Backend
		loadErr := errors.New("no stored credentials")
		for _, k := range config.KeychainServices(baseURL) {
			if _, _, b, err := keychain.Load(k); err == nil {
				service, backend, loadErr = k, b, nil
				break
			}
		}

		body := map[string]any{"pageSize": 1}
		if _, err := c.Post(cmd.Context(), "/api/v1/search/users", body); err != nil {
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
				if err := writeCredentialMeta(out, baseURL); err != nil {
					return wrapOutputErr(err)
				}
			} else if _, err := fmt.Fprintln(out, "Credential: environment variables (no managed expiry)"); err != nil {
				return wrapOutputErr(err)
			}
		}
		return nil
	},
}

// writeCredentialMeta reports the credential's class and expiry. Logins made
// before metadata existed have none; the credential still works.
func writeCredentialMeta(out io.Writer, baseURL string) error {
	id, ok, err := firstStoredIdentity(baseURL)
	if err != nil || !ok || !id.hasMeta {
		return nil
	}
	if !id.metaMatches() {
		if _, err := fmt.Fprintln(out, "Credential: stored client (recorded metadata does not match; re-run 'c1i auth login')"); err != nil {
			return err
		}
		return nil
	}
	m := id.meta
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
