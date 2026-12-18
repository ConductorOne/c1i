package cmd

import (
	"strings"
	"testing"
)

// TestOperationalHelpStatesDecisionBoundaries protects the short help that an
// agent commonly reads before it loads docs agents. These statements prevent
// plausible but unsafe assumptions: silently falling back to another tenant,
// treating a gateway tool call as dry-runnable, accepting a single API page as
// complete, or treating an OpenAPI-spec miss as proof that C1 has no operation.
func TestOperationalHelpStatesDecisionBoundaries(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{
			name: "tenant URL precedence",
			text: rootCmd.PersistentFlags().Lookup("url").Usage,
			want: []string{"C1 tenant URL", "Precedence: --url, C1I_URL, then ~/.c1i.yaml"},
		},
		{
			name: "embedded agent guide tenant precedence",
			text: agentsTemplate,
			want: []string{"`--url`, `C1I_URL`, then `url:`", "`~/.c1i.yaml`"},
		},
		{
			name: "dry-run REST scope",
			text: rootCmd.PersistentFlags().Lookup("dry-run").Usage,
			want: []string{"C1 REST mutations", "mcp gateway call, auth login, auth logout and auth rotate reject it"},
		},
		{
			name: "raw API escape hatch and pagination",
			text: apiCmd.Long,
			want: []string{"no first-class command", "unless --paginate is set", "partial-result warning"},
		},
		{
			name: "public OpenAPI endpoint discovery",
			text: docsEndpointsCmd.Long,
			want: []string{"public C1 OpenAPI spec", "real no-match", "does not prove no C1 operation exists"},
		},
		{
			name: "MCP gateway tool-error exit code",
			text: mcpGatewayCmd.Long,
			want: []string{"isError: true", "malformed isError", "exits 7", "short summary to stderr"},
		},
		{
			name: "MCP gateway call tool-error diagnostic",
			text: mcpGatewayCallCmd.Long,
			want: []string{"isError: true", "exits 7", "stderr"},
		},
		{
			name: "mcp servers list app-scoped",
			text: mcpServersListCmd.Long,
			want: []string{"scoped to a single app", "no tenant-wide", "c1i apps list"},
		},
		{
			name: "mcp servers search app-scoped",
			text: mcpServersSearchCmd.Long,
			want: []string{"scoped to a single app", "no tenant-wide", "c1i apps list"},
		},
		{
			name: "mcp servers list --app-id hint",
			text: mcpServersListCmd.Flags().Lookup("app-id").Usage,
			want: []string{"c1i apps list"},
		},
		{
			name: "mcp servers search --app-id hint",
			text: mcpServersSearchCmd.Flags().Lookup("app-id").Usage,
			want: []string{"c1i apps list"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Join(strings.Fields(tc.text), " ")
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("help missing %q:\n%s", want, tc.text)
				}
			}
		})
	}
}
