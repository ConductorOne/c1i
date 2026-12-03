package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/spf13/cobra"
)

var decoysUpdateSpec = &updateSpec{fields: []updateField{
	strUpdate("display-name", "displayName"),
	strUpdate("description", "description"),
	boolUpdate("disabled", "disabled"),
	hookUpdate([]string{"annotation"}, func(cmd *cobra.Command, obj map[string]any) ([]string, error) {
		if !flagGiven(cmd, "annotation") {
			return nil, nil
		}
		pairs, err := repeatableStringFlag(cmd, "annotation")
		if err != nil {
			return nil, err
		}
		annotations, err := parseKeyValueFlag(pairs, "annotation", jsonKeyValues)
		if err != nil {
			return nil, err
		}
		obj["annotations"] = annotations
		return []string{"annotations"}, nil
	}),
}}

var decoysUpdateCmd = &cobra.Command{
	Use:   "update <decoy-id>",
	Short: "Update a decoy's display name, description, annotations, or admin-disabled state",
	Long: `Update a decoy. Only the flags you pass are sent, and each is named in the
update mask; with no field flag it exits 2.

--annotation key=value (repeatable) follows the server's own per-key PATCH
semantics on annotations: a key you pass overwrites that key, a key you omit
stays unchanged, and key= (an empty value) deletes that key.

Never changes the decoy's kind, and never returns secret material — only
"decoys rotate" vends a new one, and workload-federation decoys cannot be
rotated. Without --display-name, update first reads the decoy and resends its
stored displayName; that read runs with --dry-run too and needs decoy read
access. Prints the decoy, unwrapped like "decoys get": the id is .id. Honors
--dry-run.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id := args[0]
		fields := map[string]any{}
		mask, err := decoysUpdateSpec.buildUpdateMask(cmd, fields)
		if err != nil {
			return err
		}
		fields["id"] = id
		var opts []mutationOpt
		if !flagGiven(cmd, "display-name") {
			opts = append(opts, withPreRead(preRead{Run: func(ctx context.Context, c *client.Client, _ *mutation) ([]resolvedID, error) {
				name, err := decoyDisplayName(ctx, c, id)
				if err != nil {
					return nil, err
				}
				fields["displayName"] = name
				return nil, nil
			}}))
		}
		return sendMutation(cmd, mutation{Method: http.MethodPatch, Path: decoyPath(id), Body: wrapUpdate("decoy", fields, mask)}, opts...)
	},
}

// decoyDisplayName reads the decoy's stored display name for a partial update.
// The server validates Decoy.DisplayName on every update, even when updateMask
// excludes it, so the body must carry the existing name.
func decoyDisplayName(ctx context.Context, c *client.Client, id string) (string, error) {
	data, err := c.Get(ctx, decoyPath(id), nil)
	if err != nil {
		return "", fmt.Errorf("API error: %w", err)
	}
	raw, err := resourceAt(data, "id", []string{"decoy"})
	if err != nil {
		return "", err
	}
	var decoy map[string]any
	if err := json.Unmarshal(raw, &decoy); err != nil {
		return "", &nonJSONResponseError{fmt.Errorf("failed to parse the decoy: %w", err)}
	}
	name, _ := decoy["displayName"].(string)
	if name == "" {
		return "", &nonJSONResponseError{fmt.Errorf("decoy %s has no displayName to send with the update", id)}
	}
	return name, nil
}

func init() {
	c := decoysUpdateCmd
	f := c.Flags()
	f.String("display-name", "", "New display name (omit to leave unchanged; "+displayNameRule+")")
	f.String("description", "", `New description (omit to leave unchanged; "" is sent as an empty value)`)
	allowEmpty(c, emptyIsSent, "description")
	f.Bool("disabled", false, "Admin-disable (or re-enable with --disabled=false) the decoy")
	addRepeatableStringFlag(c, "annotation", decoyAnnotationFlagUsage+"; overwrites that key, key= deletes it, an omitted key is unchanged")
	registerUpdateSpec(c, decoysUpdateSpec)
	markMutating(c)
	decoysCmd.AddCommand(c)
}
