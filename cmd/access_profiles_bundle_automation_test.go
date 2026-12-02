package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func writeJSONFile(t *testing.T, name, content string) string {
	t.Helper()
	path := t.TempDir() + "/" + name
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("writing %s: %v", name, err)
	}
	return path
}

func enableBundleAutomationDryRun(t *testing.T) {
	t.Helper()
	clearViperOverrides(t, "dry_run")
	viper.Set("dry_run", true)
	t.Setenv("C1I_URL", "https://example.invalid") // a preview resolves the URL first
}

// TestBundleAutomationMutationsDryRun proves all five mutating leaves render
// the exact method, escaped route, and payload that they would send, without
// credentials or a network request. It covers both body-file forms and the
// optional run refs-file form, whose AppEntitlementRef values must stay nested
// under refs rather than being sent as a bare array.
func TestBundleAutomationMutationsDryRun(t *testing.T) {
	bodyFile := writeJSONFile(t, "bundle.json", `{
		"createTasks": true,
		"disableCircuitBreaker": false,
		"enabled": true,
		"entitlements": {"entitlementRefs": [{"appId": "app-1", "id": "ent-1"}]}
	}`)
	refsFile := writeJSONFile(t, "refs.json", `[{"appId": "app-1", "id": "ent-1"}]`)

	t.Setenv("C1I_URL", "https://example.invalid")
	enableBundleAutomationDryRun(t)

	cases := []struct {
		name     string
		cmd      *cobra.Command
		flag     string
		file     string
		method   string
		suffix   string
		contains []string
	}{
		{
			name:     "create",
			cmd:      accessProfilesBundleAutomationCreateCmd,
			flag:     "body-file",
			file:     bodyFile,
			method:   "POST",
			suffix:   "/create",
			contains: []string{`"createTasks": true`, `"disableCircuitBreaker": false`, `"enabled": true`, `"entitlementRefs"`},
		},
		{
			name:     "set",
			cmd:      accessProfilesBundleAutomationSetCmd,
			flag:     "body-file",
			file:     bodyFile,
			method:   "POST",
			contains: []string{`"disableCircuitBreaker": false`, `"enabled": true`},
		},
		{
			name:   "delete",
			cmd:    accessProfilesBundleAutomationDeleteCmd,
			method: "DELETE",
		},
		{
			name:     "resume",
			cmd:      accessProfilesBundleAutomationResumeCmd,
			method:   "POST",
			suffix:   "/resume",
			contains: []string{"{}"},
		},
		{
			name:     "run with refs file",
			cmd:      accessProfilesBundleAutomationRunCmd,
			flag:     "refs-file",
			file:     refsFile,
			method:   "POST",
			suffix:   "/run",
			contains: []string{`"refs"`, `"appId": "app-1"`},
		},
	}

	const accessProfileID = "profile/with space"
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			resetCmdFlags(t, tt.cmd)
			if tt.flag != "" {
				if err := tt.cmd.Flags().Set(tt.flag, tt.file); err != nil {
					t.Fatalf("setting --%s: %v", tt.flag, err)
				}
			}

			var out bytes.Buffer
			restoreCmdWriters(t)
			tt.cmd.SetOut(&out)
			tt.cmd.SetContext(context.Background())
			if err := tt.cmd.RunE(tt.cmd, []string{accessProfileID}); err != nil {
				t.Fatalf("RunE: %v", err)
			}

			var preview struct {
				DryRun   bool `json:"dryRun"`
				Requests []struct{ Method, URL string }
			}
			if err := json.Unmarshal(out.Bytes(), &preview); err != nil || !preview.DryRun || len(preview.Requests) != 1 {
				t.Fatalf("dry-run output is not a one-request preview: %q (%v)", out.String(), err)
			}
			wantURL := "https://example.invalid/api/v1/catalogs/profile%2Fwith%20space/bundle_automation" + tt.suffix
			if r := preview.Requests[0]; r.Method != tt.method || r.URL != wantURL {
				t.Errorf("preview request = %s %s, want %s %s", r.Method, r.URL, tt.method, wantURL)
			}
			for _, want := range tt.contains {
				if got := out.String(); !strings.Contains(got, want) {
					t.Errorf("dry-run output %q does not contain %q", got, want)
				}
			}
		})
	}
}

// TestBundleAutomationBodyFileRejectsUndocumentedFields ensures body-file is
// structured input, not the raw-api escape hatch: a typo or a server-managed
// field fails locally rather than being silently forwarded to the API.
func TestBundleAutomationBodyFileRejectsUndocumentedFields(t *testing.T) {
	resetCmdFlags(t, accessProfilesBundleAutomationCreateCmd)
	enableBundleAutomationDryRun(t)

	path := writeJSONFile(t, "invalid-bundle.json", `{"requestCatalogId":"catalog-1"}`)
	if err := accessProfilesBundleAutomationCreateCmd.Flags().Set("body-file", path); err != nil {
		t.Fatalf("setting --body-file: %v", err)
	}
	accessProfilesBundleAutomationCreateCmd.SetContext(context.Background())

	err := accessProfilesBundleAutomationCreateCmd.RunE(accessProfilesBundleAutomationCreateCmd, []string{"catalog-1"})
	if err == nil {
		t.Fatal("RunE unexpectedly accepted an undocumented bundle automation field")
	}
	if !strings.Contains(err.Error(), "unsupported bundle automation field") {
		t.Errorf("error = %q, want it to name the unsupported field", err)
	}
}

func TestBundleAutomationRunRejectsNullRefsFile(t *testing.T) {
	resetCmdFlags(t, accessProfilesBundleAutomationRunCmd)
	enableBundleAutomationDryRun(t)

	path := writeJSONFile(t, "null-refs.json", `null`)
	if err := accessProfilesBundleAutomationRunCmd.Flags().Set("refs-file", path); err != nil {
		t.Fatalf("setting --refs-file: %v", err)
	}
	accessProfilesBundleAutomationRunCmd.SetContext(context.Background())

	err := accessProfilesBundleAutomationRunCmd.RunE(accessProfilesBundleAutomationRunCmd, []string{"catalog-1"})
	if err == nil || !strings.Contains(err.Error(), "--refs-file must contain a JSON array, not null") {
		t.Errorf("error = %v, want --refs-file JSON-array rejection", err)
	}
}

func TestBundleAutomationBodyFileValidatesPublishedRequestFields(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{
			name: "accept published fields",
			body: `{
				"createTasks":true,
				"disableCircuitBreaker":false,
				"enabled":true,
				"entitlements":{"entitlementRefs":[{"appId":"app-1","id":"ent-1"}]}
			}`,
		},
		{name: "reject null body", body: `null`, wantErr: "JSON object"},
		{name: "reject bare entitlementRefs", body: `{"entitlementRefs":[]}`, wantErr: "unsupported bundle automation field"},
		{
			name: "accept cel expression object",
			body: `{"cel":{"expression":"size(direct_groups) > 0"}}`,
		},
		{
			name:    "reject bare-string cel",
			body:    `{"cel":"size(direct_groups) > 0"}`,
			wantErr: "cel must be a JSON object",
		},
		{
			name:    "reject empty cel expression",
			body:    `{"cel":{"expression":""}}`,
			wantErr: "cel.expression must not be blank",
		},
		{
			name:    "reject cel and entitlements together",
			body:    `{"cel":{"expression":"true"},"entitlements":{"entitlementRefs":[]}}`,
			wantErr: "mutually exclusive",
		},
		{
			name:    "reject unknown cel field",
			body:    `{"cel":{"expr":"true"}}`,
			wantErr: "cel contains unsupported field",
		},
		{
			name:    "reject unsupported circuit breaker option",
			body:    `{"enforceOnSmallProfiles":true}`,
			wantErr: "unsupported bundle automation field",
		},
		{
			name:    "reject unsupported threshold",
			body:    `{"removedMembersThresholdPercent":"100"}`,
			wantErr: "unsupported bundle automation field",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetCmdFlags(t, accessProfilesBundleAutomationCreateCmd)
			enableBundleAutomationDryRun(t)
			path := writeJSONFile(t, "bundle.json", tt.body)
			if err := accessProfilesBundleAutomationCreateCmd.Flags().Set("body-file", path); err != nil {
				t.Fatal(err)
			}
			accessProfilesBundleAutomationCreateCmd.SetContext(context.Background())
			err := accessProfilesBundleAutomationCreateCmd.RunE(accessProfilesBundleAutomationCreateCmd, []string{"catalog-1"})
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("RunE: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

// TestBundleAutomationCELIsSentAsExpressionObject pins the wire shape: the API
// takes cel as a BundleAutomationRuleCEL message, so the preview (and request)
// must carry {"cel":{"expression":...}}, never a bare string.
func TestBundleAutomationCELIsSentAsExpressionObject(t *testing.T) {
	resetCmdFlags(t, accessProfilesBundleAutomationSetCmd)
	enableBundleAutomationDryRun(t)

	path := writeJSONFile(t, "cel.json", `{"cel":{"expression":"subject.department == \"Eng\""}}`)
	if err := accessProfilesBundleAutomationSetCmd.Flags().Set("body-file", path); err != nil {
		t.Fatalf("setting --body-file: %v", err)
	}
	var out bytes.Buffer
	restoreCmdWriters(t)
	accessProfilesBundleAutomationSetCmd.SetOut(&out)
	accessProfilesBundleAutomationSetCmd.SetContext(context.Background())
	if err := accessProfilesBundleAutomationSetCmd.RunE(accessProfilesBundleAutomationSetCmd, []string{"catalog-1"}); err != nil {
		t.Fatalf("RunE: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, `"cel": {`) || !strings.Contains(got, `"expression": "subject.department == \"Eng\""`) {
		t.Errorf("preview %q does not carry cel as an expression object", got)
	}
	if strings.Contains(got, `"cel": "`) {
		t.Errorf("preview %q sends cel as a bare string", got)
	}
}

// TestBundleAutomationGetEscapesAccessProfileID drives the read leaf through
// an httptest server so an id containing a slash remains one escaped segment,
// not two path components that address a different catalog.
func TestBundleAutomationGetEscapesAccessProfileID(t *testing.T) {
	const accessProfileID = "profile/with space"
	const wantPath = "/api/v1/catalogs/profile%2Fwith%20space/bundle_automation"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != wantPath {
			t.Errorf("request = %s %s, want GET %s", r.Method, r.URL.EscapedPath(), wantPath)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"requestCatalogId":"profile/with space","enabled":true}`)
	}))
	defer srv.Close()

	origNewClient := newClient
	newClient = func(_ *cobra.Command, _ string) (*client.Client, error) {
		return client.NewForTesting(srv.URL, srv.Client()), nil
	}
	t.Cleanup(func() { newClient = origNewClient })

	resetCmdFlags(t, accessProfilesBundleAutomationGetCmd)
	clearViperOverrides(t, "dry_run")
	viper.Set("dry_run", false)
	t.Setenv("C1I_URL", "https://example.invalid")

	var out bytes.Buffer
	restoreCmdWriters(t)
	accessProfilesBundleAutomationGetCmd.SetOut(&out)
	accessProfilesBundleAutomationGetCmd.SetContext(context.Background())
	if err := accessProfilesBundleAutomationGetCmd.RunE(accessProfilesBundleAutomationGetCmd, []string{accessProfileID}); err != nil {
		t.Fatalf("RunE: %v", err)
	}
	if got := out.String(); !strings.Contains(got, `"enabled": true`) {
		t.Errorf("output = %q, want unprojected response JSON", got)
	}
}
