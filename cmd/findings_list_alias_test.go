package cmd

import "testing"

func TestFindingsListIsSearchAlias(t *testing.T) {
	got, _, err := rootCmd.Find([]string{"findings", "list"})
	if err != nil {
		t.Fatalf("Find(findings list): %v", err)
	}
	if got != findingsSearchCmd {
		t.Fatalf("findings list resolved to %q, want findings search", got.CommandPath())
	}
}
