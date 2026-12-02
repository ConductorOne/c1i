package cmd

import (
	"fmt"
	"net/http"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/spf13/cobra"
)

var accessProfilesBundleAutomationCmd = &cobra.Command{
	Use:   "bundle-automation",
	Short: "Manage an access profile's bundle automation",
	Long: `Manage the automation that grants an access profile's bundled entitlements.

Create and set take a JSON object through --body-file (or "-" for stdin). The
supported fields are createTasks, disableCircuitBreaker, enabled, entitlements,
and cel. entitlements contains entitlementRefs (an array of objects with exactly
appId and id). cel is a conditions object with a non-empty expression string:
{"cel":{"expression":"<CEL>"}}. entitlements and cel are the two alternatives
for the required conditions: pass exactly one. To disable via entitlements, pass
{"entitlements":{"entitlementRefs":[]}}. The tenant must have the bundle-
automation CEL feature enabled before the server accepts a cel condition.
Run optionally takes --refs-file with the entitlement reference array.`,
}

var accessProfilesBundleAutomationGetCmd = &cobra.Command{
	Use:   "get <access-profile-id>",
	Short: "Get an access profile's bundle automation (pretty JSON)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return getResource(cmd, bundleAutomationPath(args[0]), nil, "requestCatalogId")
	},
}

var accessProfilesBundleAutomationCreateCmd = &cobra.Command{
	Use:   "create <access-profile-id>",
	Short: "Create an access profile's bundle automation (pretty JSON)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := readBundleAutomationBody(cmd)
		if err != nil {
			return err
		}
		return sendMutation(cmd, mutation{Method: http.MethodPost, Path: bundleAutomationPath(args[0]) + "/create", Body: body, Unwrap: byID("requestCatalogId")})
	},
}

var accessProfilesBundleAutomationSetCmd = &cobra.Command{
	Use:   "set <access-profile-id>",
	Short: "Set an access profile's bundle automation (pretty JSON)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := readBundleAutomationBody(cmd)
		if err != nil {
			return err
		}
		return sendMutation(cmd, mutation{Method: http.MethodPost, Path: bundleAutomationPath(args[0]), Body: body, Unwrap: byID("requestCatalogId")})
	},
}

var accessProfilesBundleAutomationDeleteCmd = &cobra.Command{
	Use:   "delete <access-profile-id>",
	Short: "Delete an access profile's bundle automation (pretty JSON)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return sendMutation(cmd, mutation{Method: http.MethodDelete, Path: bundleAutomationPath(args[0])})
	},
}

var accessProfilesBundleAutomationResumeCmd = &cobra.Command{
	Use:   "resume <access-profile-id>",
	Short: "Resume a paused access profile bundle automation (pretty JSON)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return sendMutation(cmd, mutation{Method: http.MethodPost, Path: bundleAutomationPath(args[0]) + "/resume", Body: map[string]any{}, Unwrap: byID("requestCatalogId")})
	},
}

var accessProfilesBundleAutomationRunCmd = &cobra.Command{
	Use:   "run <access-profile-id>",
	Short: "Run an access profile's bundle automation (pretty JSON)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]any{}
		refsFile, _ := cmd.Flags().GetString("refs-file")
		if refsFile != "" {
			refs, err := readJSONFile[[]any](cmd, "refs-file", refsFile)
			if err != nil {
				return err
			}
			if err := validateAppEntitlementRefs(refs, "refs"); err != nil {
				return err
			}
			body["refs"] = refs
		}
		return sendMutation(cmd, mutation{Method: http.MethodPost, Path: bundleAutomationPath(args[0]) + "/run", Body: body, Unwrap: byID("requestCatalogId")})
	},
}

func bundleAutomationPath(accessProfileID string) string {
	return client.Path("/api/v1/catalogs/%s/bundle_automation", accessProfileID)
}

func readBundleAutomationBody(cmd *cobra.Command) (map[string]any, error) {
	bodyFile, _ := cmd.Flags().GetString("body-file")
	if bodyFile == "" {
		return nil, &usageError{fmt.Errorf("--body-file is required")}
	}
	body, err := readJSONFile[map[string]any](cmd, "body-file", bodyFile)
	if err != nil {
		return nil, err
	}
	if err := validateBundleAutomationBody(body); err != nil {
		return nil, err
	}
	return body, nil
}

func validateBundleAutomationBody(body map[string]any) error {
	if body == nil {
		return &usageError{fmt.Errorf("bundle automation body must be a JSON object")}
	}

	for key := range body {
		known := false
		for _, field := range []string{"createTasks", "disableCircuitBreaker", "enabled", "entitlements", "cel"} {
			known = known || isFieldSpelling(key, field)
		}
		if !known {
			return &usageError{fmt.Errorf("unsupported bundle automation field %q", key)}
		}
	}
	for _, field := range []string{"createTasks", "disableCircuitBreaker", "enabled"} {
		value, key, err := bodyField(body, field)
		if err != nil {
			return err
		}
		if _, ok := value.(bool); key != "" && !ok {
			return &usageError{fmt.Errorf("%s must be a JSON boolean", key)}
		}
	}
	celValue, celKey, err := bodyField(body, "cel")
	if err != nil {
		return err
	}
	if celValue != nil {
		if err := validateCELExpressionObject(celKey, celValue); err != nil {
			return err
		}
	}
	entValue, _, err := bodyField(body, "entitlements")
	if err != nil {
		return err
	}
	if entValue != nil {
		entitlements, ok := entValue.(map[string]any)
		if !ok {
			return &usageError{fmt.Errorf("entitlements must be a JSON object")}
		}
		for nestedKey := range entitlements {
			if !isFieldSpelling(nestedKey, "entitlementRefs") {
				return &usageError{fmt.Errorf("entitlements contains unsupported field %q", nestedKey)}
			}
		}
		nestedValue, nestedKey, err := bodyField(entitlements, "entitlementRefs")
		if err != nil {
			return err
		}
		if nestedValue != nil {
			refs, ok := nestedValue.([]any)
			if !ok {
				return &usageError{fmt.Errorf("entitlements.%s must be a JSON array", nestedKey)}
			}
			if err := validateAppEntitlementRefs(refs, "--body-file entitlements."+nestedKey); err != nil {
				return err
			}
		}
	}
	if entValue == nil && celValue == nil {
		return &usageError{fmt.Errorf("entitlements or cel is required: the server requires conditions to create or set bundle automation (pass {\"entitlements\":{\"entitlementRefs\":[]}} for no entitlements)")}
	}
	if entValue != nil && celValue != nil {
		return &usageError{fmt.Errorf("entitlements and cel are mutually exclusive: the server accepts exactly one conditions field")}
	}
	return nil
}

func init() {
	accessProfilesBundleAutomationCreateCmd.Flags().String("body-file", "", "Bundle automation JSON object (file, or \"-\" for stdin)")
	accessProfilesBundleAutomationSetCmd.Flags().String("body-file", "", "Bundle automation JSON object (file, or \"-\" for stdin)")
	annotateRequired(accessProfilesBundleAutomationCreateCmd, "body-file")
	annotateRequired(accessProfilesBundleAutomationSetCmd, "body-file")
	accessProfilesBundleAutomationRunCmd.Flags().String("refs-file", "", "JSON array of AppEntitlementRef objects to run (file, or \"-\" for stdin)")
	allowEmpty(accessProfilesBundleAutomationRunCmd, emptyIsOmitted, "refs-file")

	for _, c := range []*cobra.Command{
		accessProfilesBundleAutomationCreateCmd,
		accessProfilesBundleAutomationSetCmd,
		accessProfilesBundleAutomationDeleteCmd,
		accessProfilesBundleAutomationResumeCmd,
		accessProfilesBundleAutomationRunCmd,
	} {
		markMutating(c)
	}
	accessProfilesBundleAutomationCmd.AddCommand(
		accessProfilesBundleAutomationGetCmd,
		accessProfilesBundleAutomationCreateCmd,
		accessProfilesBundleAutomationSetCmd,
		accessProfilesBundleAutomationDeleteCmd,
		accessProfilesBundleAutomationResumeCmd,
		accessProfilesBundleAutomationRunCmd,
	)
	accessProfilesCmd.AddCommand(accessProfilesBundleAutomationCmd)
}
