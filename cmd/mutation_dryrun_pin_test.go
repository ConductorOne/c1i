package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// dryRunPinSkips are leaves Rule C does not run: no C1 REST mutation, and
// running them would touch the network, the keychain, or a terminal.
var dryRunPinSkips = []string{"c1i auth", "c1i docs", "c1i upgrade", "c1i mcp gateway", "c1i version"}

// dryRunStubs supplies inputs for a mutating leaf whose generated stub (one
// value per <positional> and required flag) does not reach its preview. A
// "--flag=@<json>" value becomes a temp file holding <json>.
var dryRunStubs = map[string][]string{
	"c1i access-profiles bundle-automation create":              {"x1", `--body-file=@{"enabled":true,"entitlements":{"entitlementRefs":[]}}`},
	"c1i access-profiles bundle-automation set":                 {"x1", `--body-file=@{"enabled":true,"entitlements":{"entitlementRefs":[]}}`},
	"c1i access-profiles requestable-entitlements add":          {"x1", "--app-id=x1", "--entitlement-id=x1"},
	"c1i access-profiles requestable-entitlements remove":       {"x1", "--app-id=x1", "--entitlement-id=x1"},
	"c1i access-profiles requestable-entitlements set":          {"x1", `--refs-file=@[{"appId":"x1","id":"x1"}]`},
	"c1i access-profiles visibility-entitlements add":           {"x1", "--app-id=x1", "--entitlement-id=x1"},
	"c1i access-profiles visibility-entitlements remove":        {"x1", "--app-id=x1", "--entitlement-id=x1"},
	"c1i access-profiles update":                                {"x1", "--display-name=x1"},
	"c1i access-reviews create":                                 {`--body-file=@{"ownerIds":["u1"]}`},
	"c1i access-reviews update":                                 {"x1", "--body-file=@{}", "--update-mask=displayName"},
	"c1i access-reviews entitlements add":                       {"x1", "--app-id=x1", "--entitlement-id=x1"},
	"c1i access-reviews entitlements remove":                    {"x1", "--app-id=x1", "--entitlement-id=x1"},
	"c1i access-reviews excluded-entitlements add":              {"x1", "--app-id=x1", "--entitlement-id=x1"},
	"c1i access-reviews excluded-entitlements remove":           {"x1", "--app-id=x1", "--entitlement-id=x1"},
	"c1i access-reviews scope set":                              {"x1", "--body-file=@{}"},
	"c1i access-reviews scope set-by-resource-type":             {"x1", "--body-file=@{}"},
	"c1i access-reviews scope set-excluded":                     {"x1", "--body-file=@{}"},
	"c1i apps update":                                           {"x1", "--description=d"},
	"c1i apps routing-rules update":                             {"x1", "--app-id=x1", "--description=d"},
	"c1i attribute-mappings create":                             {"--body-file=@{}"},
	"c1i attribute-mappings update":                             {"x1", "--key=k"},
	"c1i bridges update":                                        {"x1", "--display-name=x1"},
	"c1i export exporters update":                               {"x1", "--prefix=k"},
	"c1i reports update":                                        {"x1", "--prompt=k"},
	"c1i automations update":                                    {"x1", "--description=d"},
	"c1i apps resource-types update":                            {"x1", "--app-id=x1", "--display-name=zz"},
	"c1i apps resources create":                                 {"--app-id=x1", "--resource-type-id=x1", "--display-name=zz"},
	"c1i apps resources update":                                 {"x1", "--app-id=x1", "--resource-type-id=x1", "--description=d"},
	"c1i connectors create":                                     {"--app-id=x1", "--catalog-id=x1"},
	"c1i connectors schedule":                                   {"x1", "--app-id=x1", "--clear"},
	"c1i connectors update":                                     {"x1", "--app-id=x1", "--body-file=@{}", "--update-mask=config"},
	"c1i decoys create":                                         {"--workload-fed-provider-id=x1", "--workload-fed-condition=true", "--workload-fed-service-principal-user-id=x1", "--display-name=x1"},
	"c1i decoys update":                                         {"x1", "--disabled"},
	"c1i functions update":                                      {"x1", "--display-name=x1"},
	"c1i entitlements update":                                   {"x1", "--app-id=x1", "--description=d"},
	"c1i entitlements account-provisioning set":                 {"x1", "--app-id=x1", "--connector-id=x1", "--field=k=v", "--do-not-save"},
	"c1i entitlements automation create":                        {"x1", "--app-id=x1", "--display-name=x1"},
	"c1i entitlements automation update":                        {"x1", "--app-id=x1", "--none"},
	"c1i grants update-duration":                                {"--app-id=x1", "--entitlement-id=x1", "--app-user-id=x1", "--deprovision-at=2026-12-01T00:00:00Z"},
	"c1i findings assignee":                                     {"x1", "--body-file=@{}"},
	"c1i findings bulk-create-tasks":                            {"--body-file=@{}"},
	"c1i findings bulk-state":                                   {"--body-file=@{}"},
	"c1i findings create":                                       {"--body-file=@{}"},
	"c1i findings routing-rules create":                         {"--body-file=@{}"},
	"c1i findings routing-rules update":                         {"x1", "--body-file=@{}"},
	"c1i findings settings edge update":                         {`--body-file=@{"settings":[{"category":"C","enabled":true}]}`},
	"c1i settings ai-governance update":                         {"--audit-verbosity=full"},
	"c1i settings contacts update":                              {"--security-email=sec@example.com"},
	"c1i settings cross-app-access update":                      {"--enabled=false"},
	"c1i settings domains set":                                  {"--domain=zz.example.com"},
	"c1i settings notifications org update":                     {`--body-file=@{"channelSettings":{"email":{"enabled":true}}}`},
	"c1i settings notifications user update":                    {`--body-file=@{"channelSettings":{"email":{"enabled":true}}}`},
	"c1i settings request update":                               {"--skip-justification=false"},
	"c1i settings session update":                               {"--enable-idle-timeout=false"},
	"c1i settings sso update":                                   {"--enabled=false"},
	"c1i findings settings update":                              {"--body-file=@{}"},
	"c1i findings state":                                        {"x1", "--body-file=@{}"},
	"c1i findings transformation-rules create":                  {"--body-file=@{}"},
	"c1i findings transformation-rules update":                  {"x1", "--body-file=@{}"},
	"c1i mcp classifiers bindings create":                       {"--body-file=@{}"},
	"c1i mcp classifiers create":                                {"--body-file=@{}"},
	"c1i mcp classifiers policy update":                         {"--body-file=@{}", "--update-mask=x"},
	"c1i mcp classifiers tool-gates create":                     {"--body-file=@{}"},
	"c1i mcp classifiers tool-gates update":                     {"x1", "--body-file=@{}", "--update-mask=x"},
	"c1i mcp classifiers update":                                {"x1", `--body-file=@{"displayName":"x1"}`, "--update-mask=x"},
	"c1i mcp servers register":                                  {"--app-id=x1", "--type=external", "--display-name=x1", "--server-url=https://mcp.example.invalid"},
	"c1i mcp servers update":                                    {"x1", "--app-id=x1", "--display-name=x1"},
	"c1i mcp servers update-credentials":                        {"x1", "--app-id=x1", "--type=external", "--server-url=https://mcp.example.invalid"},
	"c1i mcp toolsets update":                                   {"x1", "--app-id=x1", "--connector-id=x1", "--display-name=x1"},
	"c1i automations create":                                    {"--display-name=x1"},
	"c1i automations circuit-breaker resolve-paused":            {"x1", "--decision=run"},
	"c1i policies create":                                       {"--display-name=x1", "--policy-type=grant", "--allow-deny-all"},
	"c1i policies update":                                       {"x1", "--display-name=x1"},
	"c1i requests create grant":                                 {"--app-id=x1", "--entitlement-id=x1", "--user-id=x1"},
	"c1i requests create revoke":                                {"--app-id=x1", "--entitlement-id=x1", "--user-id=x1"},
	"c1i role-mining access-profiles create":                    {"--body-file=@{}"},
	"c1i role-mining config update":                             {"--body-file=@{}"},
	"c1i role-mining custom-analysis evaluate":                  {"x1", "--body-file=@{}"},
	"c1i role-mining custom-analysis trigger":                   {"--body-file=@{}"},
	"c1i role-mining suggestions state":                         {"x1", "--body-file=@{}"},
	"c1i service-principals bindings add":                       {"--service-principal-id=x1", "--function-id=x1"},
	"c1i service-principals bindings delete":                    {"--service-principal-id=x1", "--function-id=x1"},
	"c1i service-principals credentials update":                 {"x1", "--service-principal-id=x1", "--display-name=x1"},
	"c1i service-principals update":                             {"x1", "--display-name=x1"},
	"c1i tasks approve":                                         {"x1", "--policy-step-id=p1"},
	"c1i tasks escalate":                                        {"x1", "--policy-step-id=p1"},
	"c1i tasks reassign":                                        {"x1", "--to-user-id=x1", "--policy-step-id=p1"},
	"c1i tasks skip-step":                                       {"x1", "--policy-step-id=p1"},
	"c1i tasks retry-provisioning":                              {"x1", "--policy-step-id=p1"},
	"c1i tasks update-grant-duration":                           {"x1", "--duration=8h"},
	"c1i tasks update-request-data":                             {"x1", "--data-file=@{}"},
	"c1i webhooks create":                                       {"--destination-url=https://hooks.example.invalid/x", "--display-name=x1"},
	"c1i webhooks update":                                       {"x1", "--display-name=x1"},
	"c1i hooks create":                                          {"--display-name=x1", "--event=pre-tool-use", "--function-id=x1"},
	"c1i hooks update":                                          {"x1", "--priority=1"},
	"c1i users set-delegation":                                  {"x1", "--delegate-user-id=x1"},
	"c1i access-reviews templates create":                       {`--body-file=@{"ownerIds":["u1"]}`},
	"c1i access-reviews templates update":                       {"x1", "--description=d"},
	"c1i access-reviews templates entitlements add":             {"x1", "--app-id=x1", "--entitlement-id=x1"},
	"c1i access-reviews templates entitlements remove":          {"x1", "--app-id=x1", "--entitlement-id=x1"},
	"c1i access-reviews templates excluded-entitlements add":    {"x1", "--app-id=x1", "--entitlement-id=x1"},
	"c1i access-reviews templates excluded-entitlements remove": {"x1", "--app-id=x1", "--entitlement-id=x1"},
	"c1i access-reviews templates scope set":                    {"x1", "--body-file=@{}"},
	"c1i access-reviews templates scope set-by-resource-type":   {"x1", "--body-file=@{}"},
	"c1i access-reviews templates scope set-excluded":           {"x1", "--body-file=@{}"},
	"c1i apps add-owner":                                        {"x1", "--user-id=x1"},
	"c1i apps remove-owner":                                     {"x1", "--user-id=x1"},
	"c1i apps set-owners":                                       {"x1", "--user-id=x1"},
	"c1i entitlements add-owner":                                {"x1", "--app-id=x1", "--user-id=x1"},
	"c1i entitlements remove-owner":                             {"x1", "--app-id=x1", "--user-id=x1"},
	"c1i entitlements set-owners":                               {"x1", "--app-id=x1", "--user-id=x1"},
	"c1i apps resources add-owner":                              {"x1", "--app-id=x1", "--resource-type-id=x1", "--user-id=x1"},
	"c1i apps resources remove-owner":                           {"x1", "--app-id=x1", "--resource-type-id=x1", "--user-id=x1"},
	"c1i apps resources set-owners":                             {"x1", "--app-id=x1", "--resource-type-id=x1", "--user-id=x1"},

	"c1i service-principals trusts update":     {"x1", "--service-principal-id=x1", "--display-name=x1"},
	"c1i workload-federation providers create": {"--display-name=x1", "--issuer-url=https://issuer.example.com", "--well-known-provider=custom"},
	"c1i workload-federation providers update": {"x1", "--display-name=x1"},
	"c1i xaa resource-servers create":          {"--app-id=x1", "--audience=https://x1.example.com", "--display-name=x1"},
	"c1i xaa resource-servers update":          {"x1", "--app-id=x1", "--description=d"},
	"c1i xaa scopes update":                    {"x1", "--app-id=x1", "--description=d"},
	"c1i xaa access-profiles update":           {"x1", "--app-id=x1", "--description=d"},

	// xaa part 2
	"c1i xaa client-audience-mappings update": {"x1", "--resource-server-id=x1", "--disabled"},
}

// dryRunReadBodies is the answer to a leaf's pre-send GET where the generic
// `{}` cannot be built on (update reads the mapping it replaces).
var dryRunReadBodies = map[string]string{
	"c1i apps routing-rules create":             `{"app":{"id":"x1"},"routingRule":{"id":"x1","displayName":"x1","settings":{}}}`,
	"c1i apps routing-rules reorder":            `{"app":{"id":"x1"},"routingRule":{"id":"x1","displayName":"x1","settings":{}}}`,
	"c1i apps routing-rules update":             `{"app":{"id":"x1"},"routingRule":{"id":"x1","displayName":"x1","settings":{}}}`,
	"c1i connectors delete":                     `{"connectorView":{"connector":{"id":"x1","config":{"@type":"type.googleapis.com/c1.api.app.v1.EnvConfig"}}}}`,
	"c1i entitlements account-provisioning set": `{"connectorView":{"connector":{"id":"x1"}}}`,
	"c1i functions invoke":                      `{"function":{"publishedCommitId":"c1"}}`,
	"c1i entitlements automation update":        `{"AppEntitlementAutomation":{"displayName":"x1"}}`,
	"c1i attributes create":                     `{"list":[{"id":"x1","name":"x1"}]}`,
	"c1i attribute-mappings update":             `{"attribute":{"userAttributeMapping":{"attributeType":{"id":"t","displayName":"n","appUserProfile":{"appId":"a","appUserProfileAttributeKey":"k"}}}}}`,
	"c1i apps resources create":                 `{"appResourceTypeView":{"appResourceType":{"id":"x1"}}}`,
	"c1i export exporters update":               `{"exporter":{"displayName":"n","datasource":{"datasourceId":"d"}}}`,
	"c1i access-reviews templates update":       `{"accessReviewTemplate":{"id":"x1","displayName":"x1","policyId":"x1"}}`,
	"c1i apps update":                           `{"app":{"id":"x1"}}`,
	"c1i xaa resource-servers create":           `{"app":{"id":"x1"}}`,
	"c1i xaa scopes create":                     `{"app":{"id":"x1"},"resourceServer":{"id":"x1"}}`,
	"c1i xaa access-profiles create":            `{"app":{"id":"x1"},"resourceServer":{"id":"x1"}}`,
	"c1i xaa resource-servers update":           `{"resourceServer":{"id":"x1","displayName":"n","normalizedAudience":"https://x1.example.com"}}`,
	"c1i xaa scopes update":                     `{"scope":{"id":"x1","displayName":"n","scopeValue":"s","xaaResourceServerId":"r"}}`,
	"c1i xaa access-profiles update":            `{"accessProfile":{"id":"x1","displayName":"n","xaaResourceServerId":"r"}}`,

	// xaa part 2
	"c1i xaa access-profiles add-scopes":      `{"scope":{"id":"x1"}}`,
	"c1i xaa access-profiles remove-scopes":   `{"scope":{"id":"x1"}}`,
	"c1i xaa client-audience-mappings create": `{"list":[{"id":"x1"}]}`,
	"c1i xaa client-audience-mappings update": `{"clientAudienceMapping":{"audienceClientId":"a"}}`,
}

// stubArgs builds a leaf's arguments: one per required positional in Use and
// a typed value per required flag.
func stubArgs(c *cobra.Command) []string {
	if s, ok := dryRunStubs[c.CommandPath()]; ok {
		return s
	}
	var args []string
	use := regexp.MustCompile(`\[[^\]]*\]`).ReplaceAllString(c.Use, "")
	for range regexp.MustCompile(`<[^>]+>`).FindAllString(use, -1) {
		args = append(args, "x1")
	}
	c.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Annotations[cobra.BashCompOneRequiredFlag] == nil {
			return
		}
		v := "x1"
		switch f.Value.Type() {
		case "bool":
			v = "true"
		case "int", "int64", "int32":
			v = "1"
		case "duration":
			v = "1s"
		}
		args = append(args, "--"+f.Name+"="+v)
	})
	return args
}

// TestDryRunPreviewSetMatchesRuleB is Rule C: under C1I_DRY_RUN every leaf a
// closure reaches sendMutation* through prints the JSON preview, and no other
// leaf does.
func TestDryRunPreviewSetMatchesRuleB(t *testing.T) {
	ix := loadSrcIndex(t, nil)
	readBody := `{}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if live, ok := liveRefBody(r); ok && readBody == `{}` {
			_, _ = w.Write([]byte(live))
			return
		}
		_, _ = w.Write([]byte(readBody))
	}))
	t.Cleanup(srv.Close)
	stub := func(_ *cobra.Command, _ string) (*client.Client, error) {
		return client.NewForTesting(srv.URL, srv.Client(), client.WithMaxRetries(0)), nil
	}
	origs := []*func(*cobra.Command, string) (*client.Client, error){&newClient, &newListClient, &newPoliciesClient, &newServicePrincipalsClient, &newWhoamiClient}
	saved := make([]func(*cobra.Command, string) (*client.Client, error), len(origs))
	for i, p := range origs {
		saved[i] = *p
		*p = stub
	}
	t.Cleanup(func() {
		for i, p := range origs {
			*p = saved[i]
		}
	})
	useTempHome(t)
	withDryRun(t)
	t.Setenv("C1I_URL", mutTestURL)

	for _, l := range leafCommands(t, ix) {
		skip := false
		for _, s := range dryRunPinSkips {
			skip = skip || l.path == s || strings.HasPrefix(l.path, s+" ")
		}
		if skip {
			continue
		}
		rep := ix.closureOf(l.root)
		migrated := len(rep.helpers) > 0
		t.Run(strings.TrimPrefix(l.path, "c1i "), func(t *testing.T) {
			readBody = `{}`
			if b, ok := dryRunReadBodies[l.path]; ok {
				readBody = b
			}
			resetCmdFlags(t, rootCmd)
			resetCmdFlags(t, l.cmd)
			var out, errOut bytes.Buffer
			restoreCmdWriters(t)
			for _, c := range []*cobra.Command{rootCmd, l.cmd} {
				c.SetOut(&out)
				c.SetErr(&errOut)
			}
			t.Cleanup(func() {
				for _, c := range []*cobra.Command{rootCmd, l.cmd} {
					c.SetOut(nil)
					c.SetErr(nil)
					// A canceled context left on a shared command fails later tests.
					c.SetContext(context.Background())
				}
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			args := strings.Fields(strings.TrimPrefix(l.path, "c1i "))
			for _, a := range stubArgs(l.cmd) {
				if flag, body, ok := strings.Cut(a, "=@"); ok {
					file := filepath.Join(t.TempDir(), "body.json")
					if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
					a = flag + "=" + file
				}
				args = append(args, a)
			}
			rootCmd.SetArgs(args)
			_, err := executeRootCtx(ctx)
			var doc map[string]json.RawMessage
			preview := json.Unmarshal(out.Bytes(), &doc) == nil && string(doc["dryRun"]) == "true"
			switch {
			case migrated && !preview:
				t.Errorf("reaches sendMutation* but printed no preview (args %q, err %v): %q; add a dryRunStubs entry if the stub is wrong", args, err, out.String())
			case !migrated && preview:
				t.Errorf("printed a preview but Rule B does not see sendMutation* in its closure")
			}
		})
	}
}
