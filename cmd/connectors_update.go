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
          | if .config.configuration then .config.configuration |= with_entries(select(.value
              | . != null and if .stringValue != null then .stringValue != ""
                else .keyValues != null or .stringMap != null or .intValue != null end))
            else . end' \
    > conn.json
  # edit .config.configuration in conn.json
  c1i connectors update <connector-id> --app-id <app-id> --body-file conn.json --update-mask config

"connectors get" returns a stored secret string value as stringValue ""
(redacted). An empty value sent for a secret string field deletes that secret.
c1i cannot tell secret fields from others, so whatever the mask it refuses
(exit 2) an empty config.configuration value: a null entry, a stringValue (or
string_value) of "", or an entry that sets none of stringValue, keyValues,
stringMap and intValue to a non-null value (null counts as unset).
--allow-empty-secrets sends such values as-is. The jq step above drops them.
In the runs checked, an omitted string or secret field was kept; an omitted
checkbox field was reset to false.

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

		if err := checkConnectorConfigEmptySecrets(cmd, connector); err != nil {
			return err
		}

		body := wrapUpdate("connector", connector, mask)
		addConnectorJustification(cmd, body)

		appID, _ := cmd.Flags().GetString("app-id")
		return sendMutation(cmd, mutation{Method: http.MethodPost, Path: connectorPath(appID, args[0]), Body: body})
	},
}

// checkConnectorConfigEmptySecrets refuses empty configuration values (an
// empty secret deletes it) unless --allow-empty-secrets.
func checkConnectorConfigEmptySecrets(cmd *cobra.Command, connector map[string]any) error {
	if allow, _ := cmd.Flags().GetBool("allow-empty-secrets"); allow {
		return nil
	}
	config, ok, err := bodyFieldAs[map[string]any](connector, "config")
	if err != nil || !ok {
		return err
	}
	configuration, ok, err := bodyFieldAs[map[string]any](config, "configuration")
	if err != nil || !ok {
		return err
	}
	keys := make([]string, 0, len(configuration))
	for k := range configuration {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var empty []string
	for _, k := range keys {
		blank, err := connectorConfigValueEmpty(configuration[k])
		if err != nil {
			return err
		}
		if blank {
			empty = append(empty, k)
		}
	}
	if len(empty) == 0 {
		return nil
	}
	return &usageError{fmt.Errorf(
		"%d config.configuration value(s) are empty (%s): an empty value sent for a secret string field deletes that secret, "+
			"and connectors get returns a stored secret string value as stringValue \"\" (redacted). "+
			"Remove those keys to keep the stored values, or pass --allow-empty-secrets to send them as-is",
		len(empty), strings.Join(empty, ", "))}
}

// connectorConfigValueEmpty reports whether an EnvValue carries no value: the
// server reads an unset oneof as stringValue "", which deletes a secret string
// field.
func connectorConfigValueEmpty(raw any) (bool, error) {
	if raw == nil {
		return true, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return false, nil
	}
	sv, _, err := bodyField(m, "stringValue")
	if err != nil {
		return false, err
	}
	if sv != nil {
		s, ok := sv.(string)
		return ok && s == "", nil
	}
	for _, arm := range []string{"keyValues", "stringMap", "intValue"} {
		v, _, err := bodyField(m, arm)
		if err != nil {
			return false, err
		}
		if v != nil {
			return false, nil
		}
	}
	return true, nil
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
	f.Bool("allow-empty-secrets", false, "Send empty config.configuration values as-is (an empty secret deletes that secret)")
	ownBodyKeys(connectorsUpdateCmd, "body-file", argBodyKeys(0, "<connector-id>", "id"))
	markRequired(connectorsUpdateCmd, "app-id")
	registerUpdateSpec(connectorsUpdateCmd, connectorUpdateSpec)
	markMutating(connectorsUpdateCmd)
	connectorsCmd.AddCommand(connectorsUpdateCmd)
}
