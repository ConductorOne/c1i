package cmd

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/spf13/cobra"
)

var authTokenCmd = &cobra.Command{
	Use:   "token",
	Short: "Print a short-lived OAuth2 bearer token for the C1 API",
	Long: `Mint and print a short-lived OAuth2 bearer token from the stored
credentials, for driving raw API calls yourself.

By default only the access token is printed (newline-terminated), so it
composes directly:

  curl -H "Authorization: Bearer $(c1i auth token)" \
    https://your-tenant.conductor.one/api/v1/...

Use --json to also see the token type and absolute expiry (RFC3339).
--fields is rejected: the default output is a raw token, not a JSON object to
project.

The token is not written to disk; a new one is minted on each invocation.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if f := cmd.Flags().Lookup("fields"); f != nil && f.Changed {
			return &usageError{errors.New("--fields does not apply to auth token; the token is printed raw for shell composition, or as an object with --json")}
		}
		baseURL, err := GetBaseURL()
		if err != nil {
			return err
		}

		tok, err := client.Token(cmd.Context(), baseURL, globalClientOptions()...)
		if err != nil {
			// Only frame genuine auth failures (bad/missing credentials, a
			// rejected mint) as "not authenticated" → exit 3. A ctx
			// cancellation (Ctrl-C / timeout) is not an auth problem, so let it
			// pass through unwrapped (generic exit) rather than mislabel it.
			var authErr *client.AuthError
			if errors.As(err, &authErr) {
				return fmt.Errorf("not authenticated: %w", err)
			}
			return err
		}

		out := cmd.OutOrStdout()
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			return wrapOutputErr(enc.Encode(map[string]string{
				"access_token": tok.AccessToken,
				"token_type":   tok.TokenType,
				"expires_at":   tok.Expiry.UTC().Format("2006-01-02T15:04:05Z07:00"),
			}))
		}

		_, err = fmt.Fprintln(out, tok.AccessToken)
		return wrapOutputErr(err)
	},
}

func init() {
	authTokenCmd.Flags().Bool("json", false, "Emit access token, type, and absolute expiry as JSON")
	authCmd.AddCommand(authTokenCmd)
}
