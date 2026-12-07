package cmd

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
)

// The §6.1 table: every mutating command, the response it is shown, the
// document it prints and the id paths that must resolve with jq -e.

type mutationRow struct {
	cmd    string   // command path after "c1i"
	args   []string // after the path; "@<json>" becomes a temp file holding <json>
	body   string   // the write's response
	want   string   // compact document; "" means body unchanged
	ids    []string // §6.1 id paths
	method string   // the write, when pinned
	path   string
	reads  int    // GETs sent before the write
	stderr string // text-mode stderr
}

const (
	tblCatalog      = `{"requestCatalogView":{"requestCatalog":{"id":"cat-1","displayName":"zz <x>"},"accessEntitlementsPath":"a","createdByUserPath":"c","memberCount":"2"},"expanded":[]}`
	tblCatalogDoc   = `{"id":"cat-1","displayName":"zz <x>","expanded":[],"accessEntitlementsPath":"a","createdByUserPath":"c","memberCount":"2"}`
	tblBundle       = `{"requestCatalogId":"cat-1","enabled":true}`
	tblReview       = `{"accessReview":{"accessReview":{"id":"ar1"},"createdByUserPath":"c","objectPermissions":{},"policyPath":""},"expanded":[{"id":"p1"}]}`
	tblScope        = `{"list":[],"expanded":[],"scopeV2":{"specificResources":{}},"excludedEntitlements":[],"excludedResourceTypes":[]}`
	tblTemplate     = `{"accessReviewTemplate":{"id":"t1","displayName":"zz"}}`
	tblTemplateDoc  = `{"id":"t1","displayName":"zz"}`
	tblReviewDoc    = `{"id":"ar1","expanded":[{"id":"p1"}],"createdByUserPath":"c","objectPermissions":{},"policyPath":""}`
	tblApp          = `{"app":{"id":"app-1","displayName":"zz <x>","appOwners":[]}}`
	tblAppDoc       = `{"id":"app-1","displayName":"zz <x>","appOwners":[]}`
	tblBinding      = `{"appManagementState":{"appManagementStateBinding":{"resourceId":"res-1","displayName":"zz","state":{"managed":{"appId":"app-9"}}},"appPath":"","resourcePath":""},"expanded":[]}`
	tblBindingDoc   = `{"resourceId":"res-1","displayName":"zz","state":{"managed":{"appId":"app-9"}},"expanded":[],"appPath":"","resourcePath":""}`
	tblEnt          = `{"appEntitlementView":{"appEntitlement":{"id":"e-1","appResourceTypeId":"rt-1","appResourceId":"r-1"},"appPath":"p","appResourcePath":"r","appResourceTypePath":"t","objectPermissions":{}},"expanded":[]}`
	tblEntDoc       = `{"id":"e-1","appResourceTypeId":"rt-1","appResourceId":"r-1","expanded":[],"appPath":"p","appResourcePath":"r","appResourceTypePath":"t","objectPermissions":{}}`
	tblProxy        = `{"appProxyEntitlementView":{"appProxyEntitlement":{"srcAppId":"sa","srcAppEntitlementId":"se","dstAppId":"da","dstAppEntitlementId":"de"},"dstAppEntitlementPath":"a","dstAppPath":"b","srcAppEntitlementPath":"c","srcAppPath":"d"},"expanded":[]}`
	tblProxyDoc     = `{"srcAppId":"sa","srcAppEntitlementId":"se","dstAppId":"da","dstAppEntitlementId":"de","expanded":[],"dstAppEntitlementPath":"a","dstAppPath":"b","srcAppEntitlementPath":"c","srcAppPath":"d"}`
	tblClassifier   = `{"classifier":{"id":"cl1","displayName":"zz"}}`
	tblClassDoc     = `{"id":"cl1","displayName":"zz"}`
	tblGate         = `{"toolGate":{"id":"g1","displayName":"zz"}}`
	tblGateDoc      = `{"id":"g1","displayName":"zz"}`
	tblToolset      = `{"profile":{"id":"ts1","displayName":"zz"}}`
	tblToolsetDoc   = `{"id":"ts1","displayName":"zz"}`
	tblServer       = `{"mcpServer":{"connectorId":"cn1","displayName":"zz"}}`
	tblServerDoc    = `{"connectorId":"cn1","displayName":"zz"}`
	tblPolicy       = `{"policy":{"id":"pol1","displayName":"zz"}}`
	tblPolicyDoc    = `{"id":"pol1","displayName":"zz"}`
	tblSP           = `{"servicePrincipal":{"id":"sp-1","displayName":"zz"}}`
	tblSPDoc        = `{"id":"sp-1","displayName":"zz"}`
	tblWebhook      = `{"webhook":{"id":"wh-1","displayName":"zz"}}`
	tblWebhookDoc   = `{"id":"wh-1","displayName":"zz"}`
	tblDecoy        = `{"decoy":{"id":"d-1","displayName":"zz"},"material":{"clientCredential":{"clientId":"c-1","clientSecret":"s-1"}}}`
	tblDecoyDoc     = `{"id":"d-1","displayName":"zz","material":{"clientCredential":{"clientId":"c-1","clientSecret":"s-1"}}}`
	tblAttrValue    = `{"value":{"id":"av-1","attributeTypeId":"ty-1","value":"zz"}}`
	tblAttrValueDoc = `{"id":"av-1","attributeTypeId":"ty-1","value":"zz"}`
	tblMapping      = `{"attribute":{"userAttributeMapping":{"id":"map-1","appId":"app-1","attributeType":{"id":"ty-1","displayName":"Department"}},"appPath":"a","fallbacksPath":"f"},"expanded":[]}`
	tblMappingDoc   = `{"id":"map-1","appId":"app-1","attributeType":{"id":"ty-1","displayName":"Department"},"expanded":[],"appPath":"a","fallbacksPath":"f"}`
	tblStep         = "Resolved policy step: step-9\n"
	tblFunction     = `{"function":{"id":"fn-1","displayName":"zz"},"commit":{"id":"c-1","functionId":"fn-1"}}`
	tblFunctionDoc  = `{"id":"fn-1","displayName":"zz","commit":{"id":"c-1","functionId":"fn-1"}}`
	tblResType      = `{"appResourceType":{"id":"rt-1","appId":"app-1","displayName":"zz"},"expanded":[]}`
	tblResTypeDoc   = `{"id":"rt-1","appId":"app-1","displayName":"zz","expanded":[]}`
	tblResource     = `{"appResource":{"id":"r-1","appId":"app-1","appResourceTypeId":"rt-1","displayName":"zz"}}`
	tblResourceDoc  = `{"id":"r-1","appId":"app-1","appResourceTypeId":"rt-1","displayName":"zz"}`
	tblResView      = `{"appResourceView":{"appResource":{"id":"r-1","displayName":"zz"},"appPath":"","objectPermissions":{}},"expanded":[]}`
	tblResViewDoc   = `{"id":"r-1","displayName":"zz","expanded":[],"appPath":"","objectPermissions":{}}`
	tblExporter     = `{"exporter":{"exportId":"ex-1","displayName":"zz","state":"EXPORT_STATE_EXPORTING","datasource":{"datasourceId":"ds-1","prefix":"zz/","format":"EXPORT_FORMAT_OCSF_JSON_GZIP"}}}`
	tblExporterDoc  = `{"exportId":"ex-1","displayName":"zz","state":"EXPORT_STATE_EXPORTING","datasource":{"datasourceId":"ds-1","prefix":"zz/","format":"EXPORT_FORMAT_OCSF_JSON_GZIP"}}`
	tblReport       = `{"report":{"id":"rp-1","displayName":"zz"},"promptDrifted":false}`
	tblReportDoc    = `{"id":"rp-1","displayName":"zz","promptDrifted":false}`
	tblRun          = `{"run":{"id":"run-1","status":"REPORT_RUN_STATUS_PENDING"}}`
	tblRunDoc       = `{"id":"run-1","status":"REPORT_RUN_STATUS_PENDING"}`
)

const (
	tblRoutingRule     = `{"routingRule":{"id":"rr-1","appId":"app-1","displayName":"zz","priority":1,"enabled":false}}`
	tblRoutingRuleDoc  = `{"id":"rr-1","appId":"app-1","displayName":"zz","priority":1,"enabled":false}`
	tblRoutingRuleList = `{"list":[{"id":"rr-1","appId":"app-1","priority":1}]}`
)

const (
	tblConnector    = `{"connectorView":{"connector":{"id":"cn1","appId":"a1","displayName":"zz"},"appPath":"","capabilitiesPath":"","usersPath":""},"expanded":[]}`
	tblConnectorDoc = `{"id":"cn1","appId":"a1","displayName":"zz","expanded":[],"appPath":"","capabilitiesPath":"","usersPath":""}`
)

// tblTask is a TaskView envelope with the given action-id sibling ("" for
// none), and tblTaskDoc what it unwraps to.
func tblTask(action string) string {
	a := ""
	if action != "" {
		a = `,"` + action + `":"act-1"`
	}
	return `{"taskView":{"task":{"id":"task-1","state":"TASK_STATE_OPEN"},"appPath":"p"},"objectPermissions":{}` + a + `,"expanded":[]}`
}

func tblTaskDoc(action string) string {
	a := ""
	if action != "" {
		a = `,"` + action + `":"act-1"`
	}
	return `{"id":"task-1","state":"TASK_STATE_OPEN","expanded":[],"objectPermissions":{}` + a + `,"appPath":"p"}`
}

func tblTaskIDs(action string) []string {
	if action == "" {
		return []string{".id"}
	}
	return []string{".id", "." + action}
}

var (
	idPath   = []string{".id"}
	ent      = []string{"--app-id", "app-1", "--entitlement-id", "ent-1"}
	mcpScope = []string{"--app-id=a1", "--connector-id=cn1"}
	resScope = []string{"--app-id", "app-1", "--resource-type-id", "rt-1"}
)

func cat(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

var mutationTable = []mutationRow{
	// export exporters, reports
	{cmd: "export exporters create", args: []string{"--display-name", "zz", "--datasource-id", "ds-1"}, body: tblExporter, want: tblExporterDoc, ids: []string{".exportId"}, method: "POST", path: "/api/v1/systemlog/exports"},
	{cmd: "export exporters update", args: []string{"ex-1", "--prefix", "zz/"}, body: tblExporter, want: tblExporterDoc, ids: []string{".exportId"}, method: "POST", path: "/api/v1/systemlog/exports/ex-1", reads: 1},
	{cmd: "export exporters delete", args: []string{"ex-1"}, body: `{}`, method: "DELETE", path: "/api/v1/systemlog/exports/ex-1"},
	{cmd: "reports update", args: []string{"rp-1", "--display-name", "zz"}, body: tblReport, want: tblReportDoc, ids: idPath, method: "POST", path: "/api/v1/reporting/reports/rp-1"},
	{cmd: "reports delete", args: []string{"rp-1"}, body: `{}`, method: "DELETE", path: "/api/v1/reporting/reports/rp-1"},
	{cmd: "reports run", args: []string{"rp-1"}, body: tblRun, want: tblRunDoc, ids: idPath, method: "POST", path: "/api/v1/reporting/reports/rp-1/run"},
	// access-profiles
	{cmd: "access-profiles create", args: []string{"--display-name", "zz"}, body: tblCatalog, want: tblCatalogDoc, ids: idPath},
	{cmd: "access-profiles update", args: []string{"cat-1", "--description", "d"}, body: tblCatalog, want: tblCatalogDoc, ids: idPath},
	{cmd: "access-profiles delete", args: []string{"cat-1"}, body: `{}`},
	{cmd: "access-profiles bundle-automation create", args: []string{"cat-1", "--body-file", `@{"enabled":true,"entitlements":{"entitlementRefs":[]}}`}, body: tblBundle, ids: []string{".requestCatalogId"}},
	{cmd: "access-profiles bundle-automation set", args: []string{"cat-1", "--body-file", `@{"enabled":true,"entitlements":{"entitlementRefs":[]}}`}, body: tblBundle, ids: []string{".requestCatalogId"}},
	{cmd: "access-profiles bundle-automation delete", args: []string{"cat-1"}, body: `{}`},
	{cmd: "access-profiles bundle-automation resume", args: []string{"cat-1"}, body: `{}`},
	{cmd: "access-profiles bundle-automation run", args: []string{"cat-1"}, body: `{}`},
	{cmd: "access-profiles requestable-entitlements add", args: cat([]string{"cat-1"}, ent), body: `{}`},
	{cmd: "access-profiles requestable-entitlements remove", args: cat([]string{"cat-1"}, ent), body: `{}`},
	{cmd: "access-profiles requestable-entitlements set", args: []string{"cat-1", "--refs-file", `@[{"appId":"app-1","id":"ent-1"}]`}, body: `{}`},
	{cmd: "access-profiles visibility-entitlements add", args: cat([]string{"cat-1"}, ent), body: `{}`},
	{cmd: "access-profiles visibility-entitlements remove", args: cat([]string{"cat-1"}, ent), body: `{}`},
	// access-reviews
	{cmd: "access-reviews create", args: []string{"--body-file", `@{"displayName":"zz","ownerIds":["u1"]}`}, body: tblReview, want: tblReviewDoc, ids: idPath},
	{cmd: "access-reviews update", args: []string{"ar1", "--body-file", `@{}`, "--update-mask", "description"}, body: tblReview, want: tblReviewDoc, ids: idPath},
	{cmd: "access-reviews reports generate", args: []string{"ar1"}, body: `{}`},
	{cmd: "access-reviews delete", args: []string{"ar1"}, body: `{}`, method: "DELETE", path: "/api/v1/access_review/ar1"},
	{cmd: "access-reviews scope set", args: []string{"ar1", "--body-file", `@{"scopeV2":{},"entitlements":[{"appId":"app-1","appEntitlementId":"ent-1"}]}`},
		body: tblScope, method: "POST", path: "/api/v1/access_review/ar1/scope_and_entitlements", reads: 1},
	{cmd: "access-reviews scope set-excluded", args: []string{"ar1", "--body-file", `@{"scopeV2":{},"excludedEntitlements":[{"appId":"app-1","appEntitlementId":"ent-1"}]}`},
		body: `{"excludedEntitlements":[],"scopeV2":{}}`, method: "POST", path: "/api/v1/access_review/ar1/scope_and_excluded_entitlements", reads: 1},
	{cmd: "access-reviews scope set-by-resource-type", args: []string{"ar1", "--body-file", `@{"scopeV2":{},"resourceTypeSelections":[{"appId":"app-1","resourceTypeId":"rt-1"}]}`},
		body: `{}`, method: "POST", path: "/api/v1/access_review/ar1/scope_by_resource_type", reads: 1},
	{cmd: "access-reviews entitlements add", args: cat([]string{"ar1"}, ent), body: `{"entitlementCount":1}`,
		method: "POST", path: "/api/v1/access_review/ar1/entitlements/add", reads: 1},
	{cmd: "access-reviews entitlements remove", args: cat([]string{"ar1"}, ent), body: `{"removedCount":1,"entitlementCount":0}`,
		method: "POST", path: "/api/v1/access_review/ar1/entitlements/remove", reads: 1},
	{cmd: "access-reviews excluded-entitlements add", args: cat([]string{"ar1"}, ent), body: `{}`,
		method: "POST", path: "/api/v1/access_review/ar1/excluded_entitlements/add_delete", reads: 1},
	{cmd: "access-reviews excluded-entitlements remove", args: cat([]string{"ar1"}, ent), body: `{}`,
		method: "POST", path: "/api/v1/access_review/ar1/excluded_entitlements/add_delete", reads: 1},
	{cmd: "access-reviews templates create", args: []string{"--display-name", "zz", "--policy-id", "pol1", "--owner-id", "u1"}, body: tblTemplate, want: tblTemplateDoc, ids: idPath,
		method: "POST", path: "/api/v1/access_review_template", reads: 2},
	{cmd: "access-reviews templates update", args: []string{"t1", "--description", "d"}, body: tblTemplate, want: tblTemplateDoc, ids: idPath,
		method: "POST", path: "/api/v1/access_review_template/t1", reads: 1},
	{cmd: "access-reviews templates delete", args: []string{"t1"}, body: `{}`, method: "DELETE", path: "/api/v1/access_review_template/t1"},
	{cmd: "access-reviews templates scope set", args: []string{"t1", "--body-file", `@{"scope":{},"entitlements":[{"appId":"app-1","appEntitlementId":"ent-1"}]}`},
		body: `{"list":[],"expanded":[],"scope":{"specificResources":{}},"excludedEntitlements":[],"excludedResourceTypes":[]}`, method: "POST", path: "/api/v1/access_review_template/t1/scope_and_entitlements", reads: 1},
	{cmd: "access-reviews templates scope set-excluded", args: []string{"t1", "--body-file", `@{"scope":{},"excludedEntitlements":[{"appId":"app-1","appEntitlementId":"ent-1"}]}`},
		body: `{"excludedEntitlements":[],"scope":{}}`, method: "POST", path: "/api/v1/access_review_template/t1/scope_and_excluded_entitlements", reads: 1},
	{cmd: "access-reviews templates scope set-by-resource-type", args: []string{"t1", "--body-file", `@{"scope":{},"resourceTypeSelections":[{"appId":"app-1","resourceTypeId":"rt-1"}]}`},
		body: `{}`, method: "POST", path: "/api/v1/access_review_template/t1/scope_by_resource_type", reads: 1},
	{cmd: "access-reviews templates entitlements add", args: cat([]string{"t1"}, ent), body: `{"entitlementCount":1}`,
		method: "POST", path: "/api/v1/access_review_template/t1/entitlements/add", reads: 1},
	{cmd: "access-reviews templates entitlements remove", args: cat([]string{"t1"}, ent), body: `{"removedCount":1,"entitlementCount":0}`,
		method: "POST", path: "/api/v1/access_review_template/t1/entitlements/remove", reads: 1},
	{cmd: "access-reviews templates excluded-entitlements add", args: cat([]string{"t1"}, ent), body: `{}`,
		method: "POST", path: "/api/v1/access_review_template/t1/excluded_entitlements/add_delete", reads: 1},
	{cmd: "access-reviews templates excluded-entitlements remove", args: cat([]string{"t1"}, ent), body: `{}`,
		method: "POST", path: "/api/v1/access_review_template/t1/excluded_entitlements/add_delete", reads: 1},
	// accounts
	{cmd: "accounts set-owner", args: []string{"au-1", "--app-id", "app-1", "--user-id", "u1"},
		body: `{"appUserView":{"appUser":{"id":"au-1","identityUserId":"u1"},"appPath":"p","identityUserPath":"i","lastUsagePath":"l"},"expanded":[]}`,
		want: `{"id":"au-1","identityUserId":"u1","expanded":[],"appPath":"p","identityUserPath":"i","lastUsagePath":"l"}`,
		ids:  []string{".id", ".identityUserId"}, method: "POST", path: "/api/v1/apps/app-1/app_users/au-1", reads: 1},
	// apps
	{cmd: "apps create", args: []string{"--display-name", "zz"}, body: tblApp, want: tblAppDoc, ids: idPath, method: "POST", path: "/api/v1/apps"},
	{cmd: "apps update", args: []string{"app-1", "--description", "d"}, body: tblApp, want: tblAppDoc, ids: idPath, reads: 1},
	{cmd: "apps delete", args: []string{"app-1"}, body: `{}`, method: "DELETE", path: "/api/v1/apps/app-1"},
	{cmd: "apps add-owner", args: []string{"app-1", "--user-id", "u1"}, body: `{}`, reads: 2},
	{cmd: "apps remove-owner", args: []string{"app-1", "--user-id", "u1"}, body: `{}`, reads: 1},
	{cmd: "apps set-owners", args: []string{"app-1", "--user-id", "u1"}, body: `{}`, method: "PUT", path: "/api/v1/apps/app-1/owners", reads: 2},
	{cmd: "apps resource-types create", args: []string{"--app-id", "app-1", "--display-name", "zz", "--resource-type", "custom"}, body: tblResType, want: tblResTypeDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/resource_types"},
	{cmd: "apps resource-types update", args: []string{"rt-1", "--app-id", "app-1", "--display-name", "zz"}, body: tblResType, want: tblResTypeDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/resource_types/rt-1"},
	{cmd: "apps resource-types delete", args: []string{"rt-1", "--app-id", "app-1"}, body: `{}`, method: "DELETE", path: "/api/v1/apps/app-1/resource_types/rt-1"},
	{cmd: "apps resources create", args: cat([]string{"--display-name", "zz"}, resScope), body: tblResource, want: tblResourceDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/resource_types/rt-1/resources", reads: 1},
	{cmd: "apps resources update", args: cat([]string{"r-1", "--description", "d"}, resScope), body: tblResView, want: tblResViewDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/resource_types/rt-1/resources/r-1", reads: 1},
	{cmd: "apps resources delete", args: cat([]string{"r-1"}, resScope), body: `{}`, method: "DELETE", path: "/api/v1/apps/app-1/resource_types/rt-1/resources/r-1"},
	{cmd: "apps resources add-owner", args: cat([]string{"r-1", "--user-id", "u1"}, resScope), body: `{}`, method: "POST", path: "/api/v1/apps/app-1/resource_types/rt-1/resource/r-1/owners", reads: 2},
	{cmd: "apps resources remove-owner", args: cat([]string{"r-1", "--user-id", "u1"}, resScope), body: `{}`, method: "DELETE", path: "/api/v1/apps/app-1/resource_types/rt-1/resource/r-1/owners", reads: 1},
	{cmd: "apps resources set-owners", args: cat([]string{"r-1", "--user-id", "u1"}, resScope), body: `{}`, method: "PUT", path: "/api/v1/apps/app-1/resource_types/rt-1/resource/r-1/owners", reads: 3},
	{cmd: "apps managed-state promote", args: []string{"res-1", "--app-id", "app-1", "--resource-type-id", "rt-1"},
		body: tblBinding, want: tblBindingDoc, ids: []string{".resourceId", ".state.managed.appId"}, method: "POST",
		path: "/api/v1/apps/app-1/resource_types/rt-1/managed_state_bindings/res-1/promote", reads: 1},
	{cmd: "apps routing-rules create", args: []string{"--app-id", "app-1", "--display-name", "zz"}, body: tblRoutingRule, want: tblRoutingRuleDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/entitlement_configuration_rules", reads: 1},
	{cmd: "apps routing-rules update", args: []string{"rr-1", "--app-id", "app-1", "--description", "d"}, body: tblRoutingRule, want: tblRoutingRuleDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/entitlement_configuration_rules/rr-1", reads: 2},
	{cmd: "apps routing-rules delete", args: []string{"rr-1", "--app-id", "app-1"}, body: `{}`, method: "DELETE", path: "/api/v1/apps/app-1/entitlement_configuration_rules/rr-1"},
	{cmd: "apps routing-rules reorder", args: []string{"--app-id", "app-1", "--rule-id", "rr-1"}, body: tblRoutingRuleList, method: "POST", path: "/api/v1/apps/app-1/entitlement_configuration_rules/reorder", reads: 1},
	// attributes
	{cmd: "attributes create", args: []string{"--type", "Risk Level", "--value", "zz"}, body: tblAttrValue, want: tblAttrValueDoc, ids: idPath, method: "POST", path: "/api/v1/attributes", reads: 1},
	{cmd: "attributes delete", args: []string{"av-1"}, body: `{}`, method: "DELETE", path: "/api/v1/attribute/av-1"},
	// attribute-mappings
	{cmd: "attribute-mappings create", args: []string{"--app-id", "app-1", "--type", "Department", "--key", "department"},
		body: tblMapping, want: tblMappingDoc, ids: idPath, method: "POST", path: "/api/v1/user-attribute-mappings", reads: 1},
	{cmd: "attribute-mappings update", args: []string{"map-1", "--key", "dept"},
		body: tblMapping, want: tblMappingDoc, ids: idPath, method: "PUT", path: "/api/v1/user-attribute-mappings/map-1", reads: 1},
	{cmd: "attribute-mappings delete", args: []string{"map-1"}, body: `{}`, method: "DELETE", path: "/api/v1/user-attribute-mappings/map-1"},
	// automations
	{cmd: "automations update", args: []string{"a-1", "--enabled=false"},
		body: `{"automation":{"id":"a-1","enabled":false},"webhookCapabilityUrl":"","webhookHmacSecret":""}`,
		want: `{"id":"a-1","enabled":false,"webhookCapabilityUrl":"","webhookHmacSecret":""}`, ids: idPath, method: "POST", path: "/api/v1/automations/a-1"},
	{cmd: "automations delete", args: []string{"a-1"}, body: `{}`, method: "DELETE", path: "/api/v1/automations/a-1"},
	{cmd: "automations create", args: []string{"--display-name", "zz", "--enabled=false"},
		body: `{"automation":{"id":"a-1","displayName":"zz"},"webhookCapabilityUrl":"","webhookHmacSecret":""}`,
		want: `{"id":"a-1","displayName":"zz","webhookCapabilityUrl":"","webhookHmacSecret":""}`, ids: idPath, method: "POST", path: "/api/v1/automations"},
	{cmd: "automations execute", args: []string{"a-1", "--context-file", `@{"k":"v"}`}, body: `{"executionId":"7"}`, ids: []string{".executionId"},
		method: "POST", path: "/api/v1/automations/a-1/execute"},
	{cmd: "automations cancel-pending", args: []string{"a-1", "--reason", "r"}, body: `{"bulkActionId":"b1"}`, ids: []string{".bulkActionId"},
		method: "POST", path: "/api/v1/automations/a-1/executions/cancel_pending"},
	{cmd: "automations circuit-breaker clear", args: []string{"a-1", "--decision", "run"}, body: `{"bulkActionId":"b1"}`, ids: []string{".bulkActionId"},
		method: "POST", path: "/api/v1/automations/a-1/circuit_breaker/clear"},
	{cmd: "automations circuit-breaker resolve-paused", args: []string{"a-1", "--decision", "cancel", "--reason", "r"}, body: `{"bulkActionId":"b1"}`, ids: []string{".bulkActionId"},
		method: "POST", path: "/api/v1/automations/a-1/circuit_breaker/resolve_paused"},
	{cmd: "automations executions terminate", args: []string{"7"}, body: `{}`, method: "POST", path: "/api/v1/automation_executions/7/actions/terminate"},
	// connectors
	{cmd: "connectors create", args: []string{"--app-id", "a1", "--catalog-id", "cat1"}, body: tblConnector, want: tblConnectorDoc, ids: idPath, method: "POST", path: "/api/v1/apps/a1/connectors", reads: 1},
	{cmd: "connectors update", args: []string{"cn1", "--app-id", "a1", "--body-file", `@{"config":{}}`, "--update-mask", "config"}, body: tblConnector, want: tblConnectorDoc, ids: idPath, method: "POST", path: "/api/v1/apps/a1/connectors/cn1"},
	{cmd: "connectors delete", args: []string{"cn1", "--app-id", "a1"}, body: `{}`, method: "DELETE", path: "/api/v1/apps/a1/connectors/cn1", reads: 1},
	{cmd: "connectors sync", args: []string{"cn1", "--app-id", "a1"}, body: `{}`, method: "POST", path: "/api/v1/apps/a1/connectors/cn1/force_sync"},
	{cmd: "connectors pause", args: []string{"cn1", "--app-id", "a1"}, body: `{}`, method: "POST", path: "/api/v1/apps/a1/connectors/cn1/pause"},
	{cmd: "connectors resume", args: []string{"cn1", "--app-id", "a1"}, body: `{}`, method: "POST", path: "/api/v1/apps/a1/connectors/cn1/resume"},
	{cmd: "connectors schedule", args: []string{"cn1", "--app-id", "a1", "--cron", "0 3 * * *"}, body: `{}`, method: "POST", path: "/api/v1/apps/a1/connectors/cn1/schedule"},
	{cmd: "connectors credentials rotate", args: []string{"--app-id", "a1", "--connector-id", "cn1"},
		body: `{"credential":{"id":"cr-1","clientId":"cid","clientSecret":"s3"}}`, want: `{"id":"cr-1","clientId":"cid","clientSecret":"s3"}`,
		ids: []string{".id", ".clientId", ".clientSecret"}, method: "POST", path: "/api/v1/apps/connectors/credentials"},
	{cmd: "connectors credentials revoke", args: []string{"cr-1", "--app-id", "a1", "--connector-id", "cn1"}, body: `{}`, method: "POST", path: "/api/v1/apps/a1/connectors/cn1/credentials/cr-1"},

	// functions
	{cmd: "functions create", args: []string{"--display-name", "zz"}, body: tblFunction, want: tblFunctionDoc, ids: idPath, method: "POST", path: "/api/v1/functions"},
	{cmd: "functions update", args: []string{"fn-1", "--display-name", "zz"}, body: tblFunction, want: tblFunctionDoc, ids: idPath, method: "POST", path: "/api/v1/functions/update"},
	{cmd: "functions delete", args: []string{"fn-1"}, body: `{}`, method: "DELETE", path: "/api/v1/functions/fn-1"},
	{cmd: "functions invoke", args: []string{"fn-1", "--commit-id", "c-1"}, body: `{"invocationId":"inv-1"}`, ids: []string{".invocationId"},
		method: "POST", path: "/api/v1/functions/fn-1/invoke", reads: 1},
	// entitlements
	{cmd: "entitlements create", args: []string{"--app-id", "app-1", "--display-name", "e", "--resource-type-id", "rt-1", "--resource-id", "r-1"},
		body: tblEnt, want: tblEntDoc, ids: []string{".id", ".appResourceTypeId", ".appResourceId"}, method: "POST", path: "/api/v1/apps/app-1/entitlements"},
	{cmd: "entitlements update", args: []string{"e-1", "--app-id", "app-1", "--description", "d"}, body: tblEnt, want: tblEntDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/entitlements/e-1"},
	{cmd: "entitlements account-provisioning set", args: []string{"e-1", "--app-id", "app-1", "--connector-id", "cn1", "--field", "email=subject.email", "--save-to-vault-id", "v1"},
		body: tblEnt, want: tblEntDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/entitlements/e-1", reads: 1},
	{cmd: "entitlements delete", args: []string{"e-1", "--app-id", "app-1"}, body: `{}`, method: "DELETE", path: "/api/v1/apps/app-1/entitlements/e-1"},
	{cmd: "entitlements add-owner", args: []string{"e-1", "--app-id", "app-1", "--user-id", "u1"}, body: `{}`, method: "POST", path: "/api/v1/apps/app-1/entitlements/e-1/owners", reads: 1},
	{cmd: "entitlements remove-owner", args: []string{"e-1", "--app-id", "app-1", "--user-id", "u1"}, body: `{}`, method: "DELETE", path: "/api/v1/apps/app-1/entitlements/e-1/owners/u1"},
	{cmd: "entitlements set-owners", args: []string{"e-1", "--app-id", "app-1", "--user-id", "u1"}, body: `{}`, method: "PUT", path: "/api/v1/apps/app-1/entitlements/e-1/owners", reads: 1},
	{cmd: "entitlements proxy-bindings create", args: []string{"--source-app-id", "sa", "--source-entitlement-id", "se", "--destination-app-id", "da", "--destination-entitlement-id", "de"},
		body: tblProxy, want: tblProxyDoc, ids: []string{".srcAppId", ".srcAppEntitlementId", ".dstAppId", ".dstAppEntitlementId"}, method: "POST", path: "/api/v1/apps/sa/se/bindings/da/de"},
	{cmd: "entitlements automation create", args: []string{"e-1", "--app-id", "app-1", "--display-name", "zz-a", "--none"},
		body: `{"automation":{"appEntitlementId":"e-1","displayName":"zz-a","none":{}}}`, want: `{"appEntitlementId":"e-1","displayName":"zz-a","none":{}}`, ids: []string{".appEntitlementId"},
		method: "POST", path: "/api/v1/apps/app-1/entitlements/e-1/automation/create"},
	{cmd: "entitlements automation update", args: []string{"e-1", "--app-id", "app-1", "--display-name", "zz-b"},
		body: `{"AppEntitlementAutomation":{"appEntitlementId":"e-1","displayName":"zz-b"}}`, want: `{"appEntitlementId":"e-1","displayName":"zz-b"}`, ids: []string{".appEntitlementId"},
		method: "POST", path: "/api/v1/apps/app-1/entitlements/e-1/automation/update"},
	{cmd: "entitlements automation delete", args: []string{"e-1", "--app-id", "app-1"}, body: `{}`, method: "DELETE", path: "/api/v1/apps/app-1/entitlements/e-1/automation"},
	{cmd: "entitlements automation exclusions add", args: []string{"e-1", "--app-id", "app-1", "--user-id", "u1"}, body: `{}`, method: "POST", path: "/api/v1/apps/app-1/entitlements/e-1/automation/exclusions", reads: 1},
	{cmd: "entitlements automation exclusions remove", args: []string{"e-1", "--app-id", "app-1", "--user-id", "u1"}, body: `{}`, method: "DELETE", path: "/api/v1/apps/app-1/entitlements/e-1/automation/exclusions", reads: 1},
	{cmd: "entitlements proxy-bindings delete", args: []string{"--source-app-id", "sa", "--source-entitlement-id", "se", "--destination-app-id", "da", "--destination-entitlement-id", "de"},
		body: `{}`, method: "DELETE", path: "/api/v1/apps/sa/se/bindings/da/de"},
	// findings
	{cmd: "findings create", args: []string{"--body-file", "@{}"}, body: `{"finding":{"id":"f1","state":"OPEN"}}`, want: `{"id":"f1","state":"OPEN"}`, ids: idPath},
	{cmd: "findings state", args: []string{"f1", "--body-file", "@{}"}, body: `{"finding":{"id":"f1","state":"CLOSED"}}`, want: `{"id":"f1","state":"CLOSED"}`, ids: idPath},
	{cmd: "findings assignee", args: []string{"f1", "--body-file", "@{}"}, body: `{"finding":{"id":"f1","assigneeUserId":"u1"}}`, want: `{"id":"f1","assigneeUserId":"u1"}`, ids: idPath},
	{cmd: "findings create-task", args: []string{"f1"}, body: `{"finding":{"id":"f1","taskId":""},"taskId":"t1"}`, ids: []string{".taskId", ".finding.id"}},
	{cmd: "findings bulk-state", args: []string{"--body-file", "@{}"}, body: `{"bulkActionId":"b1"}`, ids: []string{".bulkActionId"}},
	{cmd: "findings bulk-create-tasks", args: []string{"--body-file", "@{}"}, body: `{"bulkActionId":"b1"}`, ids: []string{".bulkActionId"}},
	{cmd: "findings settings update", args: []string{"--body-file", "@{}"}, body: `{"list":[{"id":"s1"}]}`, ids: []string{".list[]"}},
	{cmd: "findings settings edge update", args: []string{"--body-file", `@{"settings":[{"category":"C","enabled":true}]}`}, body: `{"list":[{"category":"C","enabled":true}],"subcategories":[]}`, method: "POST", path: "/api/v1/findings/settings/edge/update"},
	{cmd: "findings routing-rules create", args: []string{"--body-file", "@{}"}, body: `{"routingRule":{"id":"r1"}}`, want: `{"id":"r1"}`, ids: idPath},
	{cmd: "findings routing-rules update", args: []string{"r1", "--body-file", "@{}"}, body: `{"routingRule":{"id":"r1","displayName":"n"}}`, want: `{"id":"r1","displayName":"n"}`, ids: idPath},
	{cmd: "findings routing-rules delete", args: []string{"r1"}, body: `{}`},
	{cmd: "findings transformation-rules create", args: []string{"--body-file", "@{}"}, body: `{"transformationRule":{"id":"x1"}}`, want: `{"id":"x1"}`, ids: idPath},
	{cmd: "findings transformation-rules update", args: []string{"x1", "--body-file", "@{}"}, body: `{"transformationRule":{"id":"x1","displayName":"n"}}`, want: `{"id":"x1","displayName":"n"}`, ids: idPath},
	{cmd: "findings transformation-rules delete", args: []string{"x1"}, body: `{}`},
	// grants
	{cmd: "grants add", args: cat(ent, []string{"--user-id", "u1"}), body: `{"failedUsersErrorMap":{},"bulkActionId":"b1"}`, ids: []string{".bulkActionId"}, method: "POST", path: "/api/v1/apps/app-1/entitlements/ent-1/add-manual-user", reads: 1},
	{cmd: "grants remove", args: cat(ent, []string{"--app-user-id", "au-1"}), body: `{"revokeTaskId":"t1"}`, ids: []string{".revokeTaskId"},
		method: "DELETE", path: "/api/v1/apps/app-1/entitlements/ent-1/remove-membership"},
	{cmd: "grants update-duration", args: cat(ent, []string{"--app-user-id", "au-1", "--deprovision-at", "2026-12-01T00:00:00Z"}),
		body: `{"binding":{"appUserId":"au-1","deprovisionAt":"2026-12-01T00:00:00Z"}}`, want: `{"appUserId":"au-1","deprovisionAt":"2026-12-01T00:00:00Z"}`, ids: []string{".appUserId", ".deprovisionAt"},
		method: "POST", path: "/api/v1/apps/app-1/entitlements/ent-1/users/au-1/update-grant-duration"},
	{cmd: "grants remove-duration", args: cat(ent, []string{"--app-user-id", "au-1"}),
		body: `{"binding":{"appUserId":"au-1","deprovisionAt":null}}`, want: `{"appUserId":"au-1","deprovisionAt":null}`, ids: []string{".appUserId"},
		method: "POST", path: "/api/v1/apps/app-1/entitlements/ent-1/users/au-1/remove-grant-duration"},
	// mcp
	{cmd: "mcp bindings create", args: cat(mcpScope, []string{"--toolset-id=ts1", "--tool-id=t1"}), body: `{"bindings":[{"mcpToolId":"t1"}]}`, ids: []string{".bindings[].mcpToolId"}},
	{cmd: "mcp bindings delete", args: cat(mcpScope, []string{"--toolset-id=ts1", "--tool-id=t1"}), body: `{}`},
	{cmd: "mcp classifiers create", args: []string{"--body-file", `@{"displayName":"zz"}`}, body: tblClassifier, want: tblClassDoc, ids: idPath},
	{cmd: "mcp classifiers update", args: []string{"cl1", "--body-file", `@{"displayName":"zz"}`, "--update-mask=description"}, body: tblClassifier, want: tblClassDoc, ids: idPath},
	{cmd: "mcp classifiers delete", args: []string{"cl1"}, body: `{}`},
	{cmd: "mcp classifiers templates add-rule", args: []string{"cl1", "tp1", "--body-file", "@{}"}, body: tblClassifier, want: tblClassDoc, ids: idPath},
	{cmd: "mcp classifiers templates instantiate", args: []string{"tp1"}, body: tblClassifier, want: tblClassDoc, ids: idPath},
	{cmd: "mcp classifiers bindings create", args: []string{"--body-file", `@{"surface":"S","classifierId":"cl1"}`}, body: `{"binding":{"id":"b1","surface":"S"}}`, want: `{"id":"b1","surface":"S"}`, ids: idPath},
	{cmd: "mcp classifiers bindings delete", args: []string{"b1"}, body: `{}`},
	// settings
	{cmd: "settings ai-governance update", args: []string{"--audit-verbosity", "full"}, body: `{"aiGovernanceSettings":{"auditVerbosity":"AUDIT_VERBOSITY_FULL"}}`, want: `{"auditVerbosity":"AUDIT_VERBOSITY_FULL"}`, method: "POST", path: "/api/v1/settings/ai-governance"},
	{cmd: "settings session update", args: []string{"--max-session-length", "8h"}, body: `{"sessionSettings":{"maxSessionLength":"28800s"}}`, want: `{"maxSessionLength":"28800s"}`, method: "POST", path: "/api/v1/settings/session"},
	{cmd: "settings sso update", args: []string{"--enabled=false"}, body: `{"settings":{"enabled":false}}`, want: `{"enabled":false}`, method: "POST", path: "/api/v1/settings/sso"},
	{cmd: "settings cross-app-access update", args: []string{"--enabled=false"}, body: `{"settings":{"enabled":false}}`, want: `{"enabled":false}`, method: "POST", path: "/api/v1/settings/cross-app-access"},
	// No "@": the preview masks a user@host string's user part.
	{cmd: "settings contacts update", args: []string{"--security-email", "security-team"}, body: `{"contacts":{"securityEmails":["security-team"]}}`, want: `{"securityEmails":["security-team"]}`, method: "POST", path: "/api/v1/settings/contacts"},
	{cmd: "settings request update", args: []string{"--max-bulk-entitlement-selection", "11"}, body: `{"requestSettings":{"maxBulkEntitlementSelection":11}}`, want: `{"maxBulkEntitlementSelection":11}`, method: "POST", path: "/api/v1/settings/request"},
	{cmd: "settings domains set", args: []string{"--domain", "zz.example.com"}, body: `{"list":[{"id":"d1","domain":"zz.example.com"}]}`, ids: []string{".list[].id"}, method: "PUT", path: "/api/v1/settings/domains"},
	{cmd: "settings notifications org update", args: []string{"--body-file", `@{"channelSettings":{"email":{"enabled":true}}}`}, body: `{"orgNotificationSettings":{"channelSettings":{"email":{"enabled":true}}}}`, want: `{"channelSettings":{"email":{"enabled":true}}}`, method: "POST", path: "/api/v1/settings/notifications/org"},
	{cmd: "settings notifications user update", args: []string{"--body-file", `@{"channelSettings":{"email":{"enabled":true}}}`}, body: `{"userNotificationSettings":{"channelSettings":{"email":{"enabled":true}}}}`, want: `{"channelSettings":{"email":{"enabled":true}}}`, method: "POST", path: "/api/v1/settings/notifications/user"},
	{cmd: "mcp classifiers policy update", args: []string{"--body-file", `@{"defaultOutcome":"X"}`, "--update-mask=defaultOutcome"}, body: `{"policy":{"defaultOutcome":"X"}}`, want: `{"defaultOutcome":"X"}`},
	{cmd: "mcp classifiers tool-gates create", args: []string{"--body-file", `@{"displayName":"zz"}`}, body: tblGate, want: tblGateDoc, ids: idPath},
	{cmd: "mcp classifiers tool-gates update", args: []string{"g1", "--body-file", `@{"displayName":"zz"}`, "--update-mask=enabled"}, body: tblGate, want: tblGateDoc, ids: idPath},
	{cmd: "mcp classifiers tool-gates delete", args: []string{"g1"}, body: `{}`},
	{cmd: "mcp servers register", args: []string{"--app-id=a1", "--type=external", "--display-name=zz", "--server-url=https://mcp.example.invalid"},
		body: `{"mcpServer":{"connectorId":"cn1","displayName":"zz"},"accessProfilesAttached":2}`, want: `{"connectorId":"cn1","displayName":"zz","accessProfilesAttached":2}`, ids: []string{".connectorId"}, reads: 1},
	{cmd: "mcp servers update", args: []string{"cn1", "--app-id=a1", "--display-name=zz"}, body: tblServer, want: tblServerDoc, ids: []string{".connectorId"}},
	{cmd: "mcp servers update-credentials", args: []string{"cn1", "--app-id=a1", "--type=external", "--server-url=https://mcp.example.invalid"},
		body: `{"mcpServer":{"connectorId":"cn1"}}`, want: `{"connectorId":"cn1"}`, ids: []string{".connectorId"}},
	{cmd: "mcp servers delete", args: []string{"cn1", "--app-id=a1"}, body: `{}`},
	{cmd: "mcp servers resync-tools", args: []string{"cn1", "--app-id=a1"}, body: `{}`},
	{cmd: "mcp tools approve", args: cat([]string{"t1"}, mcpScope), body: `{"tool":{"id":"t1","state":"MCP_TOOL_STATE_APPROVED"}}`, want: `{"id":"t1","state":"MCP_TOOL_STATE_APPROVED"}`, ids: idPath},
	{cmd: "mcp tools delete", args: cat([]string{"t1"}, mcpScope), body: `{}`},
	{cmd: "mcp prompts approve", args: cat([]string{"p1"}, mcpScope), body: `{"prompt":{"id":"p1","state":"MCP_PROMPT_STATE_APPROVED"}}`, want: `{"id":"p1","state":"MCP_PROMPT_STATE_APPROVED"}`, ids: idPath},
	{cmd: "mcp resources approve", args: cat([]string{"r1"}, mcpScope), body: `{"resource":{"id":"r1","state":"MCP_RESOURCE_STATE_APPROVED"}}`, want: `{"id":"r1","state":"MCP_RESOURCE_STATE_APPROVED"}`, ids: idPath},
	{cmd: "mcp toolsets create", args: cat(mcpScope, []string{"--display-name=zz"}), body: tblToolset, want: tblToolsetDoc, ids: idPath},
	{cmd: "mcp toolsets update", args: cat([]string{"ts1"}, mcpScope, []string{"--display-name=zz"}), body: tblToolset, want: tblToolsetDoc, ids: idPath},
	{cmd: "mcp toolsets delete", args: cat([]string{"ts1"}, mcpScope), body: `{}`},
	// policies
	{cmd: "policies create", args: []string{"--display-name", "zz", "--policy-type", "grant", "--steps-file", `@[{"approval":{"users":{"userIds":["u1"]}}},{"accept":{}}]`}, body: tblPolicy, want: tblPolicyDoc, ids: idPath},
	{cmd: "policies update", args: []string{"pol1", "--display-name", "zz"}, body: tblPolicy, want: tblPolicyDoc, ids: idPath},
	{cmd: "policies delete", args: []string{"pol1"}, body: `{}`},
	// requests
	{cmd: "requests create grant", args: cat([]string{"--user-id", "u1"}, ent), body: tblTask(""), want: tblTaskDoc(""), ids: idPath, reads: 1},
	{cmd: "requests create action", args: []string{"--action-id", "act-1"}, body: tblTask(""), want: tblTaskDoc(""), ids: idPath, method: "POST", path: "/api/v1/task/action"},
	{cmd: "requests create resource-action", args: []string{"--action-id", "act-1"}, body: tblTask(""), want: tblTaskDoc(""), ids: idPath, method: "POST", path: "/api/v1/task/resource-action"},
	{cmd: "requests create revoke", args: cat([]string{"--user-id", "u1"}, ent), body: tblTask(""), want: tblTaskDoc(""), ids: idPath, reads: 1},
	// role-mining
	{cmd: "role-mining trigger", body: `{"runId":"run1"}`, ids: []string{".runId"}},
	{cmd: "role-mining suggestions state", args: []string{"s1", "--body-file", "@{}"}, body: `{"suggestion":{"id":"s1","suggestionState":"DISMISSED"}}`, want: `{"id":"s1","suggestionState":"DISMISSED"}`, ids: idPath},
	{cmd: "role-mining config update", args: []string{"--body-file", "@{}"}, body: `{"config":{"minCohortSize":10}}`, want: `{"minCohortSize":10}`},
	{cmd: "role-mining custom-analysis trigger", args: []string{"--body-file", "@{}"}, body: `{"id":"a1"}`, ids: idPath},
	{cmd: "role-mining custom-analysis evaluate", args: []string{"a1", "--body-file", "@{}"}, body: `{"coverage":3}`},
	{cmd: "role-mining access-profiles create", args: []string{"--body-file", "@{}"}, body: `{"accessProfileId":"ap1","celExpression":"true"}`, ids: []string{".accessProfileId"}},
	// bridges
	{cmd: "bridges create", args: []string{"--display-name", "zz"}, body: `{"bridge":{"id":"br-1","displayName":"zz","appliance":null}}`, want: `{"id":"br-1","displayName":"zz","appliance":null}`, ids: idPath, method: "POST", path: "/api/v1/iam/tunnel/bridges"},
	{cmd: "bridges update", args: []string{"br-1", "--description", "d"}, body: `{"bridge":{"id":"br-1","description":"d"}}`, want: `{"id":"br-1","description":"d"}`, ids: idPath, method: "PATCH", path: "/api/v1/iam/tunnel/bridges/br-1"},
	{cmd: "bridges delete", args: []string{"br-1"}, body: `{}`, method: "DELETE", path: "/api/v1/iam/tunnel/bridges/br-1"},
	{cmd: "bridges credentials create", args: []string{"br-1"},
		body: `{"credential":{"id":"word-slug-1","clientId":"cid","clientSecret":"s3","bridgeId":"br-1"}}`, want: `{"id":"word-slug-1","clientId":"cid","clientSecret":"s3","bridgeId":"br-1"}`,
		ids: []string{".id", ".clientId", ".clientSecret"}, method: "POST", path: "/api/v1/iam/tunnel/bridges/br-1/credentials"},
	{cmd: "bridges credentials revoke", args: []string{"word-slug-1"}, body: `{}`, method: "DELETE", path: "/api/v1/iam/tunnel/credentials/word-slug-1"},
	// service-principals
	{cmd: "service-principals create", args: []string{"--display-name", "zz"}, body: tblSP, want: tblSPDoc, ids: idPath, method: "POST", path: "/api/v1/service_principals"},
	{cmd: "service-principals update", args: []string{"sp-1", "--display-name", "zz"}, body: tblSP, want: tblSPDoc, ids: idPath, method: "PATCH", path: "/api/v1/service_principals/sp-1"},
	{cmd: "service-principals delete", args: []string{"sp-1"}, body: `{}`, method: "DELETE", path: "/api/v1/service_principals/sp-1"},
	{cmd: "service-principals credentials create", args: []string{"sp-1", "--display-name", "ci"},
		body: `{"credential":{"id":"c-1","clientId":"cid"},"clientSecret":"s3"}`, want: `{"id":"c-1","clientId":"cid","clientSecret":"s3"}`,
		ids: []string{".id", ".clientId", ".clientSecret"}, method: "POST", path: "/api/v1/service_principals/sp-1/credentials"},
	{cmd: "service-principals credentials update", args: []string{"c-1", "--service-principal-id", "sp-1", "--display-name", "n"},
		body: `{"credential":{"id":"c-1","displayName":"n"}}`, want: `{"id":"c-1","displayName":"n"}`, ids: idPath, method: "PATCH", path: "/api/v1/service_principals/sp-1/credentials/c-1"},
	{cmd: "service-principals credentials revoke", args: []string{"c-1", "--service-principal-id", "sp-1"}, body: `{}`, method: "DELETE", path: "/api/v1/service_principals/sp-1/credentials/c-1"},
	{cmd: "service-principals bindings add", args: []string{"--service-principal-id", "sp-1", "--function-id", "fn-1"}, body: `{}`, method: "POST", path: spBindingsPath},
	{cmd: "service-principals bindings delete", args: []string{"--service-principal-id", "sp-1", "--function-id", "fn-1"}, body: `{}`, method: "POST", path: spBindingsDeletePath},
	// tasks
	{cmd: "tasks approve", args: []string{"task-1", "--policy-step-id", "s"}, body: tblTask("ticketActionId"), want: tblTaskDoc("ticketActionId"), ids: tblTaskIDs("ticketActionId")},
	{cmd: "tasks deny", args: []string{"task-1"}, body: tblTask("ticketActionId"), want: tblTaskDoc("ticketActionId"), ids: tblTaskIDs("ticketActionId"), reads: 1, stderr: tblStep},
	{cmd: "tasks close", args: []string{"task-1"}, body: tblTask("taskActionId"), want: tblTaskDoc("taskActionId"), ids: tblTaskIDs("taskActionId")},
	{cmd: "tasks comment", args: []string{"task-1", "--comment", "hi"}, body: tblTask(""), want: tblTaskDoc(""), ids: tblTaskIDs("")},
	{cmd: "tasks process", args: []string{"task-1"}, body: tblTask(""), want: tblTaskDoc(""), ids: tblTaskIDs("")},
	{cmd: "tasks reassign", args: []string{"task-1", "--to-user-id", "u1", "--policy-step-id", "s"}, body: tblTask("ticketActionId"), want: tblTaskDoc("ticketActionId"), ids: tblTaskIDs("ticketActionId"), reads: 1},
	{cmd: "tasks reset", args: []string{"task-1"}, body: tblTask("ticketActionId"), want: tblTaskDoc("ticketActionId"), ids: tblTaskIDs("ticketActionId")},
	{cmd: "tasks restart", args: []string{"task-1"}, body: tblTask("ticketActionId"), want: tblTaskDoc("ticketActionId"), ids: tblTaskIDs("ticketActionId"), reads: 1, stderr: tblStep},
	{cmd: "tasks skip-step", args: []string{"task-1", "--policy-step-id", "s"}, body: tblTask("ticketActionId"), want: tblTaskDoc("ticketActionId"), ids: tblTaskIDs("ticketActionId")},
	{cmd: "tasks escalate", args: []string{"task-1"}, body: tblTask("ticketActionId"), want: tblTaskDoc("ticketActionId"), ids: tblTaskIDs("ticketActionId"), reads: 1, stderr: tblStep, method: "POST", path: "/api/v1/tasks/task-1/action/escalate"},
	{cmd: "tasks retry-provisioning", args: []string{"task-1", "--policy-step-id", "s"}, body: tblTask("ticketActionId"), want: tblTaskDoc("ticketActionId"), ids: tblTaskIDs("ticketActionId"), method: "POST", path: "/api/v1/tasks/task-1/action/retry-provisioning"},
	{cmd: "tasks update-request-data", args: []string{"task-1", "--data-file", `@{"zz":"x"}`}, body: tblTask("ticketActionId"), want: tblTaskDoc("ticketActionId"), ids: tblTaskIDs("ticketActionId"), method: "POST", path: "/api/v1/tasks/task-1/action/update-request-data"},
	{cmd: "tasks update-grant-duration", args: []string{"task-1", "--duration", "1h"}, body: tblTask("ticketActionId"), want: tblTaskDoc("ticketActionId"), ids: tblTaskIDs("ticketActionId")},
	// webhooks
	{cmd: "webhooks create", args: []string{"--display-name", "zz", "--destination-url", "https://hooks.example.com/x"}, body: tblWebhook, want: tblWebhookDoc, ids: idPath, method: "POST", path: "/api/v1/webhooks"},
	{cmd: "webhooks update", args: []string{"wh-1", "--description", "d"}, body: tblWebhook, want: tblWebhookDoc, ids: idPath, method: "POST", path: "/api/v1/webhooks/wh-1"},
	{cmd: "webhooks test", args: []string{"wh-1"}, body: `{"webhook":{"id":"inst-1","webhookId":"wh-1"}}`, want: `{"id":"inst-1","webhookId":"wh-1"}`, ids: []string{".id", ".webhookId"}, method: "POST", path: "/api/v1/webhooks/wh-1/test"},
	{cmd: "webhooks delete", args: []string{"wh-1"}, body: `{}`, method: "DELETE", path: "/api/v1/webhooks/wh-1"},
	// decoys
	{cmd: "decoys create", args: []string{"--workload-fed-provider-id", "p-1", "--workload-fed-condition", "true", "--workload-fed-service-principal-user-id", "u-1", "--display-name", "zz"}, body: tblDecoy, want: tblDecoyDoc, ids: idPath, method: "POST", path: "/api/v1/decoys", reads: 1},
	{cmd: "decoys update", args: []string{"d-1", "--disabled"}, body: tblDecoy, want: tblDecoyDoc, ids: idPath, method: "PATCH", path: "/api/v1/decoys/d-1", reads: 1},
	{cmd: "decoys rotate", args: []string{"d-1"}, body: tblDecoy, want: tblDecoyDoc, ids: idPath, method: "POST", path: "/api/v1/decoys/d-1/rotate"},
	{cmd: "decoys delete", args: []string{"d-1"}, body: `{}`, method: "DELETE", path: "/api/v1/decoys/d-1", reads: 1},
	// hooks and users set-delegation
	{cmd: "hooks create", args: []string{"--display-name", "zz", "--event", "pre-tool-use", "--function-id", "fn-1"}, body: `{"hook":{"id":"hk-1","displayName":"zz"}}`, want: `{"id":"hk-1","displayName":"zz"}`, ids: idPath, method: "POST", path: "/api/v1/hooks", reads: 1},
	{cmd: "hooks update", args: []string{"hk-1", "--priority", "3"}, body: `{"hook":{"id":"hk-1","displayName":"zz"}}`, want: `{"id":"hk-1","displayName":"zz"}`, ids: idPath, method: "POST", path: "/api/v1/hooks/hk-1"},
	{cmd: "hooks delete", args: []string{"hk-1"}, body: `{}`, method: "DELETE", path: "/api/v1/hooks/hk-1"},
	{cmd: "users set-delegation", args: []string{"u-1", "--delegate-user-id", "u-2"}, body: `{"item":{"userId":"u-1","delegatedUserId":"u-2"}}`, want: `{"userId":"u-1","delegatedUserId":"u-2"}`, ids: []string{".userId"}, method: "POST", path: "/api/v1/users/u-1/set-delegation-by-admin"},

	// workload federation
	{cmd: "service-principals trusts create", args: []string{"sp-1", "--provider-id", "pr-1", "--display-name", "zz", "--condition", "true"}, body: tblTrust, want: tblTrustDoc, ids: []string{".clientId"}, method: "POST", path: "/api/v1/service_principals/sp-1/trusts", reads: 1},
	{cmd: "service-principals trusts update", args: []string{"t-1@tenant.example.com/wfe", "--service-principal-id", "sp-1", "--disabled"}, body: tblTrust, want: tblTrustDoc, ids: []string{".clientId"}, method: "PATCH", path: "/api/v1/service_principals/sp-1/trusts/t-1"},
	{cmd: "service-principals trusts delete", args: []string{"t-1", "--service-principal-id", "sp-1"}, body: `{}`, method: "DELETE", path: "/api/v1/service_principals/sp-1/trusts/t-1"},
	{cmd: "workload-federation providers create", args: []string{"--display-name", "zz", "--issuer-url", "https://issuer.example.com", "--well-known-provider", "custom"}, body: tblWFProvider, want: tblWFProviderDoc, ids: idPath, method: "POST", path: "/api/v1/workload_federation/providers"},
	{cmd: "workload-federation providers update", args: []string{"pr-1", "--disabled"}, body: tblWFProvider, want: tblWFProviderDoc, ids: idPath, method: "PATCH", path: "/api/v1/workload_federation/providers/pr-1"},
	{cmd: "workload-federation providers delete", args: []string{"pr-1"}, body: `{}`, method: "DELETE", path: "/api/v1/workload_federation/providers/pr-1"},
	{cmd: "xaa resource-servers create", args: []string{"--app-id", "app-1", "--audience", "https://a.example.com", "--display-name", "zz"}, body: tblXAARS, want: tblXAARSDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/xaa/resource_servers", reads: 1},
	{cmd: "xaa resource-servers update", args: []string{"rs-1", "--app-id", "app-1", "--description", "d"}, body: tblXAARS, want: tblXAARSDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/xaa/resource_servers/rs-1", reads: 1},
	{cmd: "xaa resource-servers delete", args: []string{"rs-1", "--app-id", "app-1"}, body: `{}`, method: "DELETE", path: "/api/v1/apps/app-1/xaa/resource_servers/rs-1"},
	{cmd: "xaa resource-servers resync-scopes", args: []string{"rs-1", "--app-id", "app-1"}, body: `{}`, method: "POST", path: "/api/v1/apps/app-1/xaa/resource_servers/rs-1/resync_scopes"},
	{cmd: "xaa scopes create", args: []string{"--app-id", "app-1", "--resource-server-id", "rs-1", "--scope-value", "zz.read", "--display-name", "zz"}, body: tblXAAScope, want: tblXAAScopeDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/xaa/scopes", reads: 2},
	{cmd: "xaa scopes update", args: []string{"sc-1", "--app-id", "app-1", "--state", "enabled"}, body: tblXAAScope, want: tblXAAScopeDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/xaa/scopes/sc-1", reads: 1},
	{cmd: "xaa scopes delete", args: []string{"sc-1", "--app-id", "app-1"}, body: `{}`, method: "DELETE", path: "/api/v1/apps/app-1/xaa/scopes/sc-1"},
	{cmd: "xaa access-profiles create", args: []string{"--app-id", "app-1", "--resource-server-id", "rs-1", "--display-name", "zz"}, body: tblXAAProfile, want: tblXAAProfileDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/xaa/access_profiles", reads: 2},
	{cmd: "xaa access-profiles update", args: []string{"ap-1", "--app-id", "app-1", "--description", "d"}, body: tblXAAProfile, want: tblXAAProfileDoc, ids: idPath, method: "POST", path: "/api/v1/apps/app-1/xaa/access_profiles/ap-1", reads: 1},
	{cmd: "xaa access-profiles delete", args: []string{"ap-1", "--app-id", "app-1"}, body: `{}`, method: "DELETE", path: "/api/v1/apps/app-1/xaa/access_profiles/ap-1"},
	{cmd: "xaa access-profiles add-scopes", args: []string{"ap-1", "--app-id", "app-1", "--scope-id", "sc-1"}, body: tblXAABindings, method: "POST", path: "/api/v1/apps/app-1/xaa/access_profiles/ap-1/scope_bindings", reads: 1},
	{cmd: "xaa access-profiles remove-scopes", args: []string{"ap-1", "--app-id", "app-1", "--scope-id", "sc-1"}, body: `{}`, method: "POST", path: "/api/v1/apps/app-1/xaa/access_profiles/ap-1/scope_bindings/delete", reads: 1},
	{cmd: "xaa client-audience-mappings create", args: []string{"--resource-server-id", "rs-1", "--client-key", "dcr://ck-1", "--audience-client-id", "aud-1"}, body: tblXAAMappingCreate, want: tblXAAMappingCreateDoc, method: "POST", path: "/api/v1/xaa/resource_servers/rs-1/client_audience_mappings", reads: 1},
	{cmd: "xaa client-audience-mappings update", args: []string{"dcr://ck-1", "--resource-server-id", "rs-1", "--disabled"}, body: tblXAAMapping, want: tblXAAMappingDoc, method: "POST", path: "/api/v1/xaa/resource_servers/rs-1/client_audience_mappings/update", reads: 1},
	{cmd: "xaa client-audience-mappings delete", args: []string{"dcr://ck-1", "--resource-server-id", "rs-1"}, body: `{}`, method: "POST", path: "/api/v1/xaa/resource_servers/rs-1/client_audience_mappings/delete"},
}

// tblGet answers every pre-send read: the policy-step, user, catalog-id and
// self lookups.
const tblGet = `{"accessReviewTemplate":{"id":"t1","displayName":"zz","policyId":"pol1"},"policy":{"id":"pol1","policyType":"POLICY_TYPE_CERTIFY"},"appResourceTypeView":{"appResourceType":{"id":"rt-1"}},"connectorView":{"connector":{"id":"cn1","config":{"@type":"type.googleapis.com/c1.api.app.v1.EnvConfig"}}},"taskView":{"task":{"id":"task-1","policy":{"current":{"id":"step-9"}}}},"user":{"id":"u1"},"userId":"self-1",` +
	`"list":[{"id":"ty-1","displayName":"Department","name":"Risk Level","appUserProfile":{}}],` +
	`"attribute":{"userAttributeMapping":{"id":"map-1","attributeType":{"id":"ty-1","displayName":"Department","appUserProfile":{"appId":"app-1","appUserProfileAttributeKey":"department"}}}},` +
	`"resourceServer":{"id":"rs-1","displayName":"zz","normalizedAudience":"https://a.example.com"},"scope":{"id":"sc-1","displayName":"zz","scopeValue":"zz.read","xaaResourceServerId":"rs-1"},"accessProfile":{"id":"ap-1","displayName":"zz","xaaResourceServerId":"rs-1"},` +
	`"app":{"id":"app-1"},"routingRule":{"id":"rr-1","displayName":"zz","settings":{}},` +
	`"clientAudienceMapping":{"xaaResourceServerId":"rs-1","clientKey":"dcr://ck-1","audienceClientId":"aud-1"},` +
	`"exporter":{"exportId":"ex-1","displayName":"zz","datasource":{"datasourceId":"ds-1","prefix":"zz/","format":"EXPORT_FORMAT_OCSF_JSON_GZIP"}}}`

func tableRoute(body string) func(*http.Request, int) mutReply {
	return func(r *http.Request, _ int) mutReply {
		if live, ok := liveRefBody(r); ok {
			return mutReply{body: live}
		}
		if r.Method == http.MethodGet {
			return mutReply{body: tblGet}
		}
		return mutReply{body: body}
	}
}

// argv expands the "@<json>" placeholders into temp files.
func (row mutationRow) argv(t *testing.T, extra ...string) []string {
	t.Helper()
	out := strings.Fields(row.cmd)
	for _, a := range row.args {
		if strings.HasPrefix(a, "@") {
			a = writeTempFile(t, a[1:])
		}
		out = append(out, a)
	}
	return append(out, extra...)
}

func (row mutationRow) batch() bool {
	_, ok := batchCommands["c1i "+row.cmd]
	return ok
}

// wantStdout is the exact bytes: an indented document, or a compact line for
// a batch.
func (row mutationRow) wantStdout(t *testing.T) string {
	t.Helper()
	want := row.want
	if want == "" {
		want = row.body
	}
	if row.batch() {
		return want + "\n"
	}
	return indentJSON(t, want)
}

// jqResolves reports whether `jq -e path` succeeds on doc with a non-empty
// value: the last output exists and is not null, false or "".
func jqResolves(doc any, path string) bool {
	vals := []any{doc}
	for _, seg := range strings.Split(strings.TrimPrefix(path, "."), ".") {
		key, iter := strings.CutSuffix(seg, "[]")
		var next []any
		for _, v := range vals {
			if key != "" {
				m, ok := v.(map[string]any)
				if !ok {
					return false
				}
				v = m[key]
			}
			if !iter {
				next = append(next, v)
				continue
			}
			arr, ok := v.([]any)
			if !ok {
				return false
			}
			next = append(next, arr...)
		}
		vals = next
	}
	if len(vals) == 0 {
		return false
	}
	last := vals[len(vals)-1]
	return last != nil && last != false && last != ""
}

func TestJQResolves(t *testing.T) {
	var doc any
	if err := json.Unmarshal([]byte(`{"id":"x","e":"","n":null,"f":false,"o":{"id":"y"},"l":[{"id":"a"},{"id":"b"}],"z":[]}`), &doc); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		".id": true, ".o.id": true, ".l[].id": true, ".l[]": true,
		".e": false, ".n": false, ".f": false, ".missing": false, ".z[]": false, ".id.x": false, ".o[]": false,
	} {
		if got := jqResolves(doc, path); got != want {
			t.Errorf("jqResolves(%s) = %v, want %v", path, got, want)
		}
	}
}

// TestMutationTableCoversEveryMutation: the table has exactly one row per
// command Rule B classifies as mutating.
func TestMutationTableCoversEveryMutation(t *testing.T) {
	ix := loadSrcIndex(t, nil)
	want := map[string]bool{}
	for _, l := range leafCommands(t, ix) {
		if len(ix.closureOf(l.root).helpers) > 0 {
			want[strings.TrimPrefix(l.path, "c1i ")] = true
		}
	}
	have := map[string]bool{}
	for _, row := range mutationTable {
		if have[row.cmd] {
			t.Errorf("%s has two rows", row.cmd)
		}
		have[row.cmd] = true
		if !want[row.cmd] {
			t.Errorf("%s has a row but is not a mutating command", row.cmd)
		}
	}
	var missing []string
	for c := range want {
		if !have[c] {
			missing = append(missing, c)
		}
	}
	sort.Strings(missing)
	for _, c := range missing {
		t.Errorf("%s has no mutationTable row", c)
	}
}

// TestMutationTable is the §6.1 table test: each command prints its exact
// document, its id paths resolve, and its preview names the request it sent.
func TestMutationTable(t *testing.T) {
	for _, row := range mutationTable {
		t.Run(row.cmd, func(t *testing.T) {
			t.Setenv("C1I_URL", mutTestURL)
			s := newMutServer(t, tableRoute(row.body))
			r := runMutationCLI(t, s.srv, 0, nil, row.argv(t)...)
			if r.err != nil {
				t.Fatalf("exit %d: %v\n%s", r.exit, r.err, r.stderr)
			}
			if want := row.wantStdout(t); r.stdout != want {
				t.Errorf("stdout = %q, want %q", r.stdout, want)
			}
			if r.stderr != row.stderr {
				t.Errorf("stderr = %q, want %q", r.stderr, row.stderr)
			}
			var doc any
			if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
				t.Fatalf("stdout is not one JSON value: %v", err)
			}
			for _, p := range row.ids {
				if !jqResolves(doc, p) {
					t.Errorf("jq -e %s fails on %s", p, r.stdout)
				}
			}
			sent := s.requests()
			if len(sent) != row.reads+1 {
				t.Fatalf("requests = %+v, want %d reads and one write", sent, row.reads)
			}
			write := sent[len(sent)-1]
			if row.method != "" && (write.method != row.method || write.rawPath != row.path) {
				t.Errorf("write = %s %s, want %s %s", write.method, write.rawPath, row.method, row.path)
			}

			// The preview names that same request and body. A row with no
			// pre-send read must not build a client at all.
			withDryRun(t)
			p := newMutServer(t, tableRoute(row.body))
			psrv := p.srv
			if row.reads == 0 {
				psrv = nil
			}
			r = runMutationCLI(t, psrv, 0, nil, row.argv(t)...)
			if r.err != nil {
				t.Fatalf("preview: exit %d: %v", r.exit, r.err)
			}
			var preview map[string]any
			if err := json.Unmarshal([]byte(r.stdout), &preview); err != nil || len(preview) != 2 || preview["dryRun"] != true {
				t.Fatalf("preview = %q, want exactly dryRun and requests", r.stdout)
			}
			reqs := previewDoc(t, r.stdout)
			last := reqs[len(reqs)-1]
			if last["method"] != write.method || last["url"] != mutTestURL+write.rawPath {
				t.Errorf("preview request = %v %v, want %s %s", last["method"], last["url"], write.method, mutTestURL+write.rawPath)
			}
			if got, want := compactJSON(t, last["body"]), compactRaw(t, write.body); got != want {
				t.Errorf("preview body = %s, sent %s", got, want)
			}
			if want := row.stderr + "dry run: nothing was sent\n"; r.stderr != want {
				t.Errorf("preview stderr = %q, want %q", r.stderr, want)
			}
			for _, q := range p.requests() {
				if isWrite(q.method, q.rawPath) {
					t.Errorf("preview sent %s %s", q.method, q.rawPath)
				}
			}
		})
	}
}

func compactJSON(t *testing.T, v any) string {
	t.Helper()
	if v == nil {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func compactRaw(t *testing.T, s string) string {
	t.Helper()
	if s == "" {
		return ""
	}
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("sent body %q is not JSON: %v", s, err)
	}
	return compactJSON(t, v)
}

// An explicit --fields refuses before anything is sent, with applied:false.
func TestMutationTableRefusesFields(t *testing.T) {
	for _, row := range mutationTable {
		t.Run(row.cmd, func(t *testing.T) {
			t.Setenv("C1I_URL", mutTestURL)
			s := newMutServer(t, tableRoute(row.body))
			r := runMutationCLI(t, s.srv, 0, nil, row.argv(t, "--fields", "id", "--error-format", "json")...)
			if r.exit != exitUsage || r.stdout != "" || len(s.requests()) != 0 {
				t.Errorf("exit %d stdout %q, %d requests; want exit 2, nothing printed or sent", r.exit, r.stdout, len(s.requests()))
			}
			if got := r.errorObject(t)["applied"]; got != false {
				t.Errorf("applied = %v, want false", got)
			}
		})
	}
}

// A write that 404s exits 4 with nothing on stdout and applied:false.
func TestMutationTableNotFound(t *testing.T) {
	for _, row := range mutationTable {
		t.Run(row.cmd, func(t *testing.T) {
			t.Setenv("C1I_URL", mutTestURL)
			s := newMutServer(t, withLiveRefs(func(r *http.Request, n int) mutReply {
				if r.Method == http.MethodGet {
					return mutReply{body: tblGet}
				}
				return mutReply{status: 404, body: `{"code":5}`}
			}))
			r := runMutationCLI(t, s.srv, 0, nil, row.argv(t, "--error-format", "json")...)
			if r.exit != exitNotFound || r.stdout != "" {
				t.Errorf("exit %d stdout %q, want 4 and nothing on stdout", r.exit, r.stdout)
			}
			if got := r.errorObject(t)["applied"]; got != false {
				t.Errorf("applied = %v, want false", got)
			}
		})
	}
}

// R9: an empty 2xx body prints {}.
func TestMutationEmptyBodyPrintsEmptyObject(t *testing.T) {
	for _, args := range [][]string{
		{"apps", "delete", "app-1"},
		{"access-profiles", "delete", "cat-1"},
		{"webhooks", "delete", "wh-1"},
		{"mcp", "servers", "delete", "cn1", "--app-id=a1"},
		{"service-principals", "bindings", "add", "--service-principal-id", "sp-1", "--function-id", "fn-1"},
	} {
		t.Run(strings.Join(args[:2], " "), func(t *testing.T) {
			t.Setenv("C1I_URL", mutTestURL)
			s := newMutServer(t, fixedReply(200, ``))
			r := runMutationCLI(t, s.srv, 0, nil, args...)
			if r.err != nil || r.stdout != "{}\n" {
				t.Errorf("exit %d stdout %q, want {}", r.exit, r.stdout)
			}
		})
	}
}
