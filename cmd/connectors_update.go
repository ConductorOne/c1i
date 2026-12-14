package cmd

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

var connectorsUpdateCmd = &cobra.Command{
	Use:   "update <connector-id>",
	Short: "Update a connector from a JSON object (pretty JSON)",
	Long: `Update a connector: send a Connector object via --body-file plus an explicit
--update-mask (both required). The object is sent verbatim, with "id" set to
<connector-id>. Start from "connectors get" output without the keys it adds
beside the connector (expanded, appPath, capabilitiesPath, usersPath); the
server refuses those as unknown fields (400). This is how a connector made by
"connectors create" gets its config:

  c1i connectors get <connector-id> --app-id <app-id> \
    | jq 'del(.expanded, .appPath, .capabilitiesPath, .usersPath)
          | .config.configuration |= with_entries(
              select(.value | (has("stringValue") | not) or .stringValue != ""))' \
    > conn.json
  # edit .config.configuration in conn.json
  c1i connectors update <connector-id> --app-id <app-id> --body-file conn.json --update-mask config

Secret-field semantics for config updates: connectors get returns every
stored secret as {"stringValue":""} (the value is redacted, not omitted).
The server treats a {"stringValue":""} in config.configuration as a
delete-this-secret instruction on update (merge). An omitted field is
preserved. The jq recipe above strips the redacted values before you edit
so the round-trip is safe. To explicitly clear a secret, keep the
{"stringValue":""} entry and pass --allow-empty-secrets. An omitted
checkbox (boolValue) field is reset to false on merge.

In the runs checked, the server required the object to carry "config" (else
400, "connector: config is required") and "catalogId" (else 500, "cannot
upgrade app connector version, catalog id is required") whatever the mask
named; it validated config against the catalog entry's schema; and a mask of
displayName or description returned 200 without changing either field.
Mask paths are camelCase; a snake_case path is a 400. A connector that backs
an MCP server is refused by the server (its config type is not one this
endpoint accepts); use "c1i mcp servers update" for those.

--justification is sent as the change's justification.reason.

Prints the updated connector, unwrapped like "connectors get" (id: .id).`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		mask, usingBody, err := bodyFileMask(cmd)
		if err != nil {
			return err
		}
		if !usingBody {
			return connectorUpdateSpec.nothingToUpdate()
		}
		path, _ := cmd.Flags().GetString("body-file")
		connector, err := readJSONFile[map[string]any](cmd, "body-file", path)
		if err != nil {
			return err
		}
		connector["id"] = args[0]

		if maskCoversConnectorConfig(mask) {
			if err := checkConnectorConfigEmptySecrets(cmd, connector); err != nil {
				return err
			}
		}

		body := wrapUpdate("connector", connector, mask)
		addConnectorJustification(cmd, body)

		appID, _ := cmd.Flags().GetString("app-id")
		return sendMutation(cmd, mutation{Method: http.MethodPost, Path: connectorPath(appID, args[0]), Body: body})
	},
}

// maskCoversConnectorConfig reports whether mask includes "config" or a
// sub-path of it. The check is case/underscore insensitive (camelCase and
// snake_case both fold to the same form) since the server rejects
// snake_case mask paths, but callers may pass either.
func maskCoversConnectorConfig(mask string) bool {
	const folded = "config" // foldMaskName("config") == "config"
	for _, p := range strings.Split(mask, ",") {
		fp := foldMaskName(strings.TrimSpace(p))
		if fp == folded || strings.HasPrefix(fp, folded+".") {
			return true
		}
	}
	return false
}

// checkConnectorConfigEmptySecrets refuses a config body that carries
// {stringValue:""} entries in config.configuration unless --allow-empty-secrets
// is set. The server treats those as delete-this-secret; connectors get
// returns every sealed secret in that form, so the documented round-trip
// recipe would silently wipe secrets without this guard.
func checkConnectorConfigEmptySecrets(cmd *cobra.Command, connector map[string]any) error {
	allow, _ := cmd.Flags().GetBool("allow-empty-secrets")
	if allow {
		return nil
	}
	config, ok := connector["config"].(map[string]any)
	if !ok {
		return nil
	}
	configuration, ok := config["configuration"].(map[string]any)
	if !ok {
		return nil
	}
	var danger []string
	for k, v := range configuration {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		sv, hasSV := m["stringValue"]
		if hasSV && sv == "" && len(m) == 1 {
			danger = append(danger, k)
		}
	}
	if len(danger) == 0 {
		return nil
	}
	sort.Strings(danger)
	return &usageError{fmt.Errorf(
		"%d config.configuration field(s) have {\"stringValue\":\"\"} (%s): "+
			"the server treats an empty-string value in a secret field as a delete-this-secret instruction, "+
			"and connectors get returns every sealed secret as {\"stringValue\":\"\"} (redacted). "+
			"Remove those keys from config.configuration to keep the stored secrets, "+
			"or pass --allow-empty-secrets to send them as-is and clear those secrets",
		len(danger), strings.Join(danger, ", "))}
}

// connectorUpdateSpec has no field flags: Update applied only what a full
// object carries, so the body file is the one way in.
var connectorUpdateSpec = &updateSpec{
	alt:   "--body-file with --update-mask",
	scope: []string{"app-id", "body-file", "update-mask", "justification", "allow-empty-secrets"},
}

func init() {
	f := connectorsUpdateCmd.Flags()
	f.String("app-id", "", "Application ID")
	f.String("body-file", "", "Connector JSON object, sent verbatim (file, or \"-\" for stdin); requires --update-mask")
	f.String("update-mask", "", "Comma-separated camelCase field paths to apply (required with --body-file)")
	setBlankHint(connectorsUpdateCmd, "update-mask", updateMaskBlankHint)
	f.String("justification", "", connectorJustificationUsage)
	f.Bool("allow-empty-secrets", false, "Send {\"stringValue\":\"\"} entries in config.configuration as-is, clearing those secrets on the server")
	ownBodyKeys(connectorsUpdateCmd, "body-file", argBodyKeys(0, "<connector-id>", "id"))
	markRequired(connectorsUpdateCmd, "app-id")
	registerUpdateSpec(connectorsUpdateCmd, connectorUpdateSpec)
	markMutating(connectorsUpdateCmd)
	connectorsCmd.AddCommand(connectorsUpdateCmd)
}
