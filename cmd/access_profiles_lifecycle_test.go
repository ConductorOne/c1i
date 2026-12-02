package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func newCatalogLifecycleFlagCmd() *cobra.Command {
	cmd := &cobra.Command{}
	f := cmd.Flags()
	f.String("display-name", "", "")
	f.String("description", "", "")
	f.String("type", "", "")
	f.Bool("published", false, "")
	f.Bool("visible-to-everyone", false, "")
	f.Bool("request-bundle", false, "")
	f.String("enrollment-behavior", "", "")
	f.String("unenrollment-behavior", "", "")
	f.String("unenrollment-entitlement-behavior", "", "")
	return cmd
}

func stubCatalogClient(t *testing.T, srv *httptest.Server) {
	t.Helper()
	orig := newClient
	newClient = func(_ *cobra.Command, _ string) (*client.Client, error) {
		return client.NewForTesting(srv.URL, srv.Client()), nil
	}
	t.Cleanup(func() { newClient = orig })
}

func withCatalogDryRun(t *testing.T, enabled bool) {
	t.Helper()
	clearViperOverrides(t, "dry_run")
	viper.Set("dry_run", enabled)
}

// TestBuildAccessProfileCreateBodyAllWritableFields verifies that create sends
// every scalar field and preserves explicit false values alongside enum values.
func TestBuildAccessProfileCreateBodyAllWritableFields(t *testing.T) {
	cmd := newCatalogLifecycleFlagCmd()
	for flag, value := range map[string]string{
		"display-name":                      "Engineering",
		"description":                       "eng access",
		"published":                         "false",
		"visible-to-everyone":               "true",
		"request-bundle":                    "false",
		"enrollment-behavior":               "bypass",
		"unenrollment-behavior":             "revoke-unjustified",
		"unenrollment-entitlement-behavior": "enforce",
	} {
		if err := cmd.Flags().Set(flag, value); err != nil {
			t.Fatalf("set --%s: %v", flag, err)
		}
	}

	got, err := buildAccessProfileCreateBody(cmd)
	if err != nil {
		t.Fatalf("buildAccessProfileCreateBody: %v", err)
	}
	want := map[string]any{
		"displayName":                     "Engineering",
		"description":                     "eng access",
		"published":                       false,
		"visibleToEveryone":               true,
		"requestBundle":                   false,
		"enrollmentBehavior":              "REQUEST_CATALOG_ENROLLMENT_BEHAVIOR_BYPASS_ENTITLEMENT_REQUEST_POLICY",
		"unenrollmentBehavior":            "REQUEST_CATALOG_UNENROLLMENT_BEHAVIOR_REVOKE_UNJUSTIFIED",
		"unenrollmentEntitlementBehavior": "REQUEST_CATALOG_UNENROLLMENT_ENTITLEMENT_BEHAVIOR_ENFORCE",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %#v, want %#v", got, want)
	}
}

// TestBuildAccessProfileUpdateBodyPreservesClearsAndExactMask proves omitted
// fields stay out of both the patch and its mask while explicit empty/false do not.
func TestBuildAccessProfileUpdateBodyPreservesClearsAndExactMask(t *testing.T) {
	cmd := newCatalogLifecycleFlagCmd()
	for flag, value := range map[string]string{
		"description":                       "",
		"published":                         "false",
		"enrollment-behavior":               "enforce",
		"unenrollment-entitlement-behavior": "bypass",
	} {
		if err := cmd.Flags().Set(flag, value); err != nil {
			t.Fatalf("set --%s: %v", flag, err)
		}
	}

	got, err := buildAccessProfileUpdateBody(cmd, "cat-1")
	if err != nil {
		t.Fatalf("buildAccessProfileUpdateBody: %v", err)
	}
	want := map[string]any{
		"catalog": map[string]any{
			"id":                              "cat-1",
			"description":                     "",
			"published":                       false,
			"enrollmentBehavior":              "REQUEST_CATALOG_ENROLLMENT_BEHAVIOR_ENFORCE_ENTITLEMENT_REQUEST_POLICY",
			"unenrollmentEntitlementBehavior": "REQUEST_CATALOG_UNENROLLMENT_ENTITLEMENT_BEHAVIOR_BYPASS",
		},
		"updateMask": "description,enrollmentBehavior,unenrollmentEntitlementBehavior,published",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %#v, want %#v", got, want)
	}
}

// TestAccessProfilesUpdateSendsEscapedWrappedPatch drives the command against
// an httptest server so the escaped path, nested catalog, and derived mask are
// verified at the wire rather than inferred from the body builder.
func TestAccessProfilesUpdateSendsEscapedWrappedPatch(t *testing.T) {
	const catalogID = "catalog/id ?#"
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/api/v1/catalogs/catalog%2Fid%20%3F%23" {
			t.Errorf("request = %s %s, want POST escaped catalog path", r.Method, r.URL.EscapedPath())
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Errorf("unmarshal body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()

	resetCmdFlags(t, accessProfilesUpdateCmd)
	stubCatalogClient(t, srv)
	withCatalogDryRun(t, false)
	t.Setenv("C1I_URL", "https://example.invalid")
	_ = accessProfilesUpdateCmd.Flags().Set("description", "")
	_ = accessProfilesUpdateCmd.Flags().Set("visible-to-everyone", "false")

	var out bytes.Buffer
	restoreCmdWriters(t)
	accessProfilesUpdateCmd.SetOut(&out)
	accessProfilesUpdateCmd.SetContext(context.Background())
	if err := accessProfilesUpdateCmd.RunE(accessProfilesUpdateCmd, []string{catalogID}); err != nil {
		t.Fatalf("RunE: %v", err)
	}

	catalog, ok := gotBody["catalog"].(map[string]any)
	if !ok {
		t.Fatalf("catalog = %#v, want object", gotBody["catalog"])
	}
	if !reflect.DeepEqual(catalog, map[string]any{"id": catalogID, "description": "", "visibleToEveryone": false}) {
		t.Errorf("catalog = %#v", catalog)
	}
	if gotBody["updateMask"] != "description,visibleToEveryone" {
		t.Errorf("updateMask = %#v, want exact changed fields", gotBody["updateMask"])
	}
}

// TestBuildAccessProfileUpdateBodyTypeSetsTypeInMask pins that --type birthright
// lands in the catalog object and appears in the update mask.
func TestBuildAccessProfileUpdateBodyTypeSetsTypeInMask(t *testing.T) {
	cmd := newCatalogLifecycleFlagCmd()
	if err := cmd.Flags().Set("type", "birthright"); err != nil {
		t.Fatalf("set --type: %v", err)
	}
	got, err := buildAccessProfileUpdateBody(cmd, "cat-1")
	if err != nil {
		t.Fatalf("buildAccessProfileUpdateBody: %v", err)
	}
	catalog, ok := got["catalog"].(map[string]any)
	if !ok {
		t.Fatalf("catalog key missing or wrong type: %#v", got["catalog"])
	}
	if catalog["type"] != "REQUEST_CATALOG_TYPE_BUNDLE" {
		t.Errorf("catalog.type = %v, want REQUEST_CATALOG_TYPE_BUNDLE", catalog["type"])
	}
	if got["updateMask"] != "type" {
		t.Errorf("updateMask = %v, want type", got["updateMask"])
	}
}

// TestBuildAccessProfileUpdateBodyBirthrightRejectsPublished pins that
// --type birthright + a true --published is rejected (exit 2 path) in update.
func TestBuildAccessProfileUpdateBodyBirthrightRejectsPublished(t *testing.T) {
	cmd := newCatalogLifecycleFlagCmd()
	_ = cmd.Flags().Set("type", "birthright")
	_ = cmd.Flags().Set("published", "true")

	_, err := buildAccessProfileUpdateBody(cmd, "cat-1")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "--published") {
		t.Errorf("error = %q, want it to mention --published", err)
	}
}

// TestBuildAccessProfileUpdateBodyBirthrightRejectsRequestBundle pins the
// other server-refused flag, and that false values are accepted.
func TestBuildAccessProfileUpdateBodyBirthrightRejectsRequestBundle(t *testing.T) {
	cmd := newCatalogLifecycleFlagCmd()
	_ = cmd.Flags().Set("type", "birthright")
	_ = cmd.Flags().Set("request-bundle", "true")

	_, err := buildAccessProfileUpdateBody(cmd, "cat-1")
	if err == nil || !strings.Contains(err.Error(), "--request-bundle") {
		t.Errorf("error = %v, want it to mention --request-bundle", err)
	}

	cmd = newCatalogLifecycleFlagCmd()
	_ = cmd.Flags().Set("type", "birthright")
	_ = cmd.Flags().Set("published", "false")
	_ = cmd.Flags().Set("request-bundle", "false")
	if _, err := buildAccessProfileUpdateBody(cmd, "cat-1"); err != nil {
		t.Fatalf("false bools: %v", err)
	}
}

// TestBuildAccessProfileUpdateBodyAllowsUnknownPrefixedType keeps forward
// compatibility for an unrecognized REQUEST_CATALOG_TYPE_* value.
func TestBuildAccessProfileUpdateBodyAllowsUnknownPrefixedType(t *testing.T) {
	cmd := newCatalogLifecycleFlagCmd()
	_ = cmd.Flags().Set("type", "REQUEST_CATALOG_TYPE_FUTURE")
	if _, err := buildAccessProfileUpdateBody(cmd, "cat-1"); err != nil {
		t.Fatalf("unknown prefixed type: %v", err)
	}
}

// TestBuildAccessProfileUpdateBodyRejectsInvalidType pins the update-only
// server rejections that the create path allows.
func TestBuildAccessProfileUpdateBodyRejectsInvalidType(t *testing.T) {
	for _, typ := range []string{"unspecified", "REQUEST_CATALOG_TYPE_PROFILE"} {
		t.Run(typ, func(t *testing.T) {
			cmd := newCatalogLifecycleFlagCmd()
			_ = cmd.Flags().Set("type", typ)
			if _, err := buildAccessProfileUpdateBody(cmd, "cat-1"); err == nil {
				t.Fatalf("--type %s: expected an error", typ)
			}
		})
	}
}

// TestAccessProfilesDeleteSendsEscapedDelete verifies delete reaches only the
// catalog ID path, including reserved characters that must stay within the ID.
func TestAccessProfilesDeleteSendsEscapedDelete(t *testing.T) {
	const catalogID = "catalog/id ?#"
	var received bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = true
		if r.Method != http.MethodDelete || r.URL.EscapedPath() != "/api/v1/catalogs/catalog%2Fid%20%3F%23" {
			t.Errorf("request = %s %s, want DELETE escaped catalog path", r.Method, r.URL.EscapedPath())
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()

	stubCatalogClient(t, srv)
	withCatalogDryRun(t, false)
	t.Setenv("C1I_URL", "https://example.invalid")

	var out bytes.Buffer
	restoreCmdWriters(t)
	accessProfilesDeleteCmd.SetOut(&out)
	accessProfilesDeleteCmd.SetContext(context.Background())
	if err := accessProfilesDeleteCmd.RunE(accessProfilesDeleteCmd, []string{catalogID}); err != nil {
		t.Fatalf("RunE: %v", err)
	}
	if !received {
		t.Error("delete did not reach the server")
	}
}
