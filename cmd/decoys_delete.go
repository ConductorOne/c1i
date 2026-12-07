package cmd

import (
	"net/http"

	"github.com/spf13/cobra"
)

var decoysDeleteCmd = &cobra.Command{
	Use:   "delete <decoy-id>",
	Short: "Delete a decoy",
	Long: `Delete a decoy by ID. The API soft-deletes the decoy; its documented
contract also disables the paired credential row (the credential is not
erased), but the projection has no deletedAt
field, so "decoys get" still returns the decoy at exit 0 (disabled stays false),
and "decoys update" and "decoys rotate" still succeed on it; only "list" and
"search" omit it. A repeat delete exits 0. A workload-federation decoy cannot be
deleted (the API answers 404); remove its service-principal trust instead.
Prints the API's response, which is {}; exit 0 is the success signal. Honors
--dry-run.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return sendMutation(cmd, mutation{Method: http.MethodDelete, Path: decoyPath(args[0])})
	},
}

func init() {
	markMutating(decoysDeleteCmd)
	decoysCmd.AddCommand(decoysDeleteCmd)
}
