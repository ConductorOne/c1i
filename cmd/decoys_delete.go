package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/ConductorOne/c1i/internal/client"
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
		id := args[0]
		return sendMutation(cmd, mutation{Method: http.MethodDelete, Path: decoyPath(id)},
			withPreRead(preRead{Run: func(ctx context.Context, c *client.Client, _ *mutation) ([]resolvedID, error) {
				data, err := c.Get(ctx, decoyPath(id), nil)
				if err != nil {
					return nil, fmt.Errorf("API error: %w", err)
				}
				raw, err := resourceAt(data, "id", []string{"decoy"})
				if err != nil {
					return nil, err
				}
				var decoy struct {
					Kind string `json:"kind"`
				}
				if err := json.Unmarshal(raw, &decoy); err != nil {
					return nil, &nonJSONResponseError{fmt.Errorf("failed to parse the decoy: %w", err)}
				}
				if decoy.Kind == "DECOY_KIND_WORKLOAD_FEDERATION" {
					return nil, &usageError{fmt.Errorf("decoy %s is a workload-federation decoy, which the API cannot delete; remove its service-principal trust instead", id)}
				}
				return nil, nil
			}}))
	},
}

func init() {
	markMutating(decoysDeleteCmd)
	decoysCmd.AddCommand(decoysDeleteCmd)
}
