package cmd

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

// guideRegisterMCPServer walks through registering a HOSTED or EXTERNAL MCP
// server and approving its discovered tools. Derived from cmd/mcp_servers_register.go,
// cmd/mcp_servers_register_template.go, cmd/mcp_servers_test_connection.go,
// cmd/mcp_tools_approve.go, and cmd/mcp_servers_resync_tools.go.
const guideRegisterMCPServer = `# Register an MCP server

End-to-end walkthrough for registering a new MCP server (HOSTED or EXTERNAL)
under a C1 app, then approving its discovered tools so the MCP gateway will
proxy calls to them. Every step below (other than "docs" commands) requires
authentication — see "c1i auth login". A credential scoped at login
("--scoped-role") gets 403 (exit 3) on calls its roles don't cover.

## 1. Get an app to register under

MCP servers are modeled as a connector under an app. Reuse an existing app or
create a new one:

    c1i apps list
    # pick the target app's "id" from the list -> APP_ID
    # or, to start fresh:
    APP_ID=$(c1i apps create --display-name "My MCP Apps" | jq -er .id)

## 2a. HOSTED: find a catalog entry

HOSTED servers run inside C1 from a catalog impl. Browse the catalog and note
the entry's "id":

    c1i mcp servers catalog list --query "<name>"
    CATALOG_ID=<id from the entry you want>

Skip to step 3 if you're registering an EXTERNAL server instead.

## 2b. EXTERNAL: probe reachability first

Before registering an EXTERNAL server, confirm it's reachable with your
credentials:

    c1i mcp servers test-connection --server-url https://your-mcp-server.example/mcp \
      --transport streamable-http --auth bearer-token --bearer-token "$TOKEN"

The response reports "reachable" (bool), "toolCount" (string), and a
sanitized "failureReason" when it isn't.

## 3. (Optional) Generate a config template for non-trivial auth

The simple auth methods (none, bearer-token, custom-header, basic-auth) can
be passed directly as flags in step 4 — skip this step for those. For OAuth2 /
AWS SigV4 / Google service-account auth, generate a ready-to-edit skeleton
instead of hand-writing the config JSON:

    c1i mcp servers register --print-config-template --auth oauth2 --type hosted > config.json
    # edit config.json, replacing the <placeholders>

For an EXTERNAL server, generate the template with --type external instead;
the hosted template carries mcpServerCatalogId, while the external one carries
url/transportType. Pass the edited file back in step 4 via
--hosted-config-file config.json (or --external-config-file config.json for
EXTERNAL).

## 4. Register the server

HOSTED:

    c1i mcp servers register --app-id "$APP_ID" --type hosted \
      --display-name "My Server" --catalog-id "$CATALOG_ID" --auth none

EXTERNAL:

    c1i mcp servers register --app-id "$APP_ID" --type external \
      --display-name "My Server" --server-url https://your-mcp-server.example/mcp \
      --transport streamable-http --auth bearer-token --bearer-token "$TOKEN"

The command prints the created server as pretty JSON, unwrapped like
"mcp servers get"; its id is .connectorId (there is no .id). Capture it with
jq -er, which fails on a --dry-run preview where jq -r exits 0 with null: pipe
either register command above to "jq -er .connectorId" and keep the result as

    CONNECTOR_ID=<the .connectorId it prints>

Registering triggers tool discovery automatically; newly discovered tools
land in state MCP_TOOL_STATE_PENDING_REVIEW and are not yet callable.

## 5. Review and approve discovered tools

    c1i mcp tools list --app-id "$APP_ID" --connector-id "$CONNECTOR_ID"

For each tool you want the gateway to proxy:

    c1i mcp tools approve "$TOOL_ID" --app-id "$APP_ID" --connector-id "$CONNECTOR_ID"

Each id prints one compact JSON line (the tool: .id, .state) on stdout, even
for a single id. A tool left in PENDING_REVIEW is never proxied. To explicitly
block one instead of approving it, pass --state disabled to "mcp tools approve".

## 6. Verify

    c1i mcp servers get "$CONNECTOR_ID" --app-id "$APP_ID"
    c1i mcp servers search --app-id "$APP_ID" --tool-state approved

If the upstream MCP server later adds tools, re-run discovery without
re-registering — EXTERNAL servers only; HOSTED returns a 400:

    c1i mcp servers resync-tools "$CONNECTOR_ID" --app-id "$APP_ID"

Next: "c1i docs guide assign-toolset-everyone" groups the approved tools into
a toolset and grants it broadly.
`

// guideAssignToolsetEveryone walks through bundling approved MCP tools into a
// toolset and granting its entitlement to every user. Derived from
// cmd/mcp_toolsets_create.go, cmd/mcp_bindings_create.go,
// cmd/mcp_toolsets_get.go, cmd/users_list.go, cmd/requests_create_grant.go,
// cmd/tasks_approve.go, and cmd/grants_list.go.
const guideAssignToolsetEveryone = `# Assign a toolset to everyone

Group a set of approved MCP tools into a toolset (an admin-curated bundle
bound to a single AppEntitlement) and grant that entitlement to every user in
the tenant. This assumes the server's tools are already APPROVED — see
"c1i docs guide register-mcp-server" first.

NOTE: c1i has no single "grant to everyone" endpoint. This runbook grants the
entitlement to each user individually via the access-request flow; for a
large tenant, drive step 5 from a script over the user IDs from step 4.

NOTE: this toolset/binding mechanism only governs exposure of tools
discovered from a registered connector — it has no effect on C1's own
built-in c1_* tools, whose gateway exposure tracks the caller's underlying
role and permissions instead.

## 1. Create the toolset

    TOOLSET_ID=$(c1i mcp toolsets create --app-id "$APP_ID" --connector-id "$CONNECTOR_ID" --display-name "Everyone toolset" --description "Baseline MCP tools for all users" | jq -er .id)

The toolset prints unwrapped like "mcp toolsets get", so its id is .id; jq -er
fails on a --dry-run preview where jq -r exits 0 with null.

## 2. Bind approved tools to it

Find the approved tools on this server:

    c1i mcp tools search --app-id "$APP_ID" --connector-id "$CONNECTOR_ID" --state approved

Bind one or more tool IDs to the toolset (--tool-id is repeatable, up to 100
per call):

    c1i mcp bindings create --app-id "$APP_ID" --connector-id "$CONNECTOR_ID" \
      --toolset-id "$TOOLSET_ID" --tool-id "$TOOL_ID_1" --tool-id "$TOOL_ID_2"

## 3. Resolve the toolset's entitlement

Each toolset creates exactly one AppEntitlement at sync time:

    c1i mcp toolsets get "$TOOLSET_ID" --app-id "$APP_ID" --connector-id "$CONNECTOR_ID"

Read appEntitlementId from the response:

    ENTITLEMENT_ID=<appEntitlementId from the response>

If it's empty, the toolset hasn't finished syncing yet — retry after a short
delay.

## 4. Enumerate every user to grant

    c1i users list --status enabled --origin all

## 5. Request the entitlement for every user

The entitlement must be requestable by those users. One that is in no access
profile they can see rejects every request below outright with 403 "target
user is not allowed to request that resource", before any task is filed;
matching the entitlement's grantPolicyId to the app's default via "c1i api"
does not fix it. Put it in a published, visible-to-everyone access profile
(the create prints the profile; its id is .id):

    PROFILE_ID=$(c1i access-profiles create --display-name "<name>" --published --visible-to-everyone | jq -er .id)
    c1i access-profiles requestable-entitlements add "$PROFILE_ID" --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID"
    c1i access-profiles requestable-entitlements list "$PROFILE_ID"

The list shows the profile's requestable entitlements (id, app_id,
display_name), not its members: a published, visible-to-everyone profile is
what decides who can request them. Skip this step if the entitlement is
already in a profile your users can see.

For each user ID from step 4:

    c1i requests create grant --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID" \
      --user-id "$USER_ID" --description "baseline MCP toolset access"

This files one grant task per user. If the entitlement's access policy
auto-approves, each task resolves on its own. Otherwise, clear the resulting
tasks:

    c1i tasks list --state open --query "<toolset display name>"
    c1i tasks approve "$TASK_ID"

## 6. Verify

For each user ID from step 4, wait for that user's grant:

    c1i grants list --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID" \
      --user-id "$USER_ID" --wait --wait-min 1

Next, verify the caller-facing result with "c1i docs guide test-mcp-gateway".

`

// guideTestMCPGateway verifies, with c1i, the pieces that must be in place
// before a registered MCP server's tools are served through the gateway to
// entitled callers, then drives an actual call through the gateway itself.
// Derived from cmd/mcp_servers_get.go, cmd/mcp_tools_approve.go,
// cmd/mcp_toolsets_get_by_entitlement.go, cmd/grants_list.go,
// cmd/mcp_gateway.go, cmd/mcp_gateway_list_tools.go, and
// cmd/mcp_gateway_call.go.
const guideTestMCPGateway = `# Test the MCP gateway (end-to-end)

Before a registered MCP server's tools can be invoked through the C1 MCP
gateway, several things must line up. This runbook uses c1i to verify each,
then drives an actual tool call through the gateway itself, so you can
localize a "the tool isn't callable" problem to the right layer.
(See "c1i docs guide register-mcp-server" to get a server registered first.)

## 1. The server exists and is configured

    c1i mcp servers get "$CONNECTOR_ID" --app-id "$APP_ID"

Shows the server and its auth/connection state. For an EXTERNAL server, also
confirm the upstream endpoint answers:

    c1i mcp servers test-connection "$CONNECTOR_ID" --app-id "$APP_ID"

## 2. Its tools are discovered and APPROVED

The gateway only proxies APPROVED tools. Newly discovered tools start in
PENDING_REVIEW:

    c1i mcp tools list --app-id "$APP_ID" --connector-id "$CONNECTOR_ID"
    c1i mcp tools get  "$TOOL_ID" --app-id "$APP_ID" --connector-id "$CONNECTOR_ID"
    c1i mcp tools approve "$TOOL_ID" --app-id "$APP_ID" --connector-id "$CONNECTOR_ID"

Note the tool's protocol name: "tool_name" in a "mcp tools list" row, or
"toolName" in the object "mcp tools get" prints. That is "$TOOL_NAME" in step
4, and it is a different value than the "$TOOL_ID" used above. (Step 4's
"mcp gateway list-tools" prints the authoritative gateway name if in doubt.)

## 3. The caller holds (or can request) the toolset entitlement

For a tool discovered from a registered connector (HOSTED/EXTERNAL/tunneled
MCP server), exposure requires holding the entitlement of a toolset that
binds it. C1's own built-in c1_* tools are different: they front the C1 API
directly, and their exposure through the gateway tracks the caller's
underlying role and permissions, not any MCP toolset grant — granting or
withholding a toolset has no effect on them. (This is about exposure/listing
only; whether execution of a c1_* tool is similarly unconfined has not been
verified.) Resolve the toolset for an entitlement, then check the grant:

    ENTITLEMENT_ID=<id of the toolset entitlement>
    c1i mcp toolsets get-by-entitlement "$ENTITLEMENT_ID" --app-id "$APP_ID"
    c1i grants list --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID"

## 4. Call it through the gateway

With the server registered, the tool approved, and the entitlement granted,
the gateway should now list and serve the tool. List what it exposes to you
(one NDJSON row per tool; --full also prints each tool's input JSON schema):

    c1i mcp gateway list-tools --full

Confirm "$TOOL_NAME" appears, then invoke it. Arguments are a JSON object via
--args (a JSON string, array, or null is rejected as a usage error):

    c1i mcp gateway call "$TOOL_NAME" --args '{"key":"value"}'

A tool result with isError: true (or a malformed isError value other than
null) exits 7; the full result is on stdout, and
when it has a text content block stderr repeats a short summary of the first
one. A JSON-RPC-level failure (the call itself failed, not the tool) is
classified by its code: an unknown tool name or bad params (-32602) exits 2,
since that is caused by what you passed; method-not-found, parse-error and
invalid-request (-32601/-32700/-32600), and an upstream connector error (code
0 — e.g. an unreachable external MCP server) exit 8; a JSON-RPC error carrying
no code at all, or any other code, exits 1.
Failing to reach the gateway at all — a DNS failure or refused connection,
before any JSON-RPC exchange happens — also exits 8.

The gateway endpoint is derived from --url / C1I_URL by default (inserting
"-mcp" into the host); if the gateway lives elsewhere, override it with
--gateway-url, e.g. "c1i mcp gateway list-tools --gateway-url https://acme-mcp.example.com/v1".

## What this proves

When steps 1-4 check out, the server's approved tools are being served to
entitled callers through the gateway, and "mcp gateway call" proves it end to
end — not just that the pieces are theoretically wired up.
`

// guideDelegateEntitlementProvisioning walks through the two-step needed to
// get real delegated provisioning out of an entitlement proxy binding: the
// binding itself (c1.api.app.v1.AppEntitlementsProxy) is a visibility and
// tracking link only and triggers no provisioning by itself, so a second
// call sets provisionerPolicy.delegated on the destination entitlement.
// Field names and the "binding must already exist" precondition were
// verified against the live public OpenAPI spec schemas
// c1.api.app.v1.AppEntitlementsProxy and c1.api.policy.v1.DelegatedProvision
// ("MUST be configured as a proxy binding leading into this entitlement").
// This is a distinct object from the tool<->toolset bindings under "mcp
// bindings" (cmd/mcp_bindings*.go). The proxy binding uses the first-class
// "entitlements proxy-bindings" commands; configuring delegated provisioning
// remains a separate raw API update.
const guideDelegateEntitlementProvisioning = `# Delegate provisioning through a proxy binding

An entitlement proxy binding (entitlement -> entitlement) is a different
object from the tool<->toolset bindings the mcp bindings command family
covers. A proxy binding is a visibility and tracking link only — creating
one does not, by itself, trigger any provisioning. Real delegated
provisioning is a separate second step, below.

## 1. Create the proxy binding

The binding is directional, and which entitlement goes in which path
position matters — get it backwards and the binding points the wrong way.
Use step 2 below to tell them apart: the destination is the entitlement you
will set provisionerPolicy.delegated ON in step 2; the source is the
entitlement named INSIDE that delegated object — the one whose own connector
actually performs the provisioning.

    c1i entitlements proxy-bindings create \
      --source-app-id <SRC_APP_ID> --source-entitlement-id <SRC_ENTITLEMENT_ID> \
      --destination-app-id <DST_APP_ID> --destination-entitlement-id <DST_ENTITLEMENT_ID>

Confirm it was created:

    c1i entitlements proxy-bindings get \
      --source-app-id <SRC_APP_ID> --source-entitlement-id <SRC_ENTITLEMENT_ID> \
      --destination-app-id <DST_APP_ID> --destination-entitlement-id <DST_ENTITLEMENT_ID>

## 2. Turn on delegated provisioning on the destination entitlement

This is the step that actually changes behavior. On the destination
entitlement — the one the binding above leads into — set
provisionerPolicy.delegated, pointing back at the source entitlement:

    c1i entitlements get <DST_ENTITLEMENT_ID> --app-id <DST_APP_ID>

    c1i api --path=/api/v1/apps/<DST_APP_ID>/entitlements/<DST_ENTITLEMENT_ID> --body='{"entitlement":{"provisionerPolicy":{"delegated":{"appId":"<SRC_APP_ID>","entitlementId":"<SRC_ENTITLEMENT_ID>"}}},"updateMask":"provisionerPolicy"}'

C1's schema documents provisionerPolicy.delegated's precondition directly:
the destination entitlement "MUST be configured as a proxy binding leading
into this entitlement" — do step 1 first even though the write API does not
reject the step 2 update if you skip it; whether delegation actually
provisions anything without a real binding behind it is unverified, so
don't rely on that path.

## What this proves

Step 1 alone never grants or provisions anything — it only makes one
entitlement visible and trackable through another. Step 2's
provisionerPolicy.delegated update is the actual provisioning trigger.
`

// guideConfigureNewApp walks through creating a manually-managed app
// container, setting its owners, and creating a custom entitlement for it.
// Derived from cmd/apps_create.go, cmd/apps_set_owners.go,
// cmd/entitlements_create.go, cmd/entitlements_get.go,
// cmd/entitlements_list.go, and cmd/api.go.
const guideConfigureNewApp = `# Configure a new app

Stand up an app container, assign the C1 users who administer it, and give it
at least one entitlement so it is ready to hand off to an access-granting
workflow. Use this for a manually-managed app with no connector (a physical
badge, a shared credential, a home-grown tool) — not for an app that should
sync real accounts/entitlements from a SaaS connector (Salesforce, Okta,
Google Workspace, ...; see "Common failures") or an MCP server (use "c1i
docs guide register-mcp-server" instead, which creates its own entitlement
via toolset sync).

## Prerequisites

- Pointed at the tenant you intend to change, and authenticated. This guide
  creates objects, so confirm the target before you start. "auth whoami"
  reports both the identity and the resolved tenant, the latter machine-
  readably ("auth status" prints the same tenant as text):

      c1i auth whoami --fields tenant
      c1i auth whoami

  A credential scoped at login ("--scoped-role") gets 403 (exit 3) on
  calls its roles don't cover.
- At least one candidate owner already exists as a C1 user (owners are
  existing users, never created here — C1 users come from a connected
  directory, not from this or any other write path):

      c1i users list --status enabled

## Steps

### 1. Create the app

    APP_ID=$(c1i apps create --display-name "Acme Payroll" --description "Manually-managed payroll access" | jq -er .id)

Prints the created app as pretty JSON; its id is .id.

A fresh app already carries one system-builtin entitlement ("Access") and one
default resource type ("Credential") — it is not entirely empty, just empty
of anything specific to what you're about to model.

### 2. Set the app's owners

    OWNER_USER_ID=<id from "c1i users list" above>
    c1i apps set-owners "$APP_ID" --user-id "$OWNER_USER_ID" --wait

"--wait" polls "GET .../ownerids" until the owner set equals the ids you
passed (or times out) and prints "Owners provisioned on app ... after ..." to
stderr; stdout is the API's JSON response, {}. A timeout exits 1 even though
the write was accepted: re-read "apps owners" rather than re-running
"set-owners", which replaces the list.
` + ownerAsyncWaitNote + `
See "Verify" below for why "apps get"'s "appOwners" field is not the way
to check this.

Note "set-owners" REPLACES the list with exactly the ids you pass, and
"apps create" auto-assigns its caller as an owner: passing only "$OWNER_USER_ID"
here removes yourself. Use "apps add-owner <app-id> --user-id <id>" instead to add without
replacing. With entitlement owners, set-owners replaces user owners unless
you repeat --user-id for each one or pass --no-user-owners; use
--owner-entitlement-id for an entitlement owner, and read the entitlement
side with "apps owners <app-id> --entitlements".

### 3. Create a custom entitlement to grant

An entitlement points at an app resource, which lives under an app resource
type, so creating one is three POSTs. "entitlements create" sends all three:

    c1i entitlements create --app-id "$APP_ID" \
      --display-name "Payroll admin" --resource-type-display-name "Payroll role" \
      --slug member --alias payroll_admin --owner-id "$OWNER_USER_ID"
    ENT_ID=<.id from the response>  # capture with jq -er .id

The response echoes the ids of the other two objects in that same payload:

    RT_ID=<.appResourceTypeId from the response>
    RES_ID=<.appResourceId from the response>

Reuse them for the next entitlement rather than minting a duplicate resource
type per entitlement:

    c1i entitlements create --app-id "$APP_ID" --display-name "Payroll viewer" \
      --resource-type-id "$RT_ID"                       # new resource under an existing type
    c1i entitlements create --app-id "$APP_ID" --display-name "Payroll viewer (RO)" \
      --resource-type-id "$RT_ID" --resource-id "$RES_ID"   # entitlement only

--resource-type (the kind of resource type to create, default CUSTOM) is one
of ROLE, GROUP, LICENSE, PROJECT, CATALOG, CUSTOM, VAULT, PROFILE_TYPE,
SESSION_POLICY, CLAW_AGENT. Only CUSTOM can repeat on one app: a second
resource type of any other kind fails with a 500,
  app resource type already exists
which maps to exit 6 even though retrying never helps. Reuse the one that
exists by passing --resource-type-id and drop both --resource-type and
--resource-type-display-name: each describes a type this command would create,
so either alongside the id is refused at exit 2. Reusing a resource with
--resource-id likewise means you drop --resource-display-name.

--owner-id is repeatable and rides along in the create request, so entitlement
owners need no follow-up call -- but the read lags the write the same way app
owners do (one measured create took 116s to show up on
"GET .../entitlements/$ENT_ID/ownerids"), so don't read that as a failure.

The three writes are not atomic and nothing is rolled back: if a later one
fails, the objects the earlier ones created still exist, and the error names
them, the flags that reuse them, and the flags to drop, e.g. "(already
created: re-run with --resource-type-id <id>, dropping
--resource-type-display-name, to reuse instead of duplicating)". Following it
verbatim is what makes the retry succeed: keeping a flag that describes an
object which now already exists is refused. "--dry-run" previews all three
requests.

Omitting --duration-grant defaults the entitlement to standing access
(durationUnset). For time-boxed access pass a whole-number Go or protobuf
duration, e.g. "--duration-grant 8h" or "--duration-grant 3600s"; c1i sends it
in seconds. No sign, no decimals: "1.5h" exits 2; write "1h30m".

## Verify

    c1i entitlements list --app-id "$APP_ID"

Auto-paginates to completion; expect the builtin "Access" row plus your new
entitlement. The entitlement search index is not lagged the way owners are --
three measured creates were listed within a second -- but it isn't
transactional either: a fourth was missing from a list issued immediately
after it. Re-run before concluding the create failed.

    c1i entitlements get "$ENT_ID" --app-id "$APP_ID"

Full object; isManuallyManaged is true.

For owners, don't trust the appOwners field embedded in the app object (from
"c1i apps get <id>") as the source of truth: in testing across every app in
a tenant, it never populated, even long after "apps set-owners --wait" had
already reported success. Check the owner list instead:

    c1i apps owners "$APP_ID"

Expect a row with id "$OWNER_USER_ID" once provisioning lands. NDJSON,
auto-paginated -- pipe to jq to isolate the one row you're looking for.

"--wait" polls a different read of the same owner data (".../ownerids"), so it
confirms that view rather than this one. In testing the two converged in the
same 10s sample of one write -- both empty through 97s, both populated at
108s -- but that is an observation, not a guarantee, so check here if it
matters.

## Common failures

- "apps set-owners" exits 2 with a 400 naming a regex pattern
  (^[a-zA-Z0-9]{27}$) -> the app id or a "--user-id" isn't a real 27-char
  C1 id -> fix the id; retrying as-is won't help.
- "entitlements list --app-id <id>" returns nothing at exit 0 for a
  well-formed but wrong app id -> the search endpoint doesn't validate the
  app exists -> confirm the id with "c1i apps get <id>" (a real 404 there
  exits 4).
- "apps owners <id>" returns nothing at exit 0 for a well-formed but wrong
  app id -> that endpoint answers 200 with an empty list -> confirm with
  "c1i apps get <id>" or "apps add-owner <id> --user-id <uid>", both of which
  exit 4.
- "c1i apps get <id>" on a never-existed app -> 404 -> exit 4; on a deleted
  app it exits 0 with deletedAt set, so check deletedAt, not the exit code.
- Building a SaaS-backed connector (Salesforce, Okta, Google Workspace, ...)
  by hand through "c1i api" instead of following this runbook -> don't:
  connector "create" needs a provider-specific catalogId that has no
  list/discovery endpoint in c1i, and secrets are write-only once set. That
  path is real but heavy and provider-specific enough that it belongs in its
  own runbook, not bolted onto a generic one.

Next: grant the entitlement you just created:

    USER_ID=<id of the user who should receive access>
    c1i requests create grant --app-id "$APP_ID" --entitlement-id "$ENT_ID" --user-id "$USER_ID"

Or see "c1i docs guide delegate-entitlement-provisioning" if access to this
app should flow from another entitlement instead of a direct request.
`

// guidePromoteIdPAppToManaged promotes an app a connector discovered (an
// identity provider's catalog entry) to a managed app. Derived from
// cmd/apps_managed_state*.go and cmd/apps_resource_types.go; every claim was
// observed on a live tenant.
const guidePromoteIdPAppToManaged = `# Promote an identity-provider app to managed

A connector for an identity provider (Okta, for example) discovers that
provider's apps. Each one is "unmanaged" until you promote it, which creates a
managed C1 app for it. Use this to bring a discovered app under C1 management.

WARNING: promoting creates an app, and nothing checks for an existing app of
the same name: promoting two discovered apps with the same name made two apps
with that name. Always run step 4 first. After any failed promote, inspect
(steps 3 and 4) before retrying; do not retry blind.

## Prerequisites

- Pointed at the tenant you intend to change, and authenticated. This guide
  creates an app, so confirm the target first:

      c1i auth whoami --fields tenant

- A connector app for the identity provider, with its discovered apps synced.

## Steps

### 1. Find the connector app and its "app" resource type

    c1i apps list
    CONN_APP_ID=<id of the identity provider's connector app>
    RT_ID=$(c1i apps resource-types list --app-id "$CONN_APP_ID" | jq -er 'select(.display_name=="app") | .id') || { echo "no resource type named app on $CONN_APP_ID"; exit 1; }

On the connector app checked, the discovered apps were the resource type named
"app". "resource-types list" and "managed-state list" exit 0 with no rows for a well-formed
but wrong app id or resource type id, so an empty list can mean either of those.

### 2. Find the discovered app

    c1i apps managed-state list --app-id "$CONN_APP_ID" --resource-type-id "$RT_ID" | jq -c 'select(.state=="unmanaged")'
    RES_ID=<resource_id of the app to promote>

A resource's binding "appId" is the connector app; the managed app is
.state.managed.appId ("managed_app_id" in list rows). Names are not unique: one connector listed several discovered apps with the
same name, so choose by resource_id, not by name.

### 3. Inspect its managed state

    c1i apps managed-state get "$RES_ID" --app-id "$CONN_APP_ID" --resource-type-id "$RT_ID"

An unmanaged app reads state {"unmanaged":{}}. If it reads
{"managed":{"appId":"..."}} it is already managed and that is its app: stop
here and read that app with "apps get <appId>". Promoting it again exits 0 and returns
the same binding and app; it did not create a second one.

### 4. Check for an existing app with the same name

    c1i apps list | jq -c 'select(.display_name|ascii_downcase=="<the discovered app's display_name, lowercased>")'

The match is case-insensitive. Any hit is an app that already carries the name. Decide whether it is the app
you want before promoting; a promote adds another one beside it.

### 5. Preview, then promote

    c1i apps managed-state promote "$RES_ID" --app-id "$CONN_APP_ID" --resource-type-id "$RT_ID" --dry-run
    NEW_APP_ID=$(c1i apps managed-state promote "$RES_ID" --app-id "$CONN_APP_ID" --resource-type-id "$RT_ID" | jq -er .state.managed.appId)

Without --user-id the new app's owners were the connector app's owners. Pass
--user-id (repeatable) to set the new app's owners instead:

    c1i apps managed-state promote "$RES_ID" --app-id "$CONN_APP_ID" --resource-type-id "$RT_ID" --user-id <user-id>

### 6. Verify the new app, its owners, and what it inherited

    c1i apps managed-state get "$RES_ID" --app-id "$CONN_APP_ID" --resource-type-id "$RT_ID"
    c1i apps get "$NEW_APP_ID"
    c1i apps owners "$NEW_APP_ID"

- The binding now reads {"managed":{"appId":"<NEW_APP_ID>"}}.
- "apps get" shows parentAppId equal to the connector app's id. On the app
  checked, grantPolicyId and revokePolicyId equalled the connector app's
  (compare with "apps get" on "$CONN_APP_ID"); entitlements and accounts were
  not checked, so look with "entitlements list --app-id" on "$NEW_APP_ID".
- ` + ownerAsyncNote + `
  "apps owners" reading empty right after the promote is not a failure.

## Undoing a promotion

"apps delete" on "$NEW_APP_ID" deletes the app, and it also soft-deletes the
binding, but not at once. In one run, "managed-state get" right after the
delete still showed the deleted app as managed, a promote then exited 0 and
created another app with the same name, and the binding's deletedAt landed
about 5 seconds after the delete. Do not promote until the binding reads
deletedAt set:

    c1i apps managed-state get "$RES_ID" --app-id "$CONN_APP_ID" --resource-type-id "$RT_ID" | jq .deletedAt

After that the discovered app leaves "managed-state list" and promote exits 4.
The binding later reappeared unmanaged under the same resource_id (after about
8 minutes in one run and about 25 seconds in another, presumably the
connector's sync), and then reads like any other unmanaged binding, so a
promote would create a new app.

## Common failures

- exit 4 on promote: an unknown app, resource type, resource id or user, or a
  binding whose managed app was deleted (until it reappears, which took from
  about 25 seconds to 8 minutes in the runs checked). A --dry-run catches all
  but the last.
- exit 0 and a new app right after "apps delete": the binding's soft-delete had
  not landed yet. Find the extra app with "apps list" and delete it, then see
  "Undoing a promotion".
`

// guideRequestAccess walks the requester side of a grant/revoke access
// request end to end: finding a real app/entitlement/user, previewing with
// --dry-run, filing the request, and verifying the resulting grant.
// Approval mechanics (stepApproverIds, the actions gate, policy.current,
// and the approve/deny asymmetry) are deliberately out of scope — see
// guideInspectAndApproveTask, the single source for those. Derived from
// cmd/requests_create_grant.go, cmd/requests_create_revoke.go,
// cmd/requests_list.go, cmd/grants_list.go, cmd/entitlements_get.go,
// cmd/apps_list.go, and cmd/users_list.go.
const guideRequestAccess = `# Request access

Bind a C1 user to an app entitlement through the request/approve workflow,
confirm who holds it, and take it away again — the only granting path
guaranteed to have a working undo.

Before you request anything: this guide covers access requested through
"requests create grant" / "requests create revoke". C1 also supports binding a
user to a manually managed entitlement directly, bypassing the request
workflow: that is "c1i grants add" (see "c1i grants add --help"). Know how you
would take it back first: the matching direct removal, "c1i grants remove"
(remove-membership), never succeeded in testing. It refused manually managed
entitlements of the custom and group resource types with "entitlement is not
an SSO application sign-in entitlement", though the API describes it as
covering manually managed entitlements (see "c1i grants remove --help"). The
policy-respecting undo is "requests create revoke", whose task waits on a
provisioning step. Don't create
access that way unless you already know how you'd take it back.

## Prerequisites

- Authenticated:

      c1i auth whoami

  A credential scoped at login ("--scoped-role") gets 403 (exit 3) on
  calls its roles don't cover.

- An app and an entitlement that already exist to request against. Find real
  ones — "entitlements create" only makes manually-managed ones, which is not
  what this workflow is for (see "c1i docs guide configure-new-app"):

      c1i apps list
      APP_ID=<id of the target app>
      c1i entitlements list --app-id "$APP_ID"
      ENTITLEMENT_ID=<id of the target entitlement>

  Look at the entitlement before requesting it:

      c1i entitlements get "$ENTITLEMENT_ID" --app-id "$APP_ID"

  This is a weak signal, not a guarantee: a populated grantPolicyId does
  not mean the entitlement is requestable, and an empty one does not mean
  it isn't — real requestability is decided by access-profile membership,
  which this response does not show. "c1i access-profiles
  requestable-entitlements list <access-profile-id>" lists the profile's
  requestable entitlements, not its members. To make one requestable, create
  or update an access profile with --published (and, for a general audience,
  --visible-to-everyone) and add it with "requestable-entitlements add"; see
  "c1i docs guide assign-toolset-everyone" step 5 for a worked example. The
  create call in step 2 below is the actual test.

- The target's C1 user id — the directory-sourced identity being granted
  access, not an app account ("c1i accounts list"), which is how that same
  identity shows up inside one connected app. A grant binds the user:

      c1i users list --email user@example.com
      USER_ID=<id from the result>

## Steps

1. Preview the request before sending it (no task is created). "--user-id"
   defaults to the caller if omitted. "--dry-run" needs credentials either
   way: it looks an explicit "--user-id" up first, and resolves self when the
   flag is omitted:

       c1i requests create grant --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID" --user-id "$USER_ID" --description "<why>" --dry-run

   Confirms the method, path, and body c1i would send.

2. Create the grant request.

       c1i requests create grant --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID" --user-id "$USER_ID" --description "<why>"

   If the user has several accounts in the app, target one with
   "--app-user-id" instead of (or alongside) "--user-id".

   Prints the task as JSON; capture "jq -er .id" as TASK_ID (.state is a
   snapshot from creation, not the outcome; re-read with requests get). Add
   "--wait" to block until the grant appears in "grants list" before the
   command returns (a request that needs approval waits until the timeout; a
   grant the recipient already held does not satisfy the wait).
   A 403 here (target
   user is not allowed to request that resource) means the entitlement
   isn't reachable through any request catalog for this user — a
   catalog/access-profile setting, not something a flag on this request fixes.
   This is common, not exceptional: plenty of real, synced entitlements fail
   this way.

3. Find the task if you didn't capture its id. As the requester (your own
   opens/subjects):

       c1i requests list --state open

4. Resolve the task. See "c1i docs guide inspect-and-approve-task" for who
   can act on it and the approve/deny/comment mechanics — the requester
   can't approve their own task, so if you requested access for yourself,
   someone else (or an auto-approve policy) has to close it.

5. A revoke request is symmetric, and needs the same resolution:

       c1i requests create revoke --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID" --user-id "$USER_ID" --description "<why>"

   Capture the new task id (.id) and resolve it exactly like the grant above.

## Verify

After an approved GRANT, wait for the row to appear rather than polling by
hand:

    c1i grants list --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID" --user-id "$USER_ID" --wait --wait-min 1

After an approved REVOKE, re-read until the set is steady, then check it:

    c1i grants list --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID" --user-id "$USER_ID" --wait

Grants are eventually consistent in both directions: after an approved
grant, expect up to a couple of minutes before the row appears; after an
approved revoke, the same delay before it disappears.

"--wait-min 1" is what makes the grant case trustworthy. An empty result is
stable, so a bare "--wait" settles on zero rows in about 10s and exits 0 --
indistinguishable from "the grant did not happen" when the truth is "not
yet". With "--wait-min 1", exit 0 means the grant is really there and exit 1
means it had not arrived within "--wait-timeout" (default 4m), which is a
timeout, not a denial.

The revoke direction has no such flag, and "--wait" does NOT wait for empty:
it settles on whatever is steady, and a grant that has not been deprovisioned
yet is perfectly steady. So exit 0 still listing the row means "not yet, re-run
in a minute" -- NOT "the revoke failed". Only zero rows is confirmation.
"--wait-min" is a floor, not a ceiling, so leave it off here; it cannot express
"wait until this is gone".

A revoke task still sitting in TASK_STATE_OPEN past that window means it's
waiting on an approver, not that the revoke failed.

## When the task is stuck

- tasks audits <task-id> shows the step/state history (use
  --comments-only for just comments); tasks get shows actions and the
  current step.
- tasks reassign <task-id> --policy-step-id <id> --to-user-id <id> changes
  the approver; tasks restart / tasks reset re-run the current step or the
  whole policy.
- tasks skip-step, tasks escalate, tasks retry-provisioning and
  tasks update-grant-duration cover a stuck step, a failed provision and a
  grant window; each is gated by the task's actions.
- tasks update-request-data <task-id> --data-file <file> submits a form
  step; tasks close ends the task without approving.

Run c1i tasks with no subcommand for the full list and each command's preconditions.

## Common failures

| Symptom | Cause | Fix |
|---|---|---|
| 403 target user is not allowed to request that resource (exit 3) | The entitlement isn't reachable through any request catalog for this user | Make it requestable through a published access profile the user can see (see the prerequisites above), or target an entitlement that already allows requests |
| 409 duplicate ticket found, with a task id in the error details (exit 2) | An open task for this exact app + entitlement + user already exists | Act on that task id ("tasks list --state open") instead of creating another |
| required flag(s) "app-id", "entitlement-id" not set (exit 2) | Both are required on "requests create grant"/"revoke" | Fix the invocation |
| An auth failure resolving the caller's own id when "--user-id" is omitted (exit 3) | Surfaces before the request call itself runs | Re-authenticate rather than retry as-is |
| "grants list" returns nothing right after approval | Eventual consistency | Re-run with "--wait --wait-min 1" so it blocks until the grant lands; a bare "--wait" settles on the empty set in ~10s and exits 0, which reads as a denial |

Approve/deny/comment failures, and everything about stepApproverIds, the
actions gate, and the current policy step, live in
"c1i docs guide inspect-and-approve-task" instead, which is also the next
step for resolving the task you just opened.
`

// guideInspectAndApproveTask is the single source for approver-side task
// mechanics: reading the task's embedded policy (current/next step,
// stepApproverIds, actions), commenting (unlike approve/deny, not gated by
// actions), and the approve/deny step-resolution asymmetry (both resolve the
// current step; a task with none is refused by the server). Derived from
// cmd/tasks_list.go, cmd/requests_get.go, cmd/tasks_comment.go,
// cmd/tasks_approve.go, cmd/tasks_deny.go, and cmd/tasks.go
// (resolvePolicyStepID).
const guideInspectAndApproveTask = `# Inspect and approve a task

Read the policy step governing an open access-request task, confirm you're
actually authorized to act on it, then approve, deny, or comment on it.
This does not cover authoring or editing a policy; see "c1i policies
create|update" ("c1i policies --help").

## Prerequisites

Requires authentication ("c1i auth login"); a credential scoped at login
("--scoped-role") gets 403 (exit 3) on calls its roles don't cover. You need
the task's own id — from a "c1i tasks list" row, a notification, or the
output of "c1i requests create grant"/"revoke".

## Steps

1. Find the task. As an approver — "my work" rather than "my requests":

       c1i tasks list --state open --assigned-to-me
       TASK_ID=<id from the row you're acting on>

   NDJSON; --query matches display name or description.

2. Read the full task view before acting on it. The same endpoint answers
   for any task id, not only ones you created, and it embeds the policy
   currently governing the task — you don't need to look up the
   entitlement or the policy separately:

       c1i requests get "$TASK_ID"

   In the JSON, check:
   - .policy.policy.displayName / .id — which policy is
     driving this task. (An entitlement's own grantPolicyId/revokePolicyId
     can be empty — inherited from the app's default (see
     "c1i apps get <app-id>") — so don't infer the governing policy from
     the entitlement alone; the task view always has the resolved one.)
   - .policy.current.id — the step this task is on right now.
     This is exactly the value tasks approve/deny send as policyStepId.
   - .policy.next — steps still to come. Empty means your
     approval, if it's the last one, closes the task; non-empty means
     another step (often another approver) follows.
   - .stepApproverIds — user ids allowed to act on this step.
   - .actions — what YOU specifically can do on this task
     right now. If TASK_ACTION_TYPE_APPROVE (or _DENY) isn't listed, don't
     call approve/deny — it will be rejected even though you can read the
     task, and even if you're the requester.

3. Not authorized to approve or deny? Comment instead. Unlike approve/deny,
   commenting is not gated by stepApproverIds/actions — it succeeds for any
   authenticated caller regardless of step:

       c1i tasks comment "$TASK_ID" --comment "note for the approver"

4. Approve or deny:

       c1i tasks approve "$TASK_ID" --comment "reviewed, looks correct"

   Or:

       c1i tasks deny "$TASK_ID" --comment "not needed"

   Both print the task (.id, with .state as it was before the action, so
   re-read the task before acting on it). Both resolve
   --policy-step-id to the current step automatically (step
   2's policy.current.id), reporting "Resolved policy step: <id>" on stderr
   — pass it explicitly only if that lookup fails or
   you deliberately want a non-current step. A task with no current step (for
   a moment right after creation) is refused by the server for both actions
   (exit 2), so retry once the task shows a step.

## Verify

    c1i requests get "$TASK_ID"

Check .state, not outcome, for whether anything is still
pending. outcome is omitted while it sits at *_OUTCOME_UNSPECIFIED; the
NDJSON views ("tasks list", "requests list") drop the key entirely in that
case rather than print the sentinel. Its absence there means "no result
yet" — but its presence does NOT mean "closed": a task can be
TASK_STATE_OPEN and already carry a real, non-UNSPECIFIED outcome (e.g. a
provisioning failure) while still waiting on a later step. state reaching
TASK_STATE_CLOSED is the only reliable end signal; use it, not the
presence of outcome, to decide whether a task is still pending.

If policy.next was non-empty in step 2, expect state to still read open
with a new policy.current after your action — the chain isn't done until
every step in it clears, not just the one you touched. Grant/revoke
provisioning can also lag briefly after approval, so poll rather than
checking once immediately.

## Common failures

- action not permitted on tasks approve/tasks deny — the exit code
  follows the API's status for the refusal, which is not recorded here; the
  authenticated identity isn't on the task's current policy step,
  confirmed ahead of time by actions in step 2 omitting
  TASK_ACTION_TYPE_APPROVE/_DENY.
- task ... has no current policy step to target; re-read it with "c1i
  tasks get ..." (exit 2) — the task has no current step yet, so
  --policy-step-id cannot supply one. This affects approve and deny alike;
  deny can also fail with "already approved" in the same window. Retry once a
  step appears, and note a step that is no longer current is rejected too.
- failed to fetch task to determine current policy step: ... (exit 4 for an
  unknown task id) — every task action that resolves a step reads the task
  first, deny and restart included, so a bad id fails before any action is
  sent.
- this approval needs step-up authentication (exit 1) — the policy step
  requires step-up. The message prints the task URL and a retry command.
  Complete the step-up at that URL; C1 may already apply the approval when you
  return. If the task is still open, re-read it with "c1i tasks get <task-id>", then
  retry with "tasks approve <canonical-task-id> --policy-step-id <step>
  --step-up-transaction-id <step_up_txn>" using the transaction id from the
  page URL. A legacy numeric id also works on this retry (c1i canonicalizes
  it); the 27-character API task id is the safe form.
- Entitlement-level grantPolicyId/revokePolicyId reading empty is normal,
  not a bug — it means the entitlement inherits the app's default policy.
  Read the task's embedded policy.policy, not the entitlement, to see
  what's actually governing a given task.
`

// guideDecommissionMCPServer walks through retiring an MCP server without
// surprising the people who hold access through it. Derived from
// cmd/mcp_servers_get.go, cmd/mcp_tools_list.go, cmd/mcp_toolsets_list.go,
// cmd/mcp_bindings_list.go, cmd/grants_list.go, cmd/requests_create_revoke.go,
// and cmd/mcp_servers_delete.go.
const guideDecommissionMCPServer = `# Decommission an MCP server

Retire a registered MCP server and see exactly what disappears with it.
DELETING THE SERVER IS A CASCADE: it is not just the connector that goes.

## 1. Inventory what depends on the server

    c1i mcp servers get "$CONNECTOR_ID" --app-id "$APP_ID"
    c1i mcp tools list --app-id "$APP_ID" --connector-id "$CONNECTOR_ID"
    c1i mcp toolsets list --app-id "$APP_ID" --connector-id "$CONNECTOR_ID"

Every toolset row carries app_entitlement_id (its toolset entitlement), and so
does each tool's row once discovery has assigned one — the tool has its
entitlement while still PENDING_REVIEW, and in one run every row's id appeared
within about 90 seconds of discovery. The list includes the toolsets C1 creates
for each server itself (for example "All approved tools - <server>"), not only
yours. For each toolset, see which tools
it bundles:

    c1i mcp bindings list --app-id "$APP_ID" --connector-id "$CONNECTOR_ID" --toolset-id "$TOOLSET_ID"

Then see who holds access: run this for every entitlement id from the tool and
toolset lists.

    c1i grants list --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID"

Each row is one grant (one user holding one entitlement). Record
identity_user_id from each row: it is the C1 user id that --user-id takes in
step 3 (app_user_id is the app account, not the C1 user). After the
delete the grants are gone and this is the only list of who lost access.

## 2. Know what the delete does

WARNING: "mcp servers delete" soft-deletes the server's tools, its toolsets
(the ones C1 maintains included) and the entitlement behind each of them, and
the grants those entitlements carried disappear with them. Everyone whose
access came through the server loses it. An existing grant does not block the
delete, and c1i has no undelete.

## 3. Tell people, or revoke deliberately

Letting the delete cascade is the quick path and removes every grant at once.
To give people notice, or to leave an audit trail per user, revoke first
through the approval workflow (see "c1i docs guide request-access"):

    c1i requests create revoke --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID" \
      --user-id "$USER_ID" --description "MCP server being retired"

This files one task per user and entitlement; its id is .id. The grant stays
until that task's policy and provisioning steps finish: re-read the task with
"c1i requests get <task-id>" and then "c1i grants list" (grants lag; re-read
before concluding). Observed on an auto-approving entitlement: the task read
TASK_STATE_OPEN at creation and TASK_STATE_CLOSED within seconds, and the grant
was gone from "grants list" by then. A policy that needs an approver keeps the
task open and the grant in place until someone acts ("c1i docs guide
inspect-and-approve-task"). Run "grants list" again before step 4 to confirm
what is still held.

## 4. Delete the server

    c1i mcp servers delete "$CONNECTOR_ID" --app-id "$APP_ID"

Prints {}; exit 0 means the delete was accepted.

## 5. Verify it is gone

    c1i mcp servers list --app-id "$APP_ID"
    c1i mcp toolsets list --app-id "$APP_ID" --connector-id "$CONNECTOR_ID"
    c1i grants list --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID"

The server itself stops answering at once ("mcp servers get" exits 4), but the
cascade is asynchronous and slower than "a few seconds": in one run the
connector stayed in "mcp servers list" for about 40 seconds and its tools stayed
listed (no deletedAt; PENDING_REVIEW in the run checked) for one to two minutes. Re-read until
every signal below holds before concluding anything. Once it has landed:

- "mcp toolsets list" and "mcp tools list" return nothing for the connector;
  "mcp toolsets get" and "mcp tools get" by id still answer, with deletedAt set.
- "entitlements get" on a tool or toolset entitlement still answers, with
  deletedAt set; "entitlements list" no longer shows it.
- "grants list --entitlement-id" and "grants list --user-id" show none of the
  grants those entitlements carried.
- The app and its own entitlements are untouched; delete the app too if it
  existed only for this server ("c1i apps delete <app-id>").
`

// guideRunAccessReview walks a campaign and its reusable template from
// policy and ownership through scope, entitlements, reports and (soft) delete.
// Derived from cmd/access_reviews*.go.
const guideRunAccessReview = `# Run an access review

Plan a certification campaign: pick the policy and reviewers, define what is
in scope, then read or export the result. The API calls the object an
"access_review"; c1i calls the family "access-reviews".

## 1. Pick the review policy and owners

    c1i policies list --limit 100 | jq 'select(.policy_type == "POLICY_TYPE_CERTIFY")'
    c1i users list --email reviewer@example.com

Use a certify policy id (unknown exits 4, a non-certify policy 2) and at least
one owner user id. A template or campaign made without scope starts empty.

    POLICY_ID=<id of the certify policy from the list above>
    OWNER_ID=<id of the owner user from the users list above>
    APP_ID=<id of the app to review>
    ENTITLEMENT_ID=<id of the entitlement to review>

## 2. (Optional) Create a reusable template

There is no route that lists templates; keep the id create prints.

    TEMPLATE_ID=$(c1i access-reviews templates create --display-name "Quarterly access review" --policy-id "$POLICY_ID" --owner-id "$OWNER_ID" | jq -er .id)

Give it a scope and its entitlement selection. Both files are the request body;
the positional template id owns its own key.

    jq -n --arg appId "$APP_ID" --arg entitlementId "$ENTITLEMENT_ID" \
      '{scope:{specificResources:{}},entitlements:[{appId:$appId,appEntitlementId:$entitlementId}]}' > template-scope.json
    c1i access-reviews templates scope set "$TEMPLATE_ID" --body-file template-scope.json
    c1i access-reviews templates scope get "$TEMPLATE_ID"

## 3. Create the campaign

Campaign create takes the complete request body. At least one ownerIds entry
and a 27-character policyId are required; scopeV2.specificResources makes it
entitlement-scoped.

    jq -n --arg ownerId "$OWNER_ID" --arg policyId "$POLICY_ID" \
      '{displayName:"Q4 access review",ownerIds:[$ownerId],policyId:$policyId,scopeV2:{specificResources:{}}}' > campaign.json
    CAMPAIGN_ID=$(c1i access-reviews create --body-file campaign.json | jq -er .id)

Add or remove specific entitlements. add sets specificResources on a campaign
with no scope yet; each id is looked up first (unknown 4, deleted 2).

    c1i access-reviews entitlements add "$CAMPAIGN_ID" --app-id "$APP_ID" --entitlement-id "$ENTITLEMENT_ID"
    c1i access-reviews scope get "$CAMPAIGN_ID"

The scope set commands replace the whole selection; use entitlements
add/remove for an incremental change. The response list from scope set is only
what that call added; read the real selection with scope get.

## 4. Track and export

    c1i access-reviews list --limit 20
    c1i access-reviews get "$CAMPAIGN_ID"
    c1i access-reviews reports generate "$CAMPAIGN_ID" --format csv
    c1i access-reviews reports list "$CAMPAIGN_ID"

Generation is asynchronous: the response only confirms the request. Poll
reports list for the state and its time-limited downloadUrl.

## 5. Clean up

Campaigns start and complete on the server's schedule; c1i has no start or
close command. When you no longer need it:

    c1i access-reviews delete "$CAMPAIGN_ID"
    c1i access-reviews get "$CAMPAIGN_ID"

delete is soft: list drops it and get still returns it with state
ACCESS_REVIEW_STATE_DELETED. The API says delete also removes the campaign's
dependent objects.

## Notes

- Prepared campaigns cannot change scope or policy.
- Every referenced entitlement or resource type is looked up first; unknown
  exits 4, soft-deleted 2, before anything is sent, --dry-run included.
- A --body-file must not set the id key the positional owns
  (accessReviewId/access_review_id for campaigns,
  accessReviewTemplateId/access_review_template_id for templates).
`

// guideConnectorSyncDiagnostics orders the five diagnostics commands around a
// failing connector sync. Derived from cmd/connectors_sync_diag.go and
// cmd/connectors_sync.go.
const guideConnectorSyncDiagnostics = `# Diagnose a connector sync

Find the connector, read what it is doing, then compare runs or act. Every
command takes the connector id positionally and the owning app as --app-id.

## 1. Find the connector

    c1i connectors debuggable

Rows carry appId, connectorId, displayName, syncStatus and lastCompletedAt.
Copy CONNECTOR_ID and APP_ID from one row. An empty list means you may diagnose
none of this tenant's connectors.

## 2. Current state

    c1i connectors sync-status "$CONNECTOR_ID" --app-id "$APP_ID"

Shows status, the current step, live object counts, the last error and whether
syncing is paused (syncDisabledReason).

## 3. Recent runs and the failure trend

    c1i connectors sync-history "$CONNECTOR_ID" --app-id "$APP_ID" --runs 20

Newest first, with .streak (failedRuns, finishedRuns, failureRatio, first
failure after the last success). A run's lifecycleId is what sync-compare
takes. Counts are int64 values printed as JSON strings.

    c1i connectors sync-errors "$CONNECTOR_ID" --app-id "$APP_ID" --top-k 10

Distinct redacted error messages with errorClass, count, firstSeenAt and
lastSeenAt. Counts come from a bounded scan, not an exhaustive log.

## 4. What changed around it

    c1i connectors sync-changes "$CONNECTOR_ID" --app-id "$APP_ID" --since 2026-01-01T00:00:00Z

Configuration, release and deployment changes (field names only, never
values), oldest first, capped to the most recent 100 events. .truncatedSources
names an incomplete source.

## 5. Compare two runs

    c1i connectors sync-compare "$CONNECTOR_ID" --app-id "$APP_ID" --left "$BEFORE_LIFECYCLE_ID" --right "$AFTER_LIFECYCLE_ID"

perType shows resource/entitlement/grant before, after and delta per type;
typesAdded, typesRemoved and largeDecrease (a type whose count fell at least
30 percent) call out the big moves. Counts only, no records.

## 6. Act, then verify

    c1i connectors sync "$CONNECTOR_ID" --app-id "$APP_ID"
    c1i connectors pause "$CONNECTOR_ID" --app-id "$APP_ID"
    c1i connectors resume "$CONNECTOR_ID" --app-id "$APP_ID"
    c1i connectors schedule "$CONNECTOR_ID" --app-id "$APP_ID" --cron "0 */6 * * *"

sync queues a run; exit 0 means accepted, not finished. On a paused connector
sync can be accepted but queue nothing: resume first. schedule --clear removes
the schedule. Re-read with sync-status and sync-history --runs 5.

## Notes

- A negative --runs or --top-k exits 2; a value over the documented max is
  clamped (50 runs, 20 errors).
- --since is RFC 3339; a future timestamp is a 400 (exit 2).
- A malformed id is a 400 (exit 2); a well-formed unknown id exits 4.
`

// guideConfigureCrossAppAccess walks the XAA objects from tenant setting
// through resource server, scopes, access profile and client mapping.
// Derived from cmd/xaa*.go and cmd/settings_cross_app_access.go.
const guideConfigureCrossAppAccess = `# Configure cross-app access (XAA)

Expose one app's scopes to another app's clients: enable the tenant setting,
register a resource server, approve the scopes it discovers, group them into an
access profile, then map a client to it. The object family is "xaa"; every
object is scoped under --app-id except client-audience mappings, which are
scoped by --resource-server-id.

    APP_ID=<id of the app that owns the resource server>

## 1. Check the tenant switch

    c1i settings cross-app-access show
    c1i settings cross-app-access update --enabled

Use --enabled=false to turn it off. Read it back with show.

## 2. Register the resource server

    RS_ID=$(c1i xaa resource-servers create --app-id "$APP_ID" --audience https://api.example.com --display-name "Example API" --signing-algorithm es256 | jq -er .id)

--audience must be https, is normalized and is unique per tenant. Optional:
--description, --resource-uri (repeatable), --max-grant-lifetime,
--require-proof-of-possession, --disabled. A modifyClaimsHook function is set
only through --body-file.

## 3. Discover and approve scopes

    c1i xaa resource-servers resync-scopes "$RS_ID" --app-id "$APP_ID"
    c1i xaa resource-servers get "$RS_ID" --app-id "$APP_ID"
    c1i xaa scopes list --app-id "$APP_ID" --limit 100
    SCOPE_ID=<id of the scope to approve>

resync-scopes starts discovery; its outcome is scopeDiscoveryStatus on the
resource server. New scopes start pending-review. Approve them:

    c1i xaa scopes update "$SCOPE_ID" --app-id "$APP_ID" --state enabled

--state disabled blocks a scope; --state removed is refused (use delete).
The scope value and resource server are immutable.

## 4. Group scopes into an access profile

    PROFILE_ID=$(c1i xaa access-profiles create --app-id "$APP_ID" --resource-server-id "$RS_ID" --display-name "Orders read-only" | jq -er .id)
    c1i xaa access-profiles add-scopes "$PROFILE_ID" --app-id "$APP_ID" --scope-id "$SCOPE_ID"
    c1i xaa access-profiles get "$PROFILE_ID" --app-id "$APP_ID"

add-scopes takes repeatable --scope-id; every scope must belong to the same
resource server (else exit 2). A repeated id is sent once.

## 5. Map a client audience

    c1i xaa client-audience-mappings create --resource-server-id "$RS_ID" --client-key https://client.example.com/metadata.json --audience-client-id orders-agent

The client key is immutable and unique per resource server; a deleted mapping
cannot be recreated. Find the server first with list/get under --app-id:
mapping create searches tenant-wide and exits 4 when the server is missing.

    c1i xaa client-audience-mappings list --resource-server-id "$RS_ID"
    c1i xaa client-audience-mappings get https://client.example.com/metadata.json --resource-server-id "$RS_ID"

## Notes

- Lookups before a create, --dry-run included: resource-servers, scopes and
  access-profiles create read --app-id (unknown exits 4, soft-deleted 2);
  scopes and access-profiles create also read --resource-server-id (unknown 4,
  soft-deleted 2); a resource server's claims-hook function and commit are
  looked up (unknown 4). Mapping create takes no --app-id: it searches for
  --resource-server-id tenant-wide, and an unknown or deleted server exits 4.
- Updates read the object to fill server-validated fields; --state removed is
  refused on create and update.
- Deletes are soft and cascade from a resource server to its scopes, profiles
  and their backing entitlements.
`

// guideConfigureWorkloadFederation walks an external JWT issuer through a
// service-principal trust and a test token. Derived from
// cmd/workload_federation.go and cmd/service_principals_trusts.go.
const guideConfigureWorkloadFederation = `# Configure workload federation

Let an external workload (CI, a cloud role, a SPIFFE workload) exchange its JWT
for C1 access: register its issuer, write a CEL trust on a service principal,
then test the token before relying on it.

## 1. Register the provider

    PROVIDER_ID=$(c1i workload-federation providers create --well-known-provider github-actions --issuer-url https://token.actions.githubusercontent.com --display-name "GitHub Actions" | jq -er .id)

Kinds: custom, github-actions, gitlab-ci, hcp-terraform, aws-iam-outbound,
spiffe. Only spiffe takes --bundle-endpoint-url (its JWKS, required there).
The issuer must be reachable by OIDC discovery, match a named kind, and be
unique per tenant (409, exit 2). Kind and issuer are fixed after creation.

    c1i workload-federation providers list
    c1i workload-federation providers get "$PROVIDER_ID"

## 2. Write and test the CEL condition

    c1i workload-federation test-cel --expression 'claims.sub == "repo:acme/infra:ref:refs/heads/main"' --claims-file claims.json

claims.json is a JSON object of sample claims (or a JWT). The answer prints
matched/error/expression; exit 0 matched, 1 false, 2 evaluation error. Use the
same expression as the trust condition.

## 3. Create the service principal and trust

    SP_ID=$(c1i service-principals create --display-name "ci-deployer" | jq -er .id)
    TRUST_ID=$(c1i service-principals trusts create "$SP_ID" --provider-id "$PROVIDER_ID" --display-name "main branch" --condition 'claims.sub == "repo:acme/infra:ref:refs/heads/main"' | jq -er .clientId)

Optional: --scoped-role (repeatable, each looked up first), --allow-cidr
(repeatable), --passthrough-claim (repeatable), --description. The API compiles
the condition; an invalid one exits 2. A new trust is enabled. <sp-id> may be
the service principal id; <trust-id> may be the client id or its part before
"@".

## 4. Test a real token

    c1i service-principals trusts test-token "$TRUST_ID" --service-principal-id "$SP_ID" --subject-token-file token.txt

Prints a per-step report (jwtDecode, issuerMatch, signatureValidation, ...)
and overallResult; exit 0 when it passes, 1 naming failed steps when not.
--source-ip overrides the caller's address for the --allow-cidr check.

## 5. Operate it

    c1i service-principals trusts list "$SP_ID"
    c1i service-principals trusts get "$TRUST_ID" --service-principal-id "$SP_ID"
    c1i service-principals trusts update "$TRUST_ID" --service-principal-id "$SP_ID" --disabled

trusts update takes the trust id positionally and the service principal as
--service-principal-id; a --body-file must not name a different clientId.
providers delete is refused while a trust references the provider.

## Notes

- The provider's token exchange and trust are separate objects; rotating the
  issuer means a new provider and trusts, because the issuer is immutable.
- test-cel and test-token change nothing.
`

// guideSummaries makes the no-argument guide listing useful for discovering
// the right workflow without loading every runbook.
var guideSummaries = map[string]string{
	"register-mcp-server":               "Register a hosted or external MCP server and approve its tools",
	"assign-toolset-everyone":           "Bind approved tools into a toolset and request it for every user",
	"test-mcp-gateway":                  "Trace a registered tool from configuration through a live gateway call",
	"delegate-entitlement-provisioning": "Configure a proxy binding and delegated provisioning",
	"configure-new-app":                 "Create a manually managed app, ownership, and a custom entitlement",
	"request-access":                    "Request, verify, and revoke access through the approval workflow",
	"inspect-and-approve-task":          "Inspect a task's current policy step and resolve it safely",
	"decommission-mcp-server":           "Inventory, warn about, and delete an MCP server and the access it carries",
	"promote-idp-app-to-managed":        "Promote an app an identity provider's connector discovered to a managed app",
	"run-access-review":                 "Create a campaign or template, set its scope, and export the result",
	"diagnose-connector-sync":           "Read sync status, history and errors, then compare runs and act",
	"configure-cross-app-access":        "Register an XAA resource server, approve scopes, and map a client",
	"configure-workload-federation":     "Register an external issuer, trust its JWT, and test the token",
}

// docsGuides maps a guide name to its embedded content. Keep names stable —
// they're part of the CLI's public surface (an agent may hardcode
// "c1i docs guide register-mcp-server" in its own tooling).
var docsGuides = map[string]string{
	"register-mcp-server":               guideRegisterMCPServer,
	"assign-toolset-everyone":           guideAssignToolsetEveryone,
	"test-mcp-gateway":                  guideTestMCPGateway,
	"delegate-entitlement-provisioning": guideDelegateEntitlementProvisioning,
	"configure-new-app":                 guideConfigureNewApp,
	"request-access":                    guideRequestAccess,
	"inspect-and-approve-task":          guideInspectAndApproveTask,
	"decommission-mcp-server":           guideDecommissionMCPServer,
	"promote-idp-app-to-managed":        guidePromoteIdPAppToManaged,
	"run-access-review":                 guideRunAccessReview,
	"diagnose-connector-sync":           guideConnectorSyncDiagnostics,
	"configure-cross-app-access":        guideConfigureCrossAppAccess,
	"configure-workload-federation":     guideConfigureWorkloadFederation,
}

// guideNames returns the available guide names, sorted for stable output.
func guideNames() []string {
	names := make([]string, 0, len(docsGuides))
	for n := range docsGuides {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func completeGuideNames(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	names := guideNames()
	completions := make([]string, 0, len(names))
	for _, name := range names {
		if strings.HasPrefix(name, toComplete) {
			completions = append(completions, name+"\t"+guideSummaries[name])
		}
	}
	return completions, cobra.ShellCompDirectiveNoFileComp
}

var docsGuideCmd = &cobra.Command{
	Use:   "guide [name]",
	Short: "Print an embedded, task-oriented runbook (no auth required)",
	Long: `Print an embedded, task-oriented runbook — a numbered sequence of actual
c1i commands for a common end-to-end workflow.
Run with no argument to list the available guide names and their purposes.
These are static content embedded in the c1i binary (no network call), unlike
"docs search" / "docs page" which hit the C1 documentation site.

Examples:
  c1i docs guide
  c1i docs guide register-mcp-server`,
	Args:              cobra.MaximumNArgs(1),
	ValidArgsFunction: completeGuideNames,
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Available guides:"); err != nil {
				return wrapOutputErr(err)
			}
			for _, name := range guideNames() {
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  %-34s %s\n", name, guideSummaries[name]); err != nil {
					return wrapOutputErr(err)
				}
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "\nRun \"c1i docs guide <name>\" to print one."); err != nil {
				return wrapOutputErr(err)
			}
			return nil
		}

		name := args[0]
		content, ok := docsGuides[name]
		if !ok {
			return &usageError{fmt.Errorf("unknown guide %q; available guides: %s", name, strings.Join(guideNames(), ", "))}
		}

		_, err := fmt.Fprint(cmd.OutOrStdout(), content)
		return wrapOutputErr(err)
	},
}

func init() {
	docsCmd.AddCommand(docsGuideCmd)
}
