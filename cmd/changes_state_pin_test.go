package cmd

import (
	"slices"
	"testing"

	"github.com/spf13/cobra"
)

// TestChangesStateCommandsArePinned pins the non-mutation commands tagged
// markChangesState, which exit 1 on a closed pipe. Changing the set means
// updating the list in README.md, cmd/agents.md, CHANGELOG.md and CLAUDE.md.
func TestChangesStateCommandsArePinned(t *testing.T) {
	var got []string
	walkCommandTree(func(c *cobra.Command) {
		if changesState(c) && !isMutating(c) {
			got = append(got, c.CommandPath())
		}
	})
	slices.Sort(got)
	want := []string{
		"c1i auth login",
		"c1i auth logout",
		"c1i auth rotate",
		"c1i mcp gateway call",
		"c1i upgrade",
	}
	if !slices.Equal(got, want) {
		t.Errorf("state-changing non-mutation commands = %q, want %q", got, want)
	}
}
