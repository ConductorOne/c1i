package cmd

import (
	"errors"
	"net/http"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/spf13/cobra"
)

var automationsUpdateCmd = &cobra.Command{
	Use:   "update <automation-id>",
	Short: "Update an automation (pretty JSON)",
	Long: `Update an automation's display name, description, enabled state, steps or triggers.

The API requires {"automation": {...}, "updateMask": "..."}; this command
builds it. The mask is derived exactly from the flags you pass: an explicit
--enabled=false or an empty --description is a change, an omitted flag is
left alone. A blank --display-name (empty, whitespace or invisible-only)
exits 2, nothing sent (the server answers "" with a 500, "display_name is
required").

--steps-file is a JSON array sent as automationSteps; --triggers-file a JSON
array sent as triggers. Each sets its path in the update mask automatically
and can be combined with --display-name, --description, and --enabled.
Neither adds draftAutomationSteps or draftTriggers to the mask. Masking
triggers replaces the published triggers and increments currentVersion;
isDraft and draftTriggers stay as they were. Each step needs stepName;
durations are protobuf strings such as "5s"; see "c1i docs schema
AutomationStep". Only one of --steps-file and --triggers-file can read
stdin ("-"). The server accepts --enabled on an automation with isDraft
true, and leaves isDraft as it was.

For draft steps and triggers, circuit breaker or other fields, pass an
Automation object via --body-file plus an explicit --update-mask (both
required together, mutually exclusive with the flags above). The object is
sent verbatim, with "id" set to <automation-id>. Mask paths are camelCase,
comma-separated; spaces around them are trimmed. An unknown camelCase path
is a 400, "invalid update_mask"; a snake_case path is a 400,
"FieldMask.paths contains invalid path" (both exit 2).

A step naming evaluateExpressions or createRevokeTasks (either spelling) in
automationSteps or draftAutomationSteps, from --steps-file or --body-file,
exits 2 before anything is sent (a JSON "null" value means unset, not a
use): the server 400s both as no longer supported, the latter in favor of
createRevokeTasksV2.

Prints the automation as pretty JSON, unwrapped like "automations get": the
id is .id. The response's webhookCapabilityUrl and webhookHmacSecret stay
top-level siblings.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := buildAutomationUpdateBody(cmd, args[0])
		if err != nil {
			return &usageError{err}
		}

		path := client.Path("/api/v1/automations/%s", args[0])
		return sendMutation(cmd, mutation{Method: http.MethodPost, Path: path, Body: body},
			secretBearing(secretAutomationWebhook))
	},
}

var automationUpdateSpec = &updateSpec{
	fields: []updateField{
		strUpdate("display-name", "displayName"),
		strUpdate("description", "description"),
		boolUpdate("enabled", "enabled"),
		hookUpdate([]string{"steps-file"}, applyAutomationFileFlag("steps-file", "automationSteps")),
		hookUpdate([]string{"triggers-file"}, applyAutomationFileFlag("triggers-file", "triggers")),
	},
	alt:   "--body-file with --update-mask",
	scope: []string{"body-file", "update-mask"},
}

// applyAutomationFileFlag returns the mask path it set, so update can use it
// as a hookUpdate; create ignores it.
func applyAutomationFileFlag(flag, key string) func(cmd *cobra.Command, obj map[string]any) ([]string, error) {
	return func(cmd *cobra.Command, obj map[string]any) ([]string, error) {
		if !flagGiven(cmd, flag) {
			return nil, nil
		}
		path := mustGetString(cmd, flag)
		arr, err := readJSONFile[[]any](cmd, flag, path)
		if err != nil {
			return nil, err
		}
		obj[key] = arr
		return []string{key}, nil
	}
}

func buildAutomationUpdateBody(cmd *cobra.Command, id string) (map[string]any, error) {
	if mustGetString(cmd, "steps-file") == "-" && mustGetString(cmd, "triggers-file") == "-" {
		return nil, errors.New(`only one of --steps-file and --triggers-file can read stdin ("-")`)
	}

	f := cmd.Flags()
	mask, usingBody, err := bodyFileMask(cmd, automationUpdateSpec.flagNames()...)
	if err != nil {
		return nil, err
	}

	var automation map[string]any
	if usingBody {
		bodyFile, _ := f.GetString("body-file")
		automation, err = readJSONFile[map[string]any](cmd, "body-file", bodyFile)
		if err != nil {
			return nil, err
		}
	} else {
		automation = map[string]any{}
		if mask, err = automationUpdateSpec.buildUpdateMask(cmd, automation); err != nil {
			return nil, err
		}
	}

	automation["id"] = id
	if err := refuseDeprecatedAutomationSteps(automation); err != nil {
		return nil, err
	}
	return wrapUpdate("automation", automation, mask), nil
}

func init() {
	f := automationsUpdateCmd.Flags()
	f.String("display-name", "", "New display name (omit to leave unchanged; "+displayNameRule+")")
	// The server answers an empty name with a 500.
	setBlankHint(automationsUpdateCmd, "display-name", `the server rejects it with "display_name is required"`)
	f.String("description", "", `New description; "" is sent as an empty value (omit to leave unchanged)`)
	allowEmpty(automationsUpdateCmd, emptyIsSent, "description")
	f.Bool("enabled", false, "Enable (--enabled) or disable (--enabled=false) the automation (omit to leave unchanged)")
	f.String("steps-file", "", "JSON array of AutomationStep objects, sent as automationSteps; adds automationSteps to the mask (each needs stepName; durations are protobuf strings such as 5s, not 2h; file, or \"-\" for stdin)")
	f.String("triggers-file", "", "JSON array of AutomationTrigger objects, sent as triggers; adds triggers to the mask (file, or \"-\" for stdin)")
	allowEmpty(automationsUpdateCmd, emptyIsOmitted, "steps-file", "triggers-file")
	f.String("body-file", "", "Automation JSON object, sent verbatim (file, or \"-\" for stdin); requires --update-mask; mutually exclusive with the flags above")
	f.String("update-mask", "", bodyFileMaskUsage)
	setBlankHint(automationsUpdateCmd, "update-mask", updateMaskBlankHint)
	ownBodyKeys(automationsUpdateCmd, "body-file", argBodyKeys(0, "<automation-id>", "id"))
	registerUpdateSpec(automationsUpdateCmd, automationUpdateSpec)
	markMutating(automationsUpdateCmd)
	automationsCmd.AddCommand(automationsUpdateCmd)
}
