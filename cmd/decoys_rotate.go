package cmd

import (
	"net/http"

	"github.com/spf13/cobra"
)

var decoysRotateCmd = &cobra.Command{
	Use:   "rotate <decoy-id>",
	Short: "Vend fresh secret material for a decoy (the secret is shown once)",
	Long: `Issue fresh secret material for an existing decoy, without changing its id,
kind, display name, description, or annotations.

Prints the decoy as pretty JSON, unwrapped like "decoys get": the id is .id,
beside .material shaped like "decoys create" — the new secret cannot be read
again after this response; run "decoys rotate" again for another. A
workload-federation decoy has no server-vended secret and cannot be rotated
(the server returns FailedPrecondition). A decoy that was deleted is still
readable and rotatable (the projection has no deletedAt), so this can return
material for a decoy that "list"/"search" no longer show; the API
documents the paired credential as disabled by the delete, but that state is
not exposed. Honors --dry-run.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return sendMutation(cmd, mutation{Method: http.MethodPost, Path: decoyRotatePath(args[0])},
			secretBearing(secretDecoy))
	},
}

func init() {
	markMutating(decoysRotateCmd)
	decoysCmd.AddCommand(decoysRotateCmd)
}
