package cmd

import (
	"net/http"

	"github.com/spf13/cobra"
)

var decoysDeleteCmd = &cobra.Command{
	Use:   "delete <decoy-id>",
	Short: "Delete a decoy",
	Long: `Delete a decoy by ID. The API soft-deletes the decoy and disables its paired
credential row; the credential is not erased. The projection has no deletedAt
field, so "decoys get" still returns a deleted decoy (disabled keeps its
pre-delete value) and "update"/"rotate" still work on it; only "list"/"search"
omit it. A repeat delete exits 0. c1i first reads the decoy, on --dry-run too,
so every delete needs decoy read access. A workload-federation decoy cannot be
deleted: the API would answer 404; c1i refuses it before sending (exit 2) and
points at the service-principal trust. Prints the API's response, which is {};
exit 0 is the success signal. Honors --dry-run.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return sendMutation(cmd, mutation{Method: http.MethodDelete, Path: decoyPath(args[0])})
	},
}

func init() {
	markMutating(decoysDeleteCmd)
	decoysCmd.AddCommand(decoysDeleteCmd)
}
