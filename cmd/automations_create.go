package cmd

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"
)

var automationsCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create an automation (pretty JSON)",
	Long: `Create an automation.

--steps-file is a JSON array sent as automationSteps; --triggers-file a JSON
array sent as triggers. Each step requires a non-empty stepName and exactly one
step kind, for example:
  [{"stepName":"wait","waitForDuration":{"duration":"5s"}}]
Durations are protobuf duration strings ("5s", "7200s"); Go-style values such
as "2h" are rejected. Use "c1i docs schema AutomationStep" for the component
schema and "c1i docs endpoint /api/v1/automations" for the endpoint schemas.
An automation
with no triggers runs only through "automations execute". A step naming
evaluateExpressions or createRevokeTasks (either spelling, here or in
--body-file) exits 2 before anything is sent (a JSON "null" value means
unset, not a use): the server 400s both as no longer supported, the latter in
favor of createRevokeTasksV2.

--body-file is the full CreateAutomationRequest, sent verbatim, for fields the
flags don't cover (circuitBreakerMax/circuitBreakerPeriod, draft steps and
triggers, appId, annotations, context). It is mutually exclusive with every
other flag here. Only one of --body-file, --steps-file and --triggers-file can
read stdin ("-"). Omitting --enabled leaves the server default (false). An
enabled creation with no steps exits 2 before the request: the API otherwise
returns a 500 "steps cannot be nil". Create it disabled, add steps, then enable
it with "automations update --enabled".

Prints the automation as pretty JSON, unwrapped like "automations get": the id
is .id. The response's webhookCapabilityUrl and webhookHmacSecret stay
top-level siblings. Honors --dry-run.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := buildAutomationCreateBody(cmd)
		if err != nil {
			return err
		}
		return sendMutation(cmd, mutation{Method: http.MethodPost, Path: "/api/v1/automations", Body: body},
			secretBearing(secretAutomationWebhook))
	},
}

var automationCreateFieldFlags = []string{"display-name", "description", "enabled", "steps-file", "triggers-file"}

func buildAutomationCreateBody(cmd *cobra.Command) (map[string]any, error) {
	n := 0
	for _, f := range []string{"body-file", "steps-file", "triggers-file"} {
		if mustGetString(cmd, f) == "-" {
			n++
		}
	}
	if n > 1 {
		return nil, &usageError{errors.New(`only one of --body-file, --steps-file and --triggers-file can read stdin ("-")`)}
	}

	if flagGiven(cmd, "body-file") {
		for _, f := range automationCreateFieldFlags {
			if flagGiven(cmd, f) {
				return nil, &usageError{fmt.Errorf("--body-file is mutually exclusive with --%s", f)}
			}
		}
		body, err := readJSONFile[map[string]any](cmd, "body-file", mustGetString(cmd, "body-file"))
		if err != nil {
			return nil, err
		}
		if err := refuseDeprecatedAutomationSteps(body); err != nil {
			return nil, err
		}
		if err := refuseEnabledAutomationWithoutSteps(body); err != nil {
			return nil, err
		}
		return body, nil
	}

	displayName := mustGetString(cmd, "display-name")
	if displayName == "" {
		return nil, &usageError{errors.New("--display-name is required (or pass --body-file)")}
	}
	body := map[string]any{"displayName": displayName}
	if v := mustGetString(cmd, "description"); v != "" {
		body["description"] = v
	}
	if flagGiven(cmd, "enabled") {
		enabled, _ := cmd.Flags().GetBool("enabled")
		body["enabled"] = enabled
	}
	for _, fk := range [][2]string{{"steps-file", "automationSteps"}, {"triggers-file", "triggers"}} {
		flag, key := fk[0], fk[1]
		path := mustGetString(cmd, flag)
		if path == "" {
			continue
		}
		arr, err := readJSONFile[[]any](cmd, flag, path)
		if err != nil {
			return nil, err
		}
		body[key] = arr
	}
	if err := refuseDeprecatedAutomationSteps(body); err != nil {
		return nil, err
	}
	if err := refuseEnabledAutomationWithoutSteps(body); err != nil {
		return nil, err
	}
	return body, nil
}

// refuseEnabledAutomationWithoutSteps turns the server's 500 "steps cannot be
// nil" into a local usage error.
func refuseEnabledAutomationWithoutSteps(body map[string]any) error {
	enabled, _ := body["enabled"].(bool)
	if !enabled {
		return nil
	}
	raw, _, err := bodyField(body, "automationSteps")
	if err != nil {
		return err
	}
	steps, _ := raw.([]any)
	if len(steps) == 0 {
		return &usageError{errors.New("an enabled automation requires at least one step; create it disabled, add steps, then enable it with \"automations update --enabled\"")}
	}
	return nil
}

func init() {
	f := automationsCreateCmd.Flags()
	f.String("display-name", "", "Display name ("+displayNameRule+") (required unless --body-file)")
	f.String("description", "", "Description")
	f.Bool("enabled", false, "Create enabled (--enabled) or disabled (--enabled=false); omit to send neither")
	f.String("steps-file", "", "JSON array of AutomationStep objects, sent as automationSteps (each needs stepName; durations are protobuf strings such as 5s, not 2h; file, or \"-\" for stdin)")
	f.String("triggers-file", "", "JSON array of AutomationTrigger objects, sent as triggers (file, or \"-\" for stdin)")
	allowEmpty(automationsCreateCmd, emptyIsOmitted, "description", "steps-file", "triggers-file")
	f.String("body-file", "", "Full CreateAutomationRequest JSON body, verbatim (file, or \"-\" for stdin); mutually exclusive with the flags above")
	markMutating(automationsCreateCmd)
	automationsCmd.AddCommand(automationsCreateCmd)
}
