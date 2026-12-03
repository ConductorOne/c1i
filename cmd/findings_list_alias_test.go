package cmd

import (
	"slices"
	"testing"

	"github.com/spf13/cobra"
)

func TestFindingsSearchListAliases(t *testing.T) {
	cases := []struct {
		args []string
		want *cobra.Command
	}{
		{[]string{"findings", "list"}, findingsSearchCmd},
		{[]string{"findings", "audits", "list"}, findingsAuditsSearchCmd},
		{[]string{"findings", "shadow-mcp-occurrences", "list"}, findingsShadowMCPOccurrencesSearchCmd},
	}
	for _, tc := range cases {
		got, _, err := rootCmd.Find(tc.args)
		if err != nil {
			t.Fatalf("Find(%v): %v", tc.args, err)
		}
		if got != tc.want {
			t.Errorf("Find(%v) resolved to %q, want %q", tc.args, got.CommandPath(), tc.want.CommandPath())
		}
	}
}

// Search commands that are not resource lists and therefore do not get a
// `list` alias. Keep this explicit so a new non-resource search is a deliberate
// decision, not a silent exception.
var searchListAliasExemptions = map[string]string{
	"c1i docs search": "documentation search, not a resource list",
}

// TestResourceSearchCommandsHaveListAlias keeps the list/search alias policy
// from drifting: every resource-family `search` command without a `list`
// sibling must also answer to `list`.
func TestResourceSearchCommandsHaveListAlias(t *testing.T) {
	var walk func(*cobra.Command)
	walk = func(parent *cobra.Command) {
		children := parent.Commands()
		hasList := false
		for _, child := range children {
			if child.Name() == "list" {
				hasList = true
				break
			}
		}
		for _, child := range children {
			if child.Name() == "search" {
				if hasList && slices.Contains(child.Aliases, "list") {
					t.Errorf("%s: search has a list alias but its parent also has a list command", child.CommandPath())
				}
				if !hasList {
					if _, exempt := searchListAliasExemptions[child.CommandPath()]; !exempt && !slices.Contains(child.Aliases, "list") {
						t.Errorf("%s: search command has no list sibling or list alias", child.CommandPath())
					}
				}
			}
			if child.HasSubCommands() {
				walk(child)
			}
		}
	}
	walk(rootCmd)
}
