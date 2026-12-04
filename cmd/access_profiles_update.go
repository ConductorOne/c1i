package cmd

import (
	"net/http"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/spf13/cobra"
)

var accessProfilesUpdateCmd = &cobra.Command{
	Use:   "update <access-profile-id>",
	Short: "Update an access profile (pretty JSON)",
	Long: `Update writable access-profile fields.

The API requires {"catalog": {"id": "...", ...}, "updateMask": "..."}.
The update mask is derived exactly from the flags you pass: an explicit false
or empty --description is a change, while an omitted flag is left alone.
A blank --display-name (empty, whitespace or invisible-only) exits 2 before
anything is sent; display names cannot be cleared.

Behavior flags accept their short values (for example, "bypass", "enforce",
"revoke-all") or the full REQUEST_CATALOG_* enum value.

--type changes the access profile type: catalog maps to
REQUEST_CATALOG_TYPE_CATALOG, birthright/role to REQUEST_CATALOG_TYPE_BUNDLE,
and hybrid to REQUEST_CATALOG_TYPE_CATALOG_AND_BUNDLE. The server calls catalog
"Requestable" in one refusal, so do not treat that word as a fourth type.
Changing type requires access profile types to be enabled for your tenant.
Changing a published profile to birthright returns 400 "turn off requests before
changing the profile type to Birthright"; unpublish it first. A profile with
profile membership requests enabled (requestBundle) must have
--request-bundle=false applied in a separate update before changing to
birthright; the server returns 400 "turn off profile membership requests before
changing the profile type". With --type birthright, a true --published or
--request-bundle is rejected client-side (exit 2): the server refuses those with
"does not support entitlement request settings" and "does not support profile
membership requests" respectively. A true --request-bundle also requires a
hybrid profile; the server refuses it on catalog profiles too.

Prints the updated profile as pretty JSON, unwrapped like "access-profiles
get" (the id is .id). --fields is a usage error on a mutation.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := buildAccessProfileUpdateBody(cmd, args[0])
		if err != nil {
			return &usageError{err}
		}

		return sendMutation(cmd, mutation{Method: http.MethodPost, Path: client.Path("/api/v1/catalogs/%s", args[0]), Body: body})
	},
}

// buildAccessProfileUpdateBody builds the Update request wrapper from changed
// flags. The catalog ID is part of the nested object and each mask path matches
// exactly one supplied catalog field.
func buildAccessProfileUpdateBody(cmd *cobra.Command, id string) (map[string]any, error) {
	catalog := map[string]any{"id": id}
	mask, err := catalogFields.buildUpdateMask(cmd, catalog)
	if err != nil {
		return nil, err
	}
	if err := validateCatalogType(catalog, true); err != nil {
		return nil, err
	}
	if err := validateBirthrightConstraints(cmd, catalog); err != nil {
		return nil, err
	}
	return wrapUpdate("catalog", catalog, mask), nil
}

func init() {
	f := accessProfilesUpdateCmd.Flags()
	f.String("display-name", "", "New display name (omit to leave unchanged; "+displayNameRule+")")
	f.String("description", "", `New description; "" clears it (omit to leave unchanged)`)
	allowEmpty(accessProfilesUpdateCmd, emptyIsSent, "description")
	f.String("type", "", "New access profile type: birthright, catalog, or hybrid (or a full REQUEST_CATALOG_TYPE_* name; unspecified is create-only and PROFILE is refused) (omit to leave unchanged; not supported by all tenants; birthright profiles reject true --published and --request-bundle)")
	f.Bool("published", false, "Publish or unpublish the access profile (omit to leave unchanged; true is not allowed with --type birthright)")
	f.Bool("visible-to-everyone", false, "Set whether every user can see the access profile (omit to leave unchanged); visibility additions are refused while this is true, but requestable additions may still be accepted")
	f.Bool("request-bundle", false, "Set whether all profile entitlements can be requested together (omit to leave unchanged; true requires a hybrid profile, the stored type when --type is omitted; the server refuses it on birthright and catalog)")
	f.String("enrollment-behavior", "", "Enrollment request-policy behavior: "+catalogEnrollmentFlag.usage()+` (omit to leave unchanged; "" is sent and the server rejects it as an invalid enum)`)
	f.String("unenrollment-behavior", "", "Unenrollment behavior: "+catalogUnenrollmentFlag.usage()+` (omit to leave unchanged; "" is sent and the server rejects it as an invalid enum)`)
	f.String("unenrollment-entitlement-behavior", "", "Unenrollment entitlement revoke-policy behavior: "+catalogUnenrollmentEntitlementFlag.usage()+` (omit to leave unchanged; "" is sent and the server rejects it as an invalid enum)`)
	allowEmpty(accessProfilesUpdateCmd, emptyIsSent, "enrollment-behavior", "unenrollment-behavior", "unenrollment-entitlement-behavior")
	registerUpdateSpec(accessProfilesUpdateCmd, catalogFields)
	accessProfilesUpdateCmd.Long += `

--enrollment-behavior unspecified is accepted by the server and resets the
setting to its default (measured: ENFORCE becomes BYPASS), so it can change the
current value; --unenrollment-behavior unspecified resets to
LEAVE_ACCESS_AS_IS. The reset value for --unenrollment-entitlement-behavior was
not measured.`
	markMutating(accessProfilesUpdateCmd)
	accessProfilesCmd.AddCommand(accessProfilesUpdateCmd)
}
