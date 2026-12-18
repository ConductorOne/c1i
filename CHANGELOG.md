# Changelog

All notable changes to c1i are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project aims
to follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Released binaries show an update notice after successful terminal commands
  when a newer stable release is available, with release notes and the right
  upgrade command for the install method, at most once per 24 hours (concurrent
  processes may duplicate it). The anonymous background check never waits at
  command completion, and an aborted or failed check is retried after one hour.
  `CI`, `C1I_NO_UPDATE_NOTIFIER`, or `NO_UPDATE_NOTIFIER` disables both the
  check and the notice when set.

### Changed

- `c1i upgrade` verifies either the older cosign manifest bundle or a new
  Sigstore v0.3 message-signature bundle, without downloading detached signature
  and certificate files. The release-workflow identity checks remain unchanged.
  A verified transparency-log integrated time or a trusted timestamp-authority
  timestamp establishes signing time; inclusion proof alone does not.
- Trust-root download responses now use the same HTTP exit codes as release
  downloads: `404` exits `4`, `429` exits `5`, and `5xx` exits `6` (previously
  all trust-root failures exited `8`). Other trust-root failures still exit `8`.
  Download failures advise retrying; invalid signed metadata does not.
- This is the first version that can update itself after release signing moves
  to cosign v3. Update now: run `c1i upgrade` for standalone installs, or use
  Homebrew, `go install`, or the container-image command for your install method.
  After signing changes, an older copy exits `8` with
  `release "<version>" carries incomplete signature material` when detached
  files are no longer listed, or `rekor bundle signature does not match manifest
  signature` when they are still listed. Download the current platform build
  from https://dist.conductorone.com/ConductorOne/c1i and replace the binary,
  or use the method in the README's Installation section. Updating now avoids
  this manual reinstall.

### Fixed

- On Unix, read-only commands now exit 0 without reporting an error instead of
  dying with 141 (SIGPIPE) when a downstream reader (`head`, `jq`, a pager)
  closes stdout early. A command that changes state (any mutation, `auth
  login`, `auth rotate`, `auth logout`, `upgrade`, `mcp gateway call`) exits 1
  instead, and `mcp gateway call` reports `applied: "unknown"` under
  `--error-format json`. A preview sends nothing, so a mutation's or
  `upgrade`'s `--dry-run`, and `upgrade --check`, exit 0. `api` decides by
  request: a method other than GET, except a POST to a read-only route such as
  a search, exits 1 with `applied: true` under `--error-format json` once sent.
  A tool that reported `isError` still exits 7. On Windows a closed pipe still
  exits 1.
- `api` with a write method (any method but GET, except a POST to a read-only
  route) reports `applied: true` under `--error-format json` when a failure
  follows a sent request: a full disk, a closed pipe, or, with `--paginate`, a
  later page's error. A failed stdout write reads
  `<METHOD> <path> succeeded but writing its response failed`, as on a
  mutation.
- `auth login` and `auth rotate` stop before polling when the device-flow
  prompt cannot be written, so no credential is created that the user never
  saw a code for (exit 1). A write that fails after the new credential is
  stored still goes on to replace the previous personal client, then exits
  non-zero (1 unless the replacement itself failed) with `applied: true`
  under `--error-format json`; previously login ignored
  most of these failures and exited 0.
- `auth logout` after removing or revoking the credential, and `upgrade` after
  replacing the binary, report a failed write with `applied: true` under
  `--error-format json`.

## [0.13.0] - 2026-12-08

### Upgrading from 0.12.0

- Browser `auth login` credentials expire after 30 days by default. Re-run
  `auth login` periodically, or pass `--no-expiry` for an offline install.
- `auth logout`, `auth login`, and `auth rotate` revoke the personal client
  c1i created **and recorded** at login. A credential stored by c1i 0.12.0 or
  earlier has no recorded metadata, so c1i cannot revoke it: it is left active
  with a warning. Delete it under personal clients in C1.ai, or log in again
  and remove the old client.
- Revocation stops new token mints. An access token minted before the revoke
  is rejected on its next request once C1's session credential cache
  refreshes - typically within about a minute. It does not stay valid for the
  token's full lifetime; a host that copied the credential can use it only for
  that short window.
- `auth logout` can now exit non-zero. It exits `1` when nothing is stored and
  the OS keyring is unavailable (0.12.0 exited `0`). A failed revoke keeps the
  credential and exits with that error's mapped code: commonly `3`/`4`/`6`,
  `5` when rate limited, or `1` for a transport failure. Teardown scripts that
  run `auth logout` under `set -e` must tolerate this.
- `auth status` mints a fresh bearer for its identity check instead of using
  the token cache, so a status check can write one `client_credentials` audit
  event. An unavailable keyring is a recovery, not a refusal: login and rotate
  verify the new credential (one audit event) before storing it in the file
  store. A keyring that fails only as the new credential is stored is refused
  rather than shadowed. A genuinely unreadable stored credential (a
  permission-denied store) still stops rotate before it creates a replacement.
- `tasks approve` on a step that requires step-up exits `1` instead of `2`;
  scripts that branch on exit `2` must update. The message prints the task URL;
  after completing the step-up, retry with `--policy-step-id` and
  `--step-up-transaction-id`.
- `auth token` now rejects an explicit `--fields` with exit `2` instead of
  ignoring it and printing the token; `C1I_FIELDS` alone is unaffected because
  a raw token is never projected. See Fixed.
- `api --path` with a control character exits `2` before any request (0.12.0
  reported a generic exit-`1` error). See Fixed.
- `automations create` refuses an enabled automation with no steps locally
  (exit `2`); the API answered `500`, which exited `6`. See Fixed.
- `automations executions list` prints `duration: null` for a non-terminal
  execution instead of a negative duration from some server builds. See Fixed.

### Added
- `docs schema <component-name>` prints a `components/schemas` object from the
  public OpenAPI spec, accepting the bare name, `components/schemas/...`, or
  `#/components/schemas/...` and preferring a unique dot-suffix, then a unique
  `x-speakeasy-name-override`. It expands local `$refs` where
  the resolver reaches them; repeated refs may remain pointers. It closes the
  gap where a POST request body names a component schema by `$ref`; for example,
  `docs schema AutomationStep`.
- `automations execute --body-file` sends the full ExecuteAutomation request,
  dropping an id equal to the positional; a context goes under
  `{"context":{"context":{...}}}`. The automation id comes from the positional,
  so a body id must be absent or equal it; a plain
  context object passed to `--body-file` exits `2` with a pointer to
  `--context-file`. The two flags are mutually exclusive.
- `automations executions list` now accepts `--automation-id` as an alias for
  `--template-id`. Both flags filter by the automation's ID (the API field is
  `automation_template_id`). Supplying both with the same value is accepted;
  supplying different values exits `2`.
- `access-profiles bundle-automation create|set` now accept the API's `cel`
  conditions object in the `--body-file` body:
  `{"cel":{"expression":"<CEL>"}}`. `cel` and `entitlements` are mutually
  exclusive alternatives for the required conditions; exactly one is required.
  A bare-string `cel`, an empty `expression`, or both fields together exits `2`.
  The tenant must have the bundle-automation CEL feature enabled.
- `access-profiles create` and `access-profiles update` accept `--type
  birthright|catalog|hybrid` (also `role` as an alias for `birthright`),
  mapping to the `type` field on the `RequestCatalog` API object. The flag is
  omitted when not supplied: a create then uses the server default (Hybrid),
  while an update leaves the stored type unchanged. `unspecified` is
  create-only. Update accepts the named types (or their full enum names),
  refuses `UNSPECIFIED` and `PROFILE`, and passes any other
  `REQUEST_CATALOG_TYPE_*` value through. The tenant must have access profile
  types enabled; the server returns a 400 if the feature is off.
  Birthright (Role) profiles do not support entitlement requests or profile
  membership requests: c1i rejects a true `--published` and a true
  `--request-bundle` combined with `--type birthright` client-side (exit 2),
  quoting the server's own error message. A true `--request-bundle` also
  requires a hybrid profile; the server refuses it on catalog profiles.
  Enrollment and unenrollment behavior flags are accepted on Birthright.
  Changing a published profile to `--type birthright` returns `400 "turn off
  requests before changing the profile type to Birthright"`. A profile with
  profile membership requests enabled (`requestBundle`) must have
  `--request-bundle=false` applied in a separate update first.
- `docs endpoint <path> --method get|post|put|patch|delete` (case-insensitive)
  scopes the printed schema to one HTTP method instead of every method the
  path defines, keeping path-level parameters and metadata. An unknown value is
  a usage error listing the accepted methods; a supported method the path
  doesn't define is a usage error listing the methods it does define. Default
  behavior (every method) is unchanged when `--method` is omitted.
- `findings routing-rules|transformation-rules create --insert-at N` puts the
  new rule at priority/evaluation_order N, shifting the contiguous run of
  existing rules at N, N+1, ... down one first (highest order first, so none
  collide mid-move) instead of 400ing on `create`'s own collision. A gap below
  999 stops the shift, so rules after the gap stay put. Duplicate orders in the
  shifted run are refused before any move. `--insert-at` overrides any
  `priority`/`evaluationOrder` already in `--body-file`; a failure part-way
  through names exactly which rules already shifted (nothing is rolled
  back). It reads the rule list first (authenticated, even with `--dry-run`);
  a list that returns another page exits `6`, and a rule at 999 blocks the
  insert only when the shifting run reaches it. N is 1-999, the server's order range.
- `findings list`, `findings audits list`, and `findings shadow-mcp-occurrences
  list` are aliases for their `search` commands (same flags and endpoint); the
  aliases are hidden from their parents' command lists (they appear under
  `Aliases:` in each command's own `--help`), and each `search` remains canonical.
- `decoys list|get|search|create|update|rotate|delete` manages decoy
  credentials (honeytokens): `create` takes exactly one selector
  (`--user-client-credential-user-id`, `--access-token-subject-user-id`,
  `--connector-client`, or `--workload-fed-provider-id` with
  `--workload-fed-condition`) or a complete `--body-file`. `create` and
  `rotate` are the only place the vended secret appears, under `.material`,
  exactly once; it cannot be read again (a workload-federation decoy has no
  rotatable secret and cannot be rotated). `create` requires `--display-name`
  in flag form; a `--body-file` body is sent verbatim (the server validates
  `displayName`); the workload-federation arm also requires
  `--workload-fed-service-principal-user-id`. Without `--display-name`,
  `update` first reads the decoy to resend its stored display name; that read
  runs under `--dry-run` too and needs decoy read access. `update`'s
  `--annotation key=value` follows the server's per-key PATCH semantics
  (overwrite, leave unchanged, or delete with `key=`); `delete` is soft — the
  decoy leaves `list`/`search` and a repeat delete exits 0, while `get` still
  returns it with no `deletedAt` field (`disabled` keeps its pre-delete value)
  and `update`/`rotate` still succeed on it; the API's delete also disables the
  paired credential, but that state is not exposed. Every delete reads the
  decoy first (even `--dry-run`), so it needs decoy read access. A
  workload-federation decoy cannot be deleted: the API would answer 404, but
  c1i refuses before sending (exit 2). `search`
  filters by `--query`, `--kind`, `--status`, and `--has-been-used`.
- `c1i auth rotate` replaces the stored credential and revokes the previous
  personal client.
- `c1i auth login --expires` / `--no-expiry`; browser-login credentials expire
  after 30 days by default instead of never.
- Browser `c1i auth login` and `c1i auth rotate` print the issued credential's
  expiry, or explicitly say that it does not expire, after storing it.
- `c1i auth status` reports the credential class (personal client or supplied
  credentials) and its expiry.
- `C1I_REFUSE_FILE_CREDENTIAL=1` fails instead of storing a user credential in
  the 0600 file fallback.

### Changed

- Token-mint errors now include the OAuth error code in the message (for
  example, `token request failed with status 400 (invalid_client)`); scripts
  matching the old text must update.
- `c1i tasks approve` on a policy step that requires step-up now exits `1` with
  the task URL instead of a bare `400` usage error (C1's refusal carries an
  ErrorInfo with domain `stepup`, reason `step_up_required`), and
  `--step-up-transaction-id` with `--policy-step-id` retries through
  approve-with-step-up. The task page may already have applied the approval
  on load, so check `c1i tasks get <id>` before retrying.
- `c1i auth logout` revokes the personal client c1i created and recorded, not just the local
  copy. A failed revoke removes nothing and exits with the API error's code
  (for example `3` or `6`), so a rerun can still revoke it; an expired or
  deleted credential (its token request answers 400 `invalid_client` or 401,
  or a call answers 401) is removed as already invalid, with a note. A
  personal client the credential cannot find (404) is kept and logout exits
  `4`. Logout does not revoke the client `C1I_CLIENT_ID` names.
- A browser `c1i auth login` over a personal client c1i created revokes that
  client once the new credential is stored, instead of leaving it active.
  `--keep-previous` keeps it, as does a `C1I_CLIENT_ID` naming it; a failed
  revoke warns with the old client id and the login still succeeds. A client
  the approving user cannot find (404) is reported as possibly still active,
  not as revoked.
- `c1i auth rotate` exits `1` when the approving user cannot find the previous
  client (404: deleted, or a different user approved), since it may still be
  active; a client already revoked (`deletedAt`) is noted and exits `0`. It
  does not revoke the client `C1I_CLIENT_ID` names.
- Login and rotate recover from an OS keyring that is already unavailable when
  the command starts: the new credential is stored in the 0600 file store and
  the recorded previous client is revoked by id. Metadata records the file backend, so the new credential remains in
  use when the keyring recovers; the old keyring entry stays until it is
  reachable. `auth logout` refuses to claim success while a residual keyring
  copy cannot be cleared. A host with no keyring at all stores to the file as
  before. A permission-denied store still fails rotate rather than skipping its
  revoke. A corrupt file is removed with a warning, and rotate then proceeds
  without revoking the client it could not read.
- Logout, login and rotate treat `C1I_CLIENT_ID` as the credential in use only
  when `C1I_CLIENT_SECRET` is set too.
- `c1i mcp gateway` re-mints its bearer once when the gateway answers 401, so a
  long session survives the API token's TTL.

### Fixed

- `auth login`/`auth rotate` warn when a metadata-less credential may be in an
  unreachable keyring instead of claiming that nothing was stored; `auth status`
  reports the class and expiry of the credential it actually used.
- `automations execute --body-file` drops an equal body-level automation id
  instead of sending a field the execute request does not define.
- `findings ... create --insert-at` refuses duplicate rule orders before moving
  anything, rather than failing part-way with two rules on one order.
- `automations executions list` reports `duration: null` for a non-terminal
  execution, matching `completed_at`. Some server builds return a negative
  duration for a PENDING row; c1i no longer prints it.
- `automations create` refuses an enabled creation with no steps locally with
  exit `2` instead of sending it for the API's `500 "steps cannot be nil"`.
  Its help now documents the required `stepName`, the one-step-kind rule, and
  protobuf duration strings.
- `api --path` rejects a control character as a usage error (exit `2`) before
  any request, instead of reaching the URL parser and surfacing as a generic
  API error (exit `1`).
- `auth token` rejects an explicit `--fields`: the default output is a raw
  token, not a JSON object to project.
- Access-profile help now names the wire values behind
  `catalog`/`birthright`/`hybrid`, warns that `visible-to-everyone` blocks
  visibility additions but may still accept requestable additions, and no
  longer claims a blank `--display-name` can be sent. `auth status` and
  `auth logout` help now state their text-only/no-op and keyring-unavailable
  behavior.
- A failed credential store leaves the previous credential and its metadata
  intact, instead of dropping the metadata (file store) or half of the
  id/secret pair (OS keyring).
- An unparseable or incomplete credential file under an older key name no
  longer blocks `auth logout` and `auth rotate`; it is removed with a warning.
- `mcp gateway call` now puts a short summary of the tool's first non-empty
  text content block on stderr for either exit-7 case (`isError: true` or a
  malformed non-null `isError`), so a script that captures stderr separately
  sees the cause instead of only "see the result printed above". The summary
  is best-effort redacted with the same rules as other c1i error output and
  capped at 200 runes plus an ellipsis; the full result is still printed to
  stdout. `mcp gateway --help` and `mcp gateway call --help` now document exit
  `7`, and `docs agents`, the guide and README mention the stderr summary.
- `access-profiles requestable-entitlements add` now translates three known
  entitlement-type/profile-type 400s into actionable c1i-terminology messages
  instead of passing through opaque API text: C1 app automation-managed
  entitlements, Role membership entitlements, and Catalog/Hybrid membership
  entitlements. Unknown and non-400 responses pass through unchanged.
- `findings routing-rules|transformation-rules create`'s collision 400
  ("order N is already used by another rule") now points at the new
  `--insert-at` instead of leaving the caller to free the order by hand.

## [0.12.0] - 2026-11-20

### Upgrading from 0.11.0

Exit codes:

- **An unknown app on `apps set-owners` or `mcp servers register` exits `4`,
  not `0`; a deleted app on those and on `apps update` and `apps
  add-owner|remove-owner` exits `2`; a malformed `apps update` id exits `2`,
  not `4`; an app read that answers `200` without an app exits `6`.** Their
  `--dry-run` now reads the app, so it needs credentials. See Fixed.
- **A typed `get` answered `200` without the object it reads exits `6` and
  prints nothing**; it printed `{}`, the empty envelope or a null id at exit
  `0`. Only a malformed server answer is affected. See Changed.
- **`--fields` on `mcp gateway call` and `findings settings show` exits `2`**
  (it was ignored). `docs endpoint --fields` now projects the schema (it was
  ignored), and a spec that matches nothing exits `2`. See Fixed.
- **`policies create|update --body-file` with a snake_case key that breaks a
  policy guard, or a checked field in both spellings, exits `2`**; it used to
  be sent. See Fixed.

Output and error text:

- **`--dry-run` previews show email-shaped values unmasked and mask an
  scp-form git remote's user.** See Fixed.
- **Text-mode stderr and `auth login`'s device code and URL escape control
  characters** from the server (`\x1b`, `\u202e`); `\n` and `\t` are kept. See
  Security.
- **`apps resource-types list` rows gain `app_id`**, and **`accounts list`
  rows gain `profile`** (its JSON object, or `null`). Either one adds a key to
  NDJSON output. **The owner verbs' missing-flag message names
  `--owner-entitlement-id`** (still exit `2`). See Changed.

### Security

- `auth login` prints the device-flow user code and verification URL from the
  server with control characters escaped, as stderr already does.
- Text-mode stderr (errors, notices, `--wait` progress, the `--debug`
  trace) prints control characters and invalid UTF-8 bytes from
  server-supplied text as visible escapes (`\x1b`, `\u202e`) instead of
  sending them to the terminal, so an API error body or MCP message cannot
  rewrite the screen or title. `\n` and `\t` are kept; `--error-format json`
  output is unchanged.

### Added
- `connectors sync --wait [--wait-timeout 15m]` polls the connector (the same
  read as `connectors get`) until a sync started after the command ran
  reaches a terminal status, comparing `.status.completedAt` against a
  baseline read before the request so a sync already DONE cannot end the wait
  early. On success it prints the connector's whole `.status` object in place
  of the API's empty `{}`; a 200 without `connectorView.connector` exits `6`
  rather than waiting, while a connector that has never synced reports
  `SYNC_STATUS_UNSPECIFIED` with null timestamps (or omits `.status`) and is
  waited on either way. `SYNC_STATUS_ERROR`, a terminal
  `.status.lastError`, or the timeout exits `1` with `applied: true`; the
  sync was still queued. A status that never advances
  `.status.completedAt` (an unconfigured connector stays `SYNC_STATUS_DONE`
  with null timestamps; a refused sync stays `RUNNING`) is reported at the
  timeout, not as a sync error: it cannot be told from a sync that has not
  started yet. `.status.errorKind` is not checked: it reads
  `"ERROR_KIND_UNSPECIFIED"`, its enum's zero value, on a clean DONE too, not
  `""`. Without `--wait`, behavior is unchanged.
- `entitlements account-provisioning show|set <entitlement-id> --app-id`
  manages `provisionerPolicy.connector.account`. `show` (not `get`: the
  policy has no id of its own) prints `.provisionerPolicy` alone. `set
  --connector-id --field key=CEL... (--save-to-vault-id... | --do-not-save)
  [--test]` always sends the whole policy with
  `updateMask=provisionerPolicy`: a request that sends that mask without the
  policy object still answers `200` and wipes it, so this command cannot
  send that empty body. `--connector-id` is checked first, `--dry-run`
  included (unknown exits `4`, deleted `2`); `--test` evaluates every
  `--field` with `policies test-provision` first and aborts on the first one
  the server rejects, naming it.
- `bridges list|get|create|update|delete|services` and `bridges credentials
  list|create|revoke` manage tunnel bridges and their client credentials.
- `apps routing-rules list|get|create|update|delete|reorder --app-id` manage an app's
  entitlement routing rules, and `apps usage-controls get <app-id>` shows its
  usage controls. `create` makes a disabled rule unless `--enabled` is given;
  `--priority` is an insertion slot. `reorder --rule-id` (repeatable) takes
  every active rule once, in order. `update` reads the rule and sends every
  field with only the given flags changed, since the API replaces the whole
  rule. `usage-controls get` exits `4` for an unknown app, which the endpoint
  answers `200`; it and `create`, `update` and `reorder` exit `2` for a
  deleted app. Usage-controls `update` is not a command.
- `connectors sync-history|sync-errors|sync-changes|sync-compare <connector-id>
  --app-id` and `connectors debuggable`: connector sync diagnostics.
  `sync-history` prints recent runs and the failure streak (`--runs`, max 50),
  `sync-errors` the most frequent redacted errors (`--top-k`, max 20),
  `sync-changes` a metadata-only change timeline (`--since`), and
  `sync-compare --left --right` count deltas between two runs; `debuggable`
  lists, as NDJSON, the connectors you may diagnose. A negative `--runs` or
  `--top-k` exits `2`; a larger one is clamped. `sync-changes` and
  `sync-compare` retry a `5xx` like other read-only POSTs. The draft-test form
  of `sync-compare` (`--body-file`) was not exercised live.
- `hooks list|get|create|update|delete` for tool-call interception hooks (the
  `hooks` service). Flags build a function hook; a built-in pattern or JSON patch
  hook goes through `--body-file`. `update --clear-filter` removes the CEL
  filter. `create` and `update` look up `--function-id` and
  `--function-commit-id` first, `--dry-run` included: an unknown one exits `4`
  (the server stores an unknown commit at exit `0`) and a soft-deleted
  function `2`. `--priority`, and an `update --body-file` priority the mask
  names, must be `0`-`1000` (exit `2`). `webhooks search`, `users
  profile-types`, `users set-delegation` and `policies test-provision` cover
  four more operations. `hooks search` and `reports create` are not commands:
  the first is the same as `list` (the API returns UNIMPLEMENTED for a query or
  refs), the second needs a rendered reporting surface.
- `workload-federation providers list|get|create|update|delete` (alias `wf`)
  and `workload-federation test-cel` for workload federation issuers, and
  `service-principals trusts list|search|get|create|update|delete|test-token`
  for the per-principal trusts that let an external workload's JWT act as the
  principal. `<trust-id>` takes the client id or its part before `@`.
  `trusts create` looks up the service principal and each `--scoped-role`
  first, and `trusts update` each `--scoped-role`: the API stores a trust for
  either unknown id, so an unknown one now exits `4` unsent (body-file role
  ids too, in either spelling). A `trusts update --body-file` whose mask names
  a list the body omits exits `2` unsent: the API would clear it, and an empty
  `scopedRoleIds` widens the trust; send `[]` to clear. A body `clientId` that
  differs from the positional exits `2`. `test-cel` exits
  `0` on a match, `1` on no match and `2` on an evaluation error;
  `test-token` exits `1`, naming the failed steps, when the trust would reject
  the token.
- `xaa resource-servers list|search|get|create|update|delete|history|resync-scopes`,
  `xaa scopes list|get|create|update|delete|history` and `xaa access-profiles
  list|get|for-entitlement|create|update|delete|history` manage cross-app access
  objects under `--app-id`. Creates look up `--app-id` and
  `--resource-server-id` first, since the server stores an object under an
  unknown app or an unknown or deleted resource server: unknown exits `4`,
  deleted `2`. Updates read the object to fill the fields the server validates
  on every update; the mask still decides what changes. A resource server's
  `modifyClaimsHook` function and commit are looked up first (unknown exits
  `4`). `scopes update --state removed` exits `2`.
- `xaa access-profiles scopes|add-scopes|remove-scopes <access-profile-id>`
  list and change the scopes bound to a cross-app access profile, and `xaa
  client-audience-mappings list|search|get|create|update|delete|history`
  manage a resource server's client audience mappings under
  `--resource-server-id`, keyed by client key. Each `--scope-id` is looked up
  first (unknown exits `4`; deleted exits `2` on add), since the server answers
  an unknown scope with 400 on add and a silent success on remove. Mapping
  `create` searches the tenant's resource servers first, since the server
  stores a mapping under an unknown one: not found exits `4`, and so does a
  deleted server or one created about a second earlier.
- `access-reviews templates get|create|update|delete <template-id>` and the
  template scope commands `scope get|set|set-excluded|set-by-resource-type`,
  `entitlements add|remove` and `excluded-entitlements add|remove`, shaped like
  the campaign ones. No API route lists templates: the id comes from `create`
  or a campaign's `accessReviewTemplateId`. `create` takes `--display-name`,
  `--policy-id` and repeatable `--owner-id` (plus `--description`,
  `--review-instructions`, `--scope-type`), or `--body-file`; owner and policy
  ids are looked up first, so an unknown one exits `4`; a policy that is not a
  certify policy exits `2`. The server alone stores either without complaint.
  `update` reads the template to fill the `displayName` and `policyId` the
  server demands on every update when the request leaves one unset; the mask
  still decides what changes, and a masked `displayName` or `policyId` the
  `--body-file` omits exits `2`. In the run checked, `delete` exited `0` but the template stayed readable
  with `deletedAt` null.
- `attributes types|list|search|get|create|delete` for tenant attribute values
  (Compliance Framework, Risk Level), distinct from `attribute-types` and
  `attribute-mappings`. `--type` takes a name or id and is looked up first, so
  an unknown type exits `4` (the server returns an empty list for `list` and
  `search` and creates the value anyway on `create`). `delete` is soft.
- `export exporters list|search|get|create|update|delete|events` manage
  continuous system-log exporters. `update` reads the exporter and sends its
  datasource back with only your flags masked; `events` reads the exporter
  first so an unknown id exits `4`, and retries a `5xx` like other read-only
  POSTs. `create` reports the API's 400 `datasource not found` as exit `4`.
  `delete` is soft (`get` still returns the exporter, `list` omits it), and a
  repeat delete exits `0`. `search` omits a name filter because the API's
  `displayName` search was observed to ignore the name.
- `reports list|get|update|delete|run|program|provenance` for saved reports
  (`provenance <run-id> --report-id`). There is no create or `--wait`; `run`
  returns when the run starts. A run's `artifactUrl` may be a signed URL (not
  observed), so a failed response write says it was not delivered. Checked
  live only on unknown-id paths: the tenant used had no reports.
- Entitlement owners on `apps`, `entitlements` and `apps resources`:
  `add-owner|remove-owner --owner-entitlement-id <id>
  [--owner-entitlement-app-id <id>]`, `owners --entitlements`, and
  `set-owners --owner-entitlement-id ...`, which replaces user and entitlement
  owners together and so needs `--user-id` for each user owner to keep or
  `--no-user-owners`. They use the v2 owner routes under the role `primary`.
- `tasks escalate|retry-provisioning <task-id>` (current policy step resolved
  like `approve`) and `tasks update-request-data <task-id> --data-file`, which
  the API describes as submitting the request form of a task at a form step.
  Only `escalate` was seen to succeed; the server refused the others with
  `action not permitted` (exit `2`) on the tasks tried, and rejects data that
  does not fit the form with a schema error.
- `tasks audits <task-id>` streams a task's audit trail as raw NDJSON events
  (`--comments-only`, `--exclude-comments`, `--newest-first`). The task is read
  first: the audit endpoint answers an unknown task with an empty list, so c1i
  exits `4`; that read also lets a numeric task id work. A `5xx` on this read
  is retried like other list reads.
- `requests create action` and `requests create resource-action` (`--action-id`,
  `--form-values-file`; `action` also `--description`, `--group-only`). No API
  route lists these actions; an unknown id exits `4` (`action not found`).
- `mcp resources` and `mcp prompts`: `list`, `search` (`--query`, repeatable
  `--state`, `--kind static|template` for resources, `--include-grant-status`
  to add `entitlement_active` and `grant_count`), `get`, `history`, and
  `approve <id>... [--state approved|disabled|pending]`, which works like `mcp
  tools approve`. State is the only field either API can change, so neither has
  an `update`. `mcp resources list` returns removed resources too; `search`
  shows them only with `--state removed`. A tenant without the prompts feature
  answers a well-formed prompts request with 403 `feature not enabled` (exit 3).
- `settings` reads and updates tenant-wide singletons: `ai-governance
  show|update|history|tenant-defaults`, `session show|update|test-source-ip`,
  `sso show|update|history`, `cross-app-access show|update|history`, `contacts
  show|update`, `request show|update`, `domains list|set`, `notifications
  org|user show|update` and `aws-external-id show`. Masked updates take field
  flags (mask derived) or `--body-file` with `--update-mask`; `domains set`
  replaces the whole domain set, and a `newDomains` element that is not a
  non-blank string exits `2`; `session test-source-ip` exits 0 for either
  answer. `findings settings edge show|update` covers the Edge finding
  categories. `--fields` on the raw `findings settings edge show` and
  `ai-governance tenant-defaults` exits `2`.
- `entitlements grants <entitlement-id>` lists an entitlement's grants with the
  C1 user, `discovered_at` and `expires_at`. `grants accounts` shows which of a
  user's accounts hold an entitlement. `grants remove` wraps remove-membership;
  the API describes it as covering manually managed entitlements, but in
  testing it refused manually managed custom and group entitlements and was
  never seen to succeed. `grants update-duration --deprovision-at` / `grants
  remove-duration` set or clear when an existing grant is revoked.
- `entitlements automation get|create|update|delete` and `entitlements
  automation exclusions list|add|remove` manage an entitlement's membership
  automation (C1 app entitlements only). A condition is `--cel`, `--refs-file`
  or `--none`; unknown entitlement references and exclusion user ids exit `4`
  before sending, and a soft-deleted entitlement `2`.
- `apps resource-types get|create|update|delete|search` and `apps resources
  list|get|create|update|delete|search`, for an app's resource types and
  resources, plus `apps resources owners|add-owner|remove-owner|set-owners`
  for a resource's owners. The resource's own id is positional; `--app-id` and
  `--resource-type-id` are its parent scope. `resources create` looks up the
  resource type (unknown: exit 4, deleted: exit 2) and each `--owner-id`
  first, and its `--body-file` refuses `appId`/`app_id` and
  `appResourceTypeId`/`app_resource_type_id`, which the flags own;
  `resources set-owners` looks up the resource, since the API stores
  owners for an unknown one at `200`. `resources update` and the resource
  owner write verbs read the app first (unknown `4`, deleted `2`).
- `apps search` filters applications server-side (`POST /api/v1/search/apps`)
  by `--query` (full-text on name and description, not a substring match),
  `--display-name` (case-insensitive ILIKE pattern), repeatable
  `--app-id` / `--exclude-app-id` / `--policy-id`, and `--only-directories`.
  Rows match `apps list`; `apps list` help now points to it for filtering.
- `docs map [--json] [-o <file>]` prints the command tree this binary accepts,
  generated from the live Cobra tree. The default output is an indented
  outline, headed by the version and family/command/leaf counts, with each
  command's one-line description; `--json` adds full paths and aliases for
  scripts and docs verification. It needs no credentials or network.
- `docs guide` gains `run-access-review`, `diagnose-connector-sync`,
  `configure-cross-app-access` and `configure-workload-federation`.
- `automations create` (common fields as flags, or the full request through
  `--body-file`), `automations execute [--context-file] [--wait]`,
  `automations circuit-breaker clear|resolve-paused [--decision] [--reason]`,
  `automations cancel-pending [--reason]`, and `automations executions
  get|terminate <execution-id>`. `execute --wait` polls the execution and exits
  `1` (`applied: true`) if it ends in ERROR or TERMINATE, is paused by the
  circuit breaker, or times out. The circuit-breaker and cancel-pending verbs
  print the API's `bulkActionId`; the work is asynchronous and c1i cannot read
  a bulk action.
- `access-reviews delete <campaign-id>` soft-deletes a campaign: it leaves
  `list`, and `get` returns it with `state` `ACCESS_REVIEW_STATE_DELETED`.
- `access-reviews scope get|set|set-excluded|set-by-resource-type`,
  `access-reviews entitlements add|remove` and `access-reviews
  excluded-entitlements add|remove` read and edit a campaign's scope,
  entitlement selection and exclusions. Each referenced entitlement or resource
  type is looked up first, so an unknown one exits `4` and a soft-deleted one
  `2` before the send, `--dry-run` included. A `scope set*` body
  `accessReviewId` (a template's `accessReviewTemplateId`), in either
  spelling, that differs from the positional exits `2`. Most of these API
  routes are marked draft in the spec.
- `connectors get|create|update|delete|sync|sync-status|pause|resume|schedule`
  and `connectors credentials get|rotate|revoke`. `create` makes a connector
  with an empty config; it reads `--app-id` first (unknown exits `4`, deleted
  `2`; the server stored a connector anyway), and its `--body-file` refuses
  `appId`/`app_id`. `update` takes the Connector object via `--body-file` with
  `--update-mask` (e.g. `config`). `delete` refuses a connector that backs an
  MCP server (exit 2): use `mcp servers delete`, which also removes its
  toolsets. `credentials get` refuses a credential whose `appId` or
  `connectorId` differs from its flags (exit `4`): the server resolves the id
  globally.
- `functions create`, `update`, `delete`, `invoke` and `invocations list|get`.
  `create` and `update --file` upload local files under their base names
  (unpublished; publish with `update --publish-commit <commit-id>`); two files
  with the same base name, or a path with a control character, exit `2`.
  `--input` and `--input-file` take the handler's JSON object input. `update
  --body-file --update-mask displayName` without `displayName` in the object
  exits `2`. `invoke --wait` polls the invocation and exits `1` if it ends
  `ERROR` or `CANCELLED`. `invocations list` reads newest first.
- `accounts get <app-user-id> --app-id <id>`: there is no GET-by-id route for
  app users, so it runs the same `search/app_users` `accounts list` does,
  filtered to the one id, and prints the app user unwrapped, `profile`
  included. Zero matches (or a result whose id doesn't match the one asked
  for) exits `4`; more than one row for the same id exits `6`.

### Changed

- **Every typed `get` refuses a `200` that lacks its object** (missing,
  `null`, `{}`, not an object, or with a `null` or empty id): it exits `6`
  with nothing on stdout instead of printing `{}` or a null id at exit `0`,
  as a list page whose rows lack their id already does. Singleton reads
  (`settings * show`, `role-mining config show`, `mcp classifiers policy
  show`), the `latest` reads, `connectors sync-status` and an app's unset
  `usage-controls` still print what the server sent.
- **Task actions that look up the current policy step** (`approve`, `deny`,
  `reassign`, `restart`, `skip-step`, `escalate`, `retry-provisioning`) send
  the task id that lookup returns, so the numeric id `tasks get` accepts works
  for them too.
- **Docs: an exit-0 `--dry-run` preview does not prove that an id exists.**
  Commands with a documented pre-read still check it; README and `docs agents`
  state the rule.
- **`apps resource-types list` rows gain `app_id`**, matching the new search
  rows.
- **`accounts list` rows gain `profile`** (its real JSON object, or `null`
  when absent), so `--fields profile.<key>` reaches a specific attribute
  without a round trip through `accounts get`.
- **`--resource-type` on `entitlements create` and `apps resource-types create`
  lists `SESSION_POLICY` and `CLAW_AGENT`** in help and completion, as the API
  spec now does.
- **The owner verbs' missing-flag message names `--owner-entitlement-id`.**
  `--user-id` keeps its behavior; with neither flag, `add-owner` and
  `remove-owner` say "one of --user-id or --owner-entitlement-id is required",
  and `set-owners` "at least one --user-id or --owner-entitlement-id is
  required".
- **Help and guide corrections from live testing.** `policies validate-cel`
  shows the `--` a condition starting with `-` needs. The existing guides now
  give the `mcp tools get` key for a tool's protocol name (`toolName`), the
  exit of a `set-owners --wait` timeout, and entitlement owners.

### Fixed

- `automations create|update` refuses a step using `evaluateExpressions` or
  `createRevokeTasks` in `automationSteps`/`draftAutomationSteps` (either
  spelling, `--steps-file` or `--body-file`), naming the step index and, for
  `createRevokeTasks`, its replacement `createRevokeTasksV2`. Exit `2` before
  any request is sent, `--dry-run` included; the server now 400s both ("the
  evaluate expressions step is no longer supported"; "CreateRevokeTasks step
  is deprecated and no longer allowed. It is replaced by CreateRevokeTasksV2").
- `apps update`, `apps set-owners`, `apps add-owner|remove-owner` and `mcp
  servers register` read the app first, `--dry-run` included: an unknown app
  exits `4`, a soft-deleted one `2`, a `200` without an app `6`. `apps update`
  refuses a malformed id as a usage error (the API 404s the update path); `apps
  set-owners` and `mcp servers register` no longer exit `0` on an unknown app.
  Every pre-send lookup of an app, entitlement, resource type, role, service
  principal, function or commit reads the object it asked for: it is deleted
  only when its own `deletedAt` is set (`null` and `""` are live), and a
  response without it exits `6`.
- `docs endpoint --fields` now projects the returned schema like `docs
  endpoints`, instead of silently ignoring the flag.
- `--fields` on `mcp gateway call` and `findings settings show` is a usage
  error: they print a raw API/MCP object that was never projected, so the flag
  used to be silently ignored.
- `--dry-run` previews no longer mask an email-shaped value (a display name);
  URL-shaped strings are still masked. They now mask the user of an scp-form
  git remote in any field (`ghp_x@github.com:repo.git` prints
  `[redacted]@github.com:repo.git`), with or without a `/` in the path; the
  `git` user and a plain email stay as sent.
- Every check c1i makes on a `--*-file` JSON object reads a field in either
  spelling the API accepts (`policyId` or `policy_id`), nested fields included.
  A snake_case key used to skip the check and send the request, as in the
  policy guards of `policies create|update` (an empty or missing baseline step,
  an unspecified type, approver fallback and agent rules, rule outcomes).
  Valid snake_case bodies that c1i refused with exit `2` are now sent, and
  fills no longer add a second spelling of a field the file sets (`mcp servers
  update-credentials`, `api --paginate`). A file that sets a field c1i checks
  in both spellings exits `2` before anything is sent; the API refuses any
  field sent in both with 400 "duplicate field". Only those two spellings name
  a field: the API refuses `PageSize` or `PAGE_SIZE` as an unknown field, and
  c1i does not read them as one.

## [0.11.0] - 2026-11-17

### Upgrading from 0.10.1

Exit codes:

- **`tasks skip-step` refuses a current provision step** (exit `2`, nothing
  sent). Skipping one abandons provisioning and can strand or close the task;
  name the step with `--policy-step-id` only if you intend that.

- **A `.` or `..` id exits `2` before anything is sent, on every id
  argument.** Every flag ending `-id`, `-ids`, `-uid` or `-uids` (new: `export
  events --since-event-uid`) and every positional documented `<…-id>` is
  refused, reads and writes alike, `--dry-run` included, before credentials are
  loaded. A read with no credentials used to exit `3` for such an id.
- **An unknown referenced id exits `4`, not `2`.** These commands already
  looked the id up before sending and exited `2` on a miss; they now exit `4`
  (nothing sent, `--dry-run` included): `apps set-owners` (its `--user-id`;
  an unknown *app* id is not pre-checked), `entitlements set-owners`,
  `entitlements create --owner-id`, `tasks reassign --to-user-id`, and the
  `--grant-policy-id`, `--revoke-policy-id`, `--certify-policy-id` and
  `--emergency-grant-policy-id` checks on `apps create|update` and
  `entitlements create|update`. A policy that exists but is deleted or of the
  wrong type is still `2`.
- **Newly pre-checked user ids:** `accounts set-owner`, `apps add-owner`,
  `entitlements add-owner`, `requests create grant|revoke` (an explicit
  `--user-id`) and `mcp servers register --user-id`. Previously an unknown user
  reached the server and the result was the server's (`apps`/`entitlements
  add-owner`: 404, exit `4`); now it exits `4` before sending, and `--dry-run`
  (which used to exit `0`) refuses it the same way. Each now needs user read,
  previews included (else exit `3`). A user's status is not checked, only that
  the id resolves; a lookup answered 200 with a non-JSON body exits `6`.
  `remove-owner` never pre-checks: the server decides, so a preview can pass an
  id the real run 404s. Only flag values are checked; ids inside a
  `--body-file`/`--*-file`, or sent via `api`, go as-is.
- **A token-endpoint outage no longer reads as bad credentials.** A persistent
  `429` or `5xx` from the token service now exits 5 or 6 (was 3), and a failure
  to reach it is no longer exit 3. Only a `400`/`401`/`403` there exits 3: a
  `404` there now exits 4 (was 3), a `408` exits 1 (was 3), and a `200` that is
  not a token exits 6. A script that treated exit 3 as "re-authenticate" should
  retry on 5 and 6.
- **`--dry-run` runs the same pre-send reads a real run does** (checking that a
  user or policy id exists, or looking up a policy's type): an unknown id exits
  `4` under `--dry-run` too, and such a preview needs credentials that can read
  it. A preview with no such id still needs none, except a command that
  resolves the caller: `requests create grant|revoke` without `--user-id` or
  `--app-user-id` reads your own id, so its preview needs credentials too.

Output shape:

- **A list row's string field that is absent in the API response is `null`,
  not `""`,** on every list and search row c1i builds, so `jq
  'select(.field)'` no longer matches every row. Use `select(.field != null)`
  or `.field // empty`; a script that compared a field to `""` should test for
  `null`. This covers, among others, `findings` `task_id`, `ticket_id` and
  `assignee_identity_user_id`; `role-mining` `error_message` (it was `""` on
  every successful run); `mcp classifiers` `grant_policy_id` and `description`;
  and the `description`, `display_name`, `email`, `department`, `job_title` and
  timestamp fields of `users`, `accounts`, `apps`, `tasks`, `requests`,
  `entitlements`, `functions`, `mcp` and `service-principals` rows, plus `docs
  search` `title`/`path`/`content`, `docs endpoints` `summary`/`operation_id`,
  and `mcp gateway list-tools` `name`/`description`. A real value, and every
  boolean and number, is unchanged. Commands that print the API's own objects
  (`access-reviews list`, `export events`, the `history` commands, `api`) are
  unchanged. Some keys are still omitted rather than null: `origin` on `users
  list`, `outcome` on `tasks`/`requests` rows, `type`/`app_id`/
  `app_entitlement_id` on a `tasks`/`requests` row whose task type does not
  carry them, and `tool_count`/`last_called_at` on `mcp servers search` without
  `--tool-state` / `--include-last-called-at` (`last_called_at` also when the
  server was never called).
- **`upgrade --dry-run` prints one JSON object on stdout** on every non-error
  path without `--check`, instead of `[dry-run]` text lines (or "is current"
  lines): the shared preview shape (`dryRun`, `requests`) plus an `upgrade`
  object holding the `upgrade --check` keys (`current`, `latest`, `channel`,
  `update_available`, `install_method`, and `upgrade_command` only for a
  Homebrew, `go install` or container install) and, when an update is due on a
  standalone install, `asset_url`, `sha256` and `destination`. `requests` is
  only the download `GET`, `[]` when nothing would download. A script that
  matched the `[dry-run]` text must read `.upgrade` instead; one that matched
  "is current" or "newer than" must read `.upgrade.update_available`. The
  stderr notice is now `dry run: nothing was installed`. `upgrade --fields`
  (without `--check`) exits 2 instead of being ignored.
- **API error text and the JSON error `body` mask secrets:** `[redacted]`
  replaces a secret-named URL parameter or JSON field the server reflected. A
  script matching on a reflected secret value, or on the exact bytes of a
  masked body, must match `[redacted]` instead (see Security).

Inputs now refused (exit 2):

- **A blank value on any flag** (see Changed). A script that passes a
  possibly-empty variable to a filter (`--state "$STATE"`) used to get an
  unfiltered list; omit the flag when the variable is empty, for example
  `${STATE:+--state "$STATE"}`.
- **A `--wait-*` flag** (`--wait-timeout`, `grants list`
  `--wait-stable`/`--wait-min`) given without `--wait` was ignored. Drop it, or
  add `--wait`; an explicit `--wait=false` alongside it is still accepted.
- **A `--body-file` key that the command itself sets** must be absent, with any
  value including `null`: exit 2 before any request, the error listing every
  offending key. The exception is a key set from a positional id, which may be
  present when it equals that positional exactly (a string) and is then sent
  once, under its camelCase spelling, so a file saved from `get` still works
  with `update`; any other value is refused, and the error names the key, the
  file's value and the positional. Before:
  - On `findings search`, `findings audits search`, `findings
    shadow-mcp-occurrences search`, `role-mining suggestions search` and
    `role-mining suggestions users`, a camelCase `pageSize` in the file was
    silently overridden (exit 0); a snake_case `page_size` got a server 400
    (exit 2) because it duplicated c1i's own `pageSize`; and a
    `pageToken`/`page_token` was sent on the first request, so a valid one
    started the listing mid-stream with auto-pagination still on. Now all of
    `pageToken`, `pageSize`, `page_token` and `page_size` exit 2 with any
    value; remove them and use `--page-token` (fetches that one page) or
    `--page-size`.
  - A key the command overwrote from its positional was silently replaced, even
    with a different value: `findingId` on `findings state`/`assignee`,
    `templateId` on `mcp classifiers templates add-rule`, and `id` on `findings
    routing-rules|transformation-rules update`, `automations update`,
    `access-reviews update`, `policies update`, `mcp classifiers update` and
    `mcp classifiers tool-gates update`. A different value, `null` or a
    non-string now exits 2, as do the snake_case spellings (`finding_id`,
    `template_id`) unless equal, and `suggestionId`/`suggestion_id` on
    `role-mining suggestions users` and `templateId`/`template_id` on `mcp
    classifiers templates instantiate`, which the path already carries.
- **Every `--update-mask` goes through one rule.** These exit `2` (on a real run
  and on `--dry-run`, before any request) where they used to be sent or
  silently ignored:
  - an empty path (`,`, `a,,b`) or an empty dot-segment (`a..b`, `.a`, `a.`,
    `basicAuth..password`), now on all eight commands that take the flag. The
    message names the position (`path 2 is empty`, `path 1, segment 2 is
    empty`); the wording changed on `policies update`, `automations update`,
    `access-reviews update` and the three `mcp classifiers` updates too;
  - `mcp servers test-connection --update-mask <non-empty>` in create mode (no
    `<connector-id>`/`--app-id`), which was ignored; `""` still means omitted;
  - `mcp servers update-credentials` or `test-connection` with an explicit mask
    that leaves out a config key the command sends (for example `--server-url
    https://x --update-mask a,b`): the URL was silently not applied. Name the
    key, or drop it;
  - `update-credentials --auth bearer-token` with no token plus a malformed
    mask, which slipped past the credential check and sent an empty token.

  A padded mask (`" a , b "`) is sent as `a,b`. A snake_case path still covers
  its camelCase key for the coverage check but is sent as given.

### Security

- Secrets are masked as `[redacted]` in more places. `--debug` traces, transport,
  redirect, API and path-guard errors, partial-result and `INCOMPLETE` notices,
  the unbuildable-request, `--path`, `--url` and `--destination-url` errors,
  `--dry-run` previews and the URLs `upgrade` prints mask a secret-named query, fragment or
  `;` path parameter (also percent-encoded or bracketed, such as `a[token]=`)
  and a URL's username (except `git`). API error bodies (including `docs
  search`/`docs page`), `mcp gateway` error text and the device flow's
  `error_description` mask a secret-named URL parameter or JSON field the server
  echoed back. `client_assertion` and `device_code` are now secret names, and
  names ending in `token` (pagination cursors such as `page_token`) print as
  `[redacted]`; a `code` JSON field stays visible.
- A whole-JSON error body with something masked is re-encoded compactly (key
  order kept); anything else keeps every other byte as sent, and a body with
  nothing to mask is unchanged. When a masked secret cannot be placed in the
  original bytes, the output falls back to the decoded text with every secret
  masked.
- Error messages, the JSON error's `path` and `--debug` response lines show the
  path as sent (escaped), so an id that needed escaping prints encoded, for
  example `h%C3%A9llo`.
- A malformed `key=value` (`api --header`/`--query`, `--config-field`) no longer
  echoes the whole input in its error, which could expose a token missing its
  `=`; the error names the flag only.
- Masking details: an encoded secret name (`;%74oken=`, `%3Btoken=`) or a value
  that decodes into a separator is masked; `key[0]=` and a `--dry-run` body
  field `a[token]` count as secret, `sort[key]=` does not; a numeric value
  (`"token":12345`) is masked, and so is any other body value equal to a masked
  one; `code` stays masked as a URL parameter and in previews; a lone `token=x`
  in prose is not masked. An id holding a query (`x?token=v`, sent as
  `x%3Ftoken=v`) has its secret-named pairs masked too; a doubly encoded one
  (`x%253Ftoken=v`) is not.

### Added

- `requests create grant|revoke --app-user-id` targets one application account
  when the C1 user has several in the app, which the create endpoint otherwise
  rejects with "this user has multiple app users; specify app_user_id". The
  account is looked up under `--app-id` first (an unknown one exits `4`), and
  either `--user-id` or `--app-user-id` may identify the recipient.
- `requests create grant --wait` blocks until a new grant for the request
  appears in `grants list` and the matching set settles, using the same poll as
  `grants list --wait`. `--wait-min` defaults to `1` (a create expects a
  grant; `grants list` keeps `0` because an empty set is a valid answer),
  `--wait-stable` defaults to `3` and `--wait-timeout` to `4m`. The task is
  printed as soon as it is created, progress goes to stderr, and a timeout
  exits `1` although the request was accepted. The wait reads the matching set
  before sending and settles only on a grant that was not already there, so a
  recipient who already holds the entitlement waits to the timeout and
  `--wait-min 0` cannot settle on an empty set. `--dry-run` never polls.
- `grants add --app-id --entitlement-id --user-id ...` grants users a manually
  managed entitlement directly (`POST .../add-manual-user`), skipping request
  policy and approval. It sends one request carrying every `--user-id` (a
  repeated id once), looks up each user first (unknown exits `4`, nothing sent,
  `--dry-run` included), and `--wait` blocks until every user shows in
  `grants list`. If the
  server reports users it could not add (`failedUsersErrorMap`), the response is
  printed, each rejected user is named, and the exit is `1`; `--wait` then waits
  only for the accepted users. There is no `grants remove`: the only direct
  removal, `remove-membership`, rejects a manual entitlement (`entitlement is
  not an SSO application sign-in entitlement`); use `requests create revoke`,
  whose task waits on a provisioning step on a manual entitlement.
- `mcp servers register --wait [--wait-timeout 1m]` polls `mcp servers list
  --app-id` until the new server is listed. In the runs checked, a list read
  right after register omitted the server for a second or two while `mcp
  servers get` already returned it. `--dry-run` still only previews the POST.
  A register response that carries no server id now exits 6, with or without
  `--wait`.
- `docs guide decommission-mcp-server`: inventory what depends on an MCP
  server, what deleting it takes with it, and how to verify it is gone.
- `apps managed-state list|get|promote` and `apps resource-types list`: inspect
  the apps a connector discovered and promote one to a managed app, without the
  raw `api`. `promote` creates an app and nothing checks for an existing one of
  the same name; promoting an already-managed binding exits `0` and returns the
  existing app. `promote` reads the binding and looks up any `--user-id` first:
  an unknown one exits `4`, `--dry-run` included. New guide `docs guide
  promote-idp-app-to-managed`.
- `attribute-types list` and `attribute-mappings list|get|create|update|delete`
  manage user-attribute mappings, which copy an app's profile keys into
  structured user fields (employment type, department, job title, manager).
  `create --type` takes a display name or id and builds the request from the
  type's config kind; a `--key` the kind does not take exits `2` (the server
  answers `500`), an unknown type exits `4` and an ambiguous name exits `2`,
  nothing sent. `update` reads the mapping and re-sends its attribute type,
  fallbacks and profile types, because the server's PUT replaces them and
  ignores `updateMask`.

### Changed

- **The update commands with field flags build their body and `updateMask` from
  one field table**, and the "nothing to update" error (still exit `2`) names
  every field flag, as "nothing to update: pass --a, --b, or --c" (`apps update`
  used to omit `--unbind-policy`; `entitlements update` named none; `mcp servers
  update-credentials` lists the flags of the chosen `--type`). Requests are
  unchanged.
- **`export events` and `role-mining suggestions users` retry a transient 5xx or
  a connection failure**, like every other read-only POST, including `c1i api
  --method POST` on those two paths: both routes only read (the spec's
  `ListEvents` and `SearchCohortUsers`).
- **`upgrade --dry-run` prints the same JSON preview as every other
  `--dry-run`**, on every path instead of text lines; `upgrade --fields` outside
  `--check` is a usage error. See Upgrading from 0.10.1.
- **A blank value on any flag is a usage error (exit 2)**, checked before any
  request. Only required and `*-id` flags were checked before, so `tasks list
  --state "$STATE"` with `STATE` unset listed every task at exit 0, and a
  whitespace-only value on an optional flag was often sent verbatim. This
  applies to every filter (`--state`, `--status`, `--type`, `--query`,
  `--email`, `--calls-function`, `policies search --display-name`, `docs
  endpoints --filter`, `export events --since`/`--until`/`--since-event-uid`,
  and `--body-file` on the `search` commands that take one). Flags whose empty
  value means something still take an exact `""`: an update's `--description` is
  sent (`--help` says what it does), `--fields ""` and `--error-format ""`
  override `C1I_FIELDS` and `C1I_ERROR_FORMAT` (on a read; a mutation rejects
  `--fields`, empty or not), a create's `--description ""` is
  sent or omitted as before, and optional flags such as `--comment`, `-o`,
  `--gateway-url`, `export events --sort` and `mcp servers search --tool-state`
  read it as not given. Whitespace-only is refused on those too. `""` on a flag
  documented as omitted-when-empty (for example `policies create --description
  ""`, `mcp servers register --bearer-token ""`) no longer trips the
  `--body-file` / `--external-config-file` exclusivity check.

### Fixed

- Documented measured API bounds and deviations: an entitlement added to an
  unpublished access profile returned `200 {}` with the binding stored (the
  documented `400` did not fire); `--enrollment-behavior unspecified` resets
  to the server default (measured: ENFORCE becomes BYPASS), as does
  `--unenrollment-behavior` to LEAVE_ACCESS_AS_IS (the third flag not measured);
  `export events` accepts only timestamps
  within about one year of now; the shadow-MCP occurrence search requires a
  27-character `findingId` in its body; and `entitlements delete` (wrong or
  unknown `--app-id`) and `apps set-owners` (unknown app) answer `200 {}`
  without doing anything — confirm with the matching `get`.
- `auth logout` refuses `--dry-run` (exit `2`, before any read, delete or
  token-cache clear) instead of deleting the stored credential and its cached
  token at exit `0`; a preview cannot be honored for a delete. `C1I_DRY_RUN`
  is refused the same way, and the refusal names both.
- `mcp servers register` / `update-credentials` no longer drop a flag they
  cannot send: the other type's config file (`--hosted-config-file` with
  `--type external` or `--external-config-file` with `--type hosted`), a
  credential flag with `--auth` unset or `--auth none`, and a companion of a
  different method (`--header-name` with `--auth bearer-token`) now exit `2`
  before anything is sent. Previously the mismatched file was ignored: a
  hosted config passed with `--type external` reached the server as an
  auth-less external server (the POST fails with `bearer_token.token must not
  be empty`), while an external OAuth2 config passed with `--type hosted`
  registered with that whole auth arm absent at exit `0` — and a stray
  credential was silently discarded.
- `access-profiles bundle-automation create|set` refuse a body with no
  `entitlements` (exit `2`, before any request): the server requires conditions
  even to disable an automation, and the obvious body (`{"enabled":false}`)
  failed with an opaque `400` — `conditions are required` on `create`,
  `invalid SetBundleAutomationRequest.Conditions: value is required` on `set`.
  Pass `{"entitlements":{"entitlementRefs":[]}}` for no conditions.
- `functions source --commit` is held to the id dot rule like every other id
  argument: a `.` or `..` (also with whitespace or a `;params` suffix) exits
  `2` before credentials are loaded, instead of reaching request building.
- `findings transformation-rules list` rows no longer carry a `priority`
  column that was always `null`: transformation rules have no priority (they
  order themselves by `evaluationOrder`), so `--fields priority` now matches
  nothing there instead of projecting a fabricated key. Routing rows keep
  their real `priority`.
- A refused redirect now names the rule that refused it — a changed path, a
  host outside the request host's trust scope, an https downgrade, or an empty
  or unparseable `Location` — instead of always blaming a changed resource path.
- The grants section no longer claims a grant outlives the entitlement it
  points at: the grant search stops returning the row about 15 seconds after
  the entitlement's delete (measured), so record the holders first.
- `automations delete` help and the soft-delete notes no longer claim the
  automation leaves `automations list`: c1i lists via
  `POST /api/v1/search/automations` (the GET serves page 1 forever past ~60
  rows), and that index can keep returning the deleted automation with no
  deleted marker. The API's own `GET /api/v1/automations` does drop it.
- List commands, including the fixed-route ones (`attribute-types`, `findings`,
  `role-mining`), now exit 6 (C1 failed) instead of 1 when a 200 page is not
  JSON or not in the shape the command reads.
- `policies create|update` refuses a rule whose `condition` is invisible-only
  (zero-width space, BOM) with exit 2, as it already did for an empty or
  whitespace-only one, instead of sending it to the server.
- `--help` says what an empty value does on every flag that sends `""`: it
  clears `policies`, `apps` and `access-profiles update --description`;
  `entitlements update --description ""` is sent and the server restores the
  description the entitlement was created with (empty when it had none), which
  is not a general clear; elsewhere it is sent as an empty value.
- `findings create-task --policy-id` looks the policy up first, like every other
  policy binding: an unknown id exits `4`, a deleted one `2`, nothing sent,
  `--dry-run` included; it needs policy read (else `3`). The policy's type is
  not checked.
- A `--body-file` key that a command sets itself no longer silently bypasses the
  pagination contract or is overridden (see Upgrading).
- `--update-mask` validation is shared by all eight commands that take it;
  `update-credentials` and `test-connection` no longer send it raw or skip
  "nothing to update" on a malformed mask.
- `--help` marks "(required)" on `--body-file`, `--refs-file` and
  `--entitlement-id` of every command that demands them at run time, such as
  `findings create`, `role-mining config update`, `mcp classifiers create`,
  `access-reviews create` and `access-profiles requestable-entitlements add`.
  `policies create` no longer claims `--display-name` and `--policy-type` are
  plain "(required)"; they are "(required unless --body-file)". Behavior is
  unchanged.
- Absent string fields in list rows are `null`, not `""` (see Upgrading).
- **A token-service `429`, `5xx` or network failure no longer reports "not
  authenticated" (exit 3).** The token request is retried like other requests
  (it skipped 5xx and network failures), then exits 5, 6 or the usual
  transport-failure code. Each retry signs a fresh assertion; a token failure on
  a mutation reports `applied: false` unless an earlier attempt reached the API
  (then `unknown`); `auth login` polling treats a `429` like `slow_down` (backs
  off, keeps polling); and a device-flow `200` that is not a usable token exits
  6.
- A `--fields` value that names no field path (`,`, `.`, or `"$A,$B"` with both
  variables unset) or has an empty segment (`id.`, `a..b`) printed full,
  unprojected rows at exit 0. It is now a usage error (exit 2), and so is the
  same value in `C1I_FIELDS` or `fields:` in `~/.c1i.yaml`, which were not
  validated at all. A trailing comma (`id,`) still works, and `--fields ""`
  still turns off a session-wide `C1I_FIELDS`. Like the other `C1I_*` settings,
  an invalid `C1I_FIELDS` now fails every command except shell completion,
  mutations included.
- A YAML list or map for any setting in `~/.c1i.yaml` (`fields: [id, email]`,
  `dry_run: [true]`, `url: [...]`) read as empty, so the setting was silently
  ignored; it is now a usage error (exit 2). Write `fields: "id,email"`.
- `--dry-run` skipped the existence checks a real run makes, so it previewed
  success for an unknown user or policy id that the real run refuses. It now
  refuses the same way (a `.`/`..` id is refused before any read, in both
  modes), and `policies update --dry-run` on a steps change no longer needs
  `--policy-type`: it looks up the policy's type for its checks, as a real run
  does.
- `--url https://<tenant>:443` (also `C1I_URL` and `url:` in `~/.c1i.yaml`)
  failed with exit 3, "no credentials found", because credentials are stored
  per host and `:443` counted as a different one. The default HTTPS port
  (`:443`, `:0443`, or an empty `:`; a malformed port such as `+443` is still
  refused) is now dropped, and a credential saved under the `:443`, `:0443`
  or `:` name is found and moved on first use, with every older copy removed.
  `auth logout` now removes every key a tenant's credentials may be stored
  under (the plain host, each default-port spelling, and the legacy short name
  for `*.conductor.one`), so a leftover copy no longer logs you back in, and
  keeps removing the other keys if one delete fails (the first error is still
  returned). `auth status` and the `auth login` role prompt now see a
  credential stored under an older key (`:443`, `:0443`, `:` or legacy). Any
  path, query or fragment in `--url` is ignored, as before.
- A control character (newline, CR, NUL, ...) in a file-path flag (`-o`,
  `--out-dir`, every `--*-file`) or a header (`api --header`, `mcp servers`
  `--header-name`/`--header-value`/`--bearer-token`, and the same fields, plus
  `awsSigv4.sessionToken`/`accessKeyId`, in a
  `--hosted-config-file`/`--external-config-file` under either JSON spelling)
  is now a usage error (exit 2) before anything is read, written or sent.
  `docs readme -o $'a\nb'` wrote a file named with a newline, and a CR/LF in a
  header failed only inside the HTTP library. A header name must also be a
  valid HTTP token, so `api --header "Authorization: Bearer x=="` (a name
  containing a space and a colon) is refused instead of reaching the HTTP
  library, which printed it. The error names the flag (or JSON field) and the
  character's position; it never prints a header value, or a header name that
  is itself invalid. Tab is still allowed in header values. `--config-field`
  keys refuse only control characters (they are JSON keys, not header names),
  and its values may still span lines.
- A required flag that was not given said "requires a non-empty value", as if
  it had been given empty; it now says `required flag(s) "app-id" not set`,
  like the flags cobra checks.
- `mcp servers register --hosted-config-file ""` (or `--external-config-file
  ""`) registered a server with an empty config at exit 0; it now exits 2.
- `docs agents|readme|changelog -o "  "` wrote a file named with spaces; it now
  exits 2.
- README and the 0.10.1 changelog no longer point at a 0.10.0 section that was
  never published.
- A malformed list response's decode error now names the list key.
- `docs page` accepts a leading slash or the full `https://c1.ai/docs/` URL,
  so a path copied from a browser works (the old `conductorone.com/docs`
  prefix is still accepted); an empty path is a usage error.
- `apps managed-state promote` names the `--app-id` it used in its
  no-such-discovered-app error, so an unknown app is distinguishable from an
  unknown resource id.
- Help and the agents guide corrected three stale claims: `apps update`
  no longer says a blank `--display-name` can be sent, `docs agents` says only
  `requests list --user-id` returns no rows for an unknown filter, and the
  `auth logout` refusal names `C1I_DRY_RUN` as well as the flag.

## [0.10.1] - 2026-11-12

0.10.0 was tagged, but its release failed in preflight: first a bug in the
shared release workflow (ConductorOne/github-workflows#174), then GO-2026-6859
in that workflow's locked Go 1.27.3 toolchain. No 0.10.0 binaries were
published. This release contains every change listed below; if you are
upgrading from 0.9.2, read "Upgrading from 0.9.2" below.

### Security

- Builds with Go 1.27.4, which fixes GO-2026-6859: an HTTP/1 *server* race
  in `net/http` when `MaxBytesReader`'s limit is exceeded. c1i serves no
  HTTP, so there is no exploit path here; `govulncheck` reports it as
  reachable at symbol granularity because c1i links the client. The bump
  keeps the shipped standard library free of the advisory. 0.9.0 through
  0.9.2 shipped Go 1.27.1-1.27.3, all in the affected range; the v0.10.0 tag
  was never built.

- `github.com/go-jose/go-jose/v4` moves to 4.1.9, which fixes six published
  advisories (GHSA-mgcc-cww5-fp2q, GHSA-r39w-98wm-9pp6, GHSA-27pc-rm86-68pq,
  GHSA-p9j4-2j95-j4rv, GHSA-v6h2-qj3f-2h6v and GHSA-c67m-wr4h-2ccg), and
  `golang.org/x/net` to 0.62.0, which fixes GO-2026-6860 and GO-2026-6866.
- `golang.org/x/crypto` is pinned to the untagged
  `v0.58.1-0.20261009181718-2f1f834330b2`, which fixes GO-2026-5932; c1i does
  not call the affected code, and no tagged release has the fix yet.
- `golang.org/x/oauth2` moves to 0.38.0, which stops a zero or overflowing
  server-supplied device-flow poll interval from panicking; c1i runs its own
  device flow and does not call the affected code.

### Upgrading from 0.9.2

**Mutations now print the API's response, unwrapped the same way `get`
unwraps it.** This is the breaking change in this release, and it is meant to
be the only one for mutation output. Every create, update, delete, owner
change, task action and binding command prints JSON: commands that printed a
text line now print JSON, and commands that wrapped the response drop the
wrapper key. New commands (see Added) follow the same contract.

- **Drop the wrapper key from your paths, and read the id from the path the
  command documents:**
  - `access-profiles create|update`: `.requestCatalogView.requestCatalog.id`
    → `.id`; `.requestCatalogView.memberCount` → `.memberCount`
  - `access-reviews create|update`: `.accessReview.accessReview.id` → `.id`
  - `accounts set-owner`: `app_user_id=…` → `.id`; `identity_user_id=…` →
    `.identityUserId`
  - `apps create`: `.app.id` → `.id`
  - `entitlements create`: `.appEntitlementView.appEntitlement.id` → `.id`
  - `entitlements proxy-bindings create`:
    `.appProxyEntitlementView.appProxyEntitlement.srcAppId` → `.srcAppId`
    (likewise `.srcAppEntitlementId`, `.dstAppId`, `.dstAppEntitlementId`)
  - `findings create|state|assignee`: `.finding.id` → `.id`; the
    `routing-rules` and `transformation-rules` `create|update`:
    `.routingRule.id` / `.transformationRule.id` → `.id`
  - `mcp classifiers create|update` and `templates add-rule|instantiate`:
    `.classifier.id` → `.id`; `mcp classifiers bindings create`:
    `.binding.id` → `.id`;
    `tool-gates create|update`: `.toolGate.id` → `.id`; `policy update`:
    `.policy.X` → `.X`
  - `mcp servers register|update|update-credentials`: `.mcpServer.connectorId`
    → `.connectorId`
  - `mcp toolsets create|update`: `.profile.id` → `.id`
  - `mcp tools approve`: `id=…` → `.id`, `state=…` → `.state`
  - `policies create|update`: `.policy.id` → `.id`
  - `requests create grant|revoke` and the `tasks` actions: `task_id=…` →
    `.id`, `state=…` → `.state`
  - `role-mining suggestions state`: `.suggestion.id` → `.id`;
    `config update`: `.config.X` → `.X`
  - `service-principals create|update`: `.servicePrincipal.id` → `.id`;
    `credentials create|update`: `.credential.id` → `.id`,
    `.credential.clientId` → `.clientId`

  **Not every response has an `id`:**
  - `role-mining trigger`: `.runId`
  - `role-mining access-profiles create`: `.accessProfileId`
  - `findings bulk-*`: `.bulkActionId`
  - `findings create-task`: unchanged, `.taskId` and `.finding.id`
  - `mcp bindings create`: `.bindings[]`
  - `findings settings update`: `.list[]`
  - `role-mining custom-analysis trigger`: `.id`

  Nothing is dropped: every other envelope key, including `expanded`, is a
  top-level field, and `.clientSecret` is where it was.
- **Text confirmations are gone.**
  - Deletes, `credentials revoke`, SP `bindings add|delete`, `resync-tools`
    and `apps set-owners` print `{}`; exit 0 is the success signal.
  - `mcp bindings delete` printed `{"unbound":N,"toolset_id":…,"tool_ids":[…]}`;
    it now prints `{}`.
  - `mcp tools approve` prints one JSON line per tool and stops at the first
    stdout write failure.
- **A task's `.state` is the server's snapshot, not the outcome.** For
  example, `tasks close` can report `OPEN`; re-read with `tasks get`. An id c1i
  looked up for you is reported on stderr.
- **An empty success response prints `{}`.** `--wait` progress for
  `apps set-owners` goes to stderr.
- **`--dry-run` prints one JSON object**, `{"dryRun":true,"requests":[…]}`,
  with no `id`; 0.9.2 printed `[dry-run] METHOD /path` and the body as text. Extract ids with `jq -er`, because under an inherited
  `C1I_DRY_RUN=1`, `jq -r .id` prints `null` and your script carries on.
  - A preview needs a configured URL, but still no credentials unless c1i
    must look up an id the body needs (a task's current policy step, a
    hosted MCP server's catalog id, or the caller for `requests create`).
  - A preview refuses an empty, `.` or `..` id (exit 2), as a real send does.
  - A preview prints credential fields (names ending in token, secret,
    password, signature, apikey and the like; header values; a URL's username
    or password and secret-named parameters) as `[redacted]`, and a non-JSON
    body as `"[redacted: not JSON]"`; 0.9.2 showed them as typed.
- **Passing `--fields` to a mutation is a usage error (exit 2).** `C1I_FIELDS`
  is still ignored on mutations.
- **`apps list` rows no longer carry `deleted_at`.** It was always null,
  because the endpoint omits deleted apps; use `apps get <id>` for
  `deletedAt`. `--fields deleted_at` on `apps list` now exits 2.
- **`--error-format json` now makes stderr NDJSON for every command.**
  - Previously you got one error object and text for everything else. Now
    each line is one object: `{"error":…}`, `{"notice":…}`, `{"progress":…}`
    or `{"debug":…}`.
  - Select errors with `jq 'select(.error)'` instead of parsing the whole
    stream as one object.
  - Errors from mutating commands carry `"applied": true | false | "unknown"`.
    `"unknown"` means the request may have reached the server, including when
    a retry then failed.
  - `mcp tools approve` adds per-id error objects and a summary with
    `notAttempted`. A batch can exit non-zero after applying changes.
  - Exit codes are unchanged.
  - In text mode, the mutation-related stderr is unchanged except for four
    lines:
    - `Resolved …` is new.
    - `dry run: nothing was sent` is new.
    - The `apps set-owners --wait` lines move from stdout to stderr.
    - The `entitlements create` dry-run note moves from stdout to stderr.

**`apps add-owner` and `apps remove-owner` take the app as the positional.**
The user is now `--user-id`, one per call (use `set-owners` for many), like
every owner command. The old shape exits `2` and sends nothing; requests and
output are unchanged.

- `apps add-owner <user-id> --app-id <id>` → `apps add-owner <app-id> --user-id <id>`
- `apps remove-owner <user-id> --app-id <id>` → `apps remove-owner <app-id> --user-id <id>`

**`apps set-owners` checks its users first.** It looks up each distinct
`--user-id` and exits `2` naming an unknown one, sending nothing
(`--dry-run` skips the lookups); 0.9.2 sent the `PUT`, and the API stored the
unknown id at exit `0` as an owner no user matches. The lookup is a user read,
so a credential without user-read exits `3`. A repeated `--user-id` is sent
once. `--wait` now waits until the owner set equals the request, so a set that
removes an owner can wait longer than before.

Exit codes and value types that change:

- A non-empty `C1I_DRY_RUN`, `C1I_DEBUG` or `C1I_MAX_RETRIES` that does
  not parse exits `2`, instead of being coerced to `false`/`0`
  (`C1I_DRY_RUN=yes` used to send the mutation it was meant to preview).
  A flag set on the command line still overrides the variable, and an
  empty variable still means unset.
- The same values in `~/.c1i.yaml` (`dry_run`, `debug`, `max_retries`) are
  checked the same way: `dry_run: yes` or `max_retries: abc` exits `2` naming
  the file and key, instead of being coerced to `false`/`0` (a config
  `dry_run: yes` used to send the mutation it was meant to preview). An empty
  value still means unset, and a flag or env var that overrides the key
  shadows it. An invalid `error_format` there, like an invalid
  `--error-format` or `C1I_ERROR_FORMAT`, still exits `2`; its message now
  names the source (`invalid C1I_ERROR_FORMAT "xml": want text or json`).
- `C1I_NO_TOKEN_CACHE` is a strict boolean: `1`/`true` disable the token
  cache, `0`/`false` leave it enabled (any non-empty value, `0` included,
  used to disable it), and anything else exits `2`.
- Exactly one of `C1I_CLIENT_ID`/`C1I_CLIENT_SECRET` set exits `2`. It used to
  be ignored, so the command ran as whatever identity the keyring held. Set
  both, or neither. `auth login` and `auth logout` still run, and warn on
  stderr.
- `policies create --body-file ""` is a read error (exit `2`); it used to mean
  "no body file" and fall through to the flags.
- An input-file error (missing, malformed, `null` or the wrong shape) exits 2,
  not 1. That includes a non-object element in an array `--*-file` or
  `--body-file` (`--rules-file '[null]'` was sent by 0.9.2), and a `--body-file`
  `policySteps` entry that isn't an object under a key other than the policy
  type's own (0.9.2 sent it). The error names the flag, and for an array the
  zero-based index.
- An id of `.` or `..` exits 2 and sends nothing, for every method, including
  one carried only in a request body (any `*-id` flag, the `functions usage`
  positional, `mcp classifiers templates add-rule <template-id>`) and one
  padded with surrounding whitespace, followed by a `;params` suffix (`..;x`)
  or percent-encoded in `api --path` (`%2E`). 0.9.2 previewed such a value at
  exit 0 and did not refuse it client-side, and the API resolves it to the
  parent or collection, so a preview could disagree with the send and a
  multi-step create (`entitlements create --owner-id .`) could apply its first
  steps before failing.
- A whitespace-only `--state`, `--type` or `--sort` exits 2; 0.9.2 trimmed it
  to nothing and dropped the filter at exit 0.
- A blank `--page-token` (empty, whitespace-only or invisible-only) exits 2;
  0.9.2 disabled auto-pagination and returned the first page at exit 0 with
  nothing on stderr, so an unset shell variable truncated a list.
- A blank or invisible-only `--display-name` exits 2, not 0.
- A blank required or id flag or positional exits 2, not 0 or a request:
  `accounts set-owner <id> --user-id " "`, `grants list --app-id " "`,
  `users get " "`, `tasks approve <id> --policy-step-id ""` (which used to
  act on the current step), `auth login --client-id ""` (which used to open a
  browser login) and whitespace in `--catalog-id`. Quote shell variables:
  one that is unset or empty is now refused, not dropped.
- `mcp servers register|update-credentials|test-connection` exit 2 when
  `--auth` names an arm whose companion value is missing or blank:
  `--bearer-token`, `--header-name` with `--header-value`, or
  `--basic-auth-username` with `--basic-auth-password`. 0.9.2 sent empty auth
  material and let the server 400. `--token-sharing per-user` leaves the
  secret to the user, and an explicit `--update-mask` requires only the fields
  it names; `register` has no mask and requires the whole arm.
- `entitlements create --owner-id` exits 2 for an unknown user before it
  creates anything; 0.9.2 exited 6 after the resource type and resource had
  been created. The check is a user read, so a credential without user-read
  exits 3 and creates nothing, the same requirement `apps set-owners` now
  has. A repeated `--owner-id` is sent once; 0.9.2 sent the duplicate and the
  API answered 500.
- A failed write to stdout exits 1, not 0, even when a mutation's change was
  already applied.
- A stuck pagination cursor exits 6, not an endless loop (Fixed says what
  counts as stuck).
- A `200` list page that is HTML, an array, empty or truncated exits 6, not 1.
- `mcp gateway list-tools` with a cursor that never ends exits 8, not 1.
- `api --paginate` with a misspelled `--list-key` exits 2, not 0, and the
  error names the page's array fields; once the key has appeared, a page that
  omits it adds no rows.
- `last_executed_at` is `null`, not `""`, for a never-run automation.
- `tasks deny` and `tasks restart` naming an unknown task exit `4`, not
  `2` with the server's `PolicyStepId` error; no action is sent.
  `tasks reassign --to-user-id` refuses a user that does not exist
  (exit `2`, nothing sent) and sends a repeated id once; 0.9.2 stored the id
  as the step's approver at exit `0`.

Every named-value flag now parses the same way: ASCII case and surrounding
whitespace are ignored, `-` and `_` are interchangeable, and the full API name
is accepted in any case (`--state pending-review`, `--sort
SORT_DIRECTION_DESC`); `--help` value lists come from one table per flag. They
also refuse more input before sending anything, each with exit 2. `automations executions list --state <unknown>` used to print nothing
and exit 0. An unknown short value for `accounts list --status`/`--type`,
`--policy-type`, the `mcp tools` and `mcp servers` enum flags and the
`access-profiles` behavior flags used to reach the server (which answered
400) or be printed by `--dry-run`. A whitespace-only value, and any non-ASCII
value (such as a lookalike `ı` or `ſ`), is refused on every such flag. A value
carrying the flag's API prefix is still sent, upper-cased with `-` turned to
`_`; `mcp servers --type` is the one closed enum: it takes `hosted`/`external`,
their full `MCP_SERVER_TYPE_HOSTED`/`_EXTERNAL` API names, or the bare suffix,
and any other value — prefixed or not — exits 2. Three typed values are now
rewritten, where 0.9.2 sent them as typed and the server answered 400:
`MCP_TOOL_STATE_PENDING` becomes `MCP_TOOL_STATE_PENDING_REVIEW`, and
`REQUEST_CATALOG_ENROLLMENT_BEHAVIOR_BYPASS`/`_ENFORCE` become their
`..._ENTITLEMENT_REQUEST_POLICY` names. These listed aliases are the only
rewrites; no other prefixed value is remapped. `users list --status` sends
an unknown value upper-cased with `-` turned to `_`, where it sent it as
typed.

Every duration flag sent to the API (`--duration-grant`, `requests create
grant --duration`, `tasks update-grant-duration --duration`, `--expires`)
now shares one parser: a whole-number Go (`8h`, `1h30m`) or protobuf (`3600s`)
duration, surrounding whitespace ignored, sent as seconds (`24h` becomes
`86400s`; `requests create grant --duration` and `tasks update-grant-duration
--duration` used to pass the value through, so `24h` failed with `invalid
google.protobuf.Duration value "24h"`). That changes these exits:

- `service-principals credentials create --expires ""`, `requests create
  grant --duration ""` and `entitlements create --duration-grant ""` exit 2;
  the empty value used to be left out of the request.
- A sign exits 2 before sending on every such flag: `-1h`, `-0s` and `+1h`
  alike. `requests create grant --duration` and `tasks update-grant-duration
  --duration` used to send a negative value, and the server's 400 exited 2
  after the round trip; `--expires` already refused negatives, and
  `entitlements create --duration-grant` sent one as typed.
- A leading zero (`01h`, `00h`) exits 2 on every such flag.
- Decimal durations now exit 2 on every such flag: write `1h30m`, not `1.5h`,
  and `1s500ms`, not `1.5s`. `--expires` used to accept them, and
  `entitlements create --duration-grant`, `requests create grant --duration`
  and `tasks update-grant-duration --duration` sent the value as typed (a
  protobuf decimal such as `3600.5s` is valid).
- `--expires 0s` is sent instead of exiting 2, and the server refuses it
  with exit 2.
- `--expires` sends a sub-second value such as `1s500ms` as `1.5s` instead of
  `1.500000000s`.

**`docs search` and `docs page` exit 8 when the docs site fails.** An
unreachable site, a non-200, an unparseable body and a redirect loop used to
exit 1; they now exit 8, whatever the status.

With no cached spec to fall back on, a redirect loop on `docs openapi`,
`docs endpoints` and `docs endpoint` now exits 8, not 6; so does one on
`upgrade`.

**`mcp servers test-connection` exits 8 when the server is unreachable.** 0.9.2
exited 0 with `{"reachable":false,…}`. It still prints the same JSON, then
exits 8; stderr says `MCP server is unreachable: <failureReason>`. An object
whose `reachable` is not the boolean `true` counts as unreachable (exit 8), and
a 200 body that is not a JSON object now exits 6 (it used to exit 0). Check the
exit code, not just `reachable`.

`requests list --entitlement-id` now needs `--app-id`, or it exits 2: an
entitlement id repeats across apps, and the id alone matched requests from
every app that shares it.

`policies update --update-mask` without `--body-file` now exits 2 instead of
being ignored (the mask is derived from the other flags), and
`policies update --body-file ""` exits 2 as an unreadable file. `policies
update`, `access-reviews update`, `mcp classifiers update`, `mcp classifiers
policy update` and `mcp classifiers tool-gates update` now trim each
`--update-mask` path (`" description, steps"` is sent as `description,steps`),
and exit 2 before any request on an empty path (`a,,b`). A blank mask, which
`policies update` used to send, now exits 2 there too (`--update-mask is
required together with --body-file`). On the other four it already exited 2;
only the message changes, from `--update-mask is required` to cobra's
`required flag(s) "update-mask" not set` (`flag --update-mask requires a
non-empty value` when blank).

### Added

- `docs readme` and `docs changelog` print the README and CHANGELOG embedded
  in the binary (no network or credentials; `--output FILE` writes to a file),
  for installs from a release archive, which ships only the binary. Stderr
  gets the version-pinned GitHub URL that renders the markdown. `docs agents`
  stays the concise agent guide; the README is the full reference.
- `tasks get <task-id>` reads a single task, the same endpoint as `requests
  get`.
- `entitlements delete <entitlement-id> --app-id` deletes an app entitlement
  (soft: `entitlements get` still returns it with `deletedAt` set) and honors
  `--dry-run`. `apps delete` leaves an app's entitlements live.
- `mcp gateway list-tools --limit N` prints only the first N tools; a
  negative value exits 2 and 0 means all.
- `entitlements owners <entitlement-id> --app-id` lists an entitlement's
  owners (NDJSON, auto-paginating). `entitlements add-owner <entitlement-id>`
  and `entitlements remove-owner <entitlement-id>` (both `--app-id
  --user-id`) change one owner; `entitlements set-owners <entitlement-id> --app-id
  --user-id ...` replaces the list and refuses an empty one; it looks up each
  user first and exits `2` on an unknown one, which the API would accept and
  silently drop, possibly leaving no owners. It sends a repeated `--user-id`
  once, since the API answers a duplicate with a 500. `add-owner --wait`
  waits until the owner appears, `set-owners --wait` until the owner set
  equals the request (removals included), with progress on stderr. All three
  writes print the API's JSON response and honor `--dry-run`.
  `add-owner` exits `4` for an unknown user, entitlement or app;
  `remove-owner` exits `4` both for an unknown user and for one who was never
  an owner, and unlike `set-owners` it can remove the last owner. A `--wait`
  that reaches `--wait-timeout` exits `1`, though the write was accepted.
- `entitlements update <entitlement-id> --app-id` sets an entitlement's
  display name, description, grant/revoke/certify/emergency-grant policies,
  emergency-grant switch, and maximum grant duration (`--duration-grant`, a Go
  duration, or `--duration-unset`); `--unbind-policy
  grant|revoke|certify|emergency-grant` unbinds a policy. `entitlements create`
  gains `--grant-policy-id`, `--revoke-policy-id`, `--certify-policy-id` and
  `--emergency-grant-policy-id`. On both, each policy id is checked first (it
  must exist, not be deleted, and be of the slot's type; the emergency slot
  takes a grant policy), otherwise exit `2` and nothing is sent; an empty
  policy id is exit `2`. Create's `--duration-grant` follows the shared
  duration rules (see Upgrading); `0s` is accepted and sent.
- `users list --origin directory|local|system|all` (repeatable; a
  `USER_ORIGIN_*` value is also accepted) filters by user origin;
  `--origin all` lists every user, including the local-origin and system users
  the default omits. Rows now carry `origin` when
  the server reports one.
- `apps update <app-id>` changes an app's display name, description,
  grant/revoke/certify policy, identity matching
  (`--identity-matching strict|display-name|custom`) and user mapper
  (`--app-user-mapper-file`). `apps create` takes the same policy and
  identity-matching flags, so a policy can be bound at creation. Each policy
  id is checked first (it must exist, not be deleted, and be of the flag's
  type; otherwise exit `2` and nothing is sent). An empty policy id is exit
  `2`; `apps update --unbind-policy grant|revoke|certify` unbinds one.
- `automations update <automation-id>` changes an automation's
  `--display-name`, `--description` or `--enabled` state; `--body-file` with
  `--update-mask` updates any other field (triggers, steps, draft fields).
- `automations delete <automation-id>` soft-deletes an automation.
- `webhooks list|get|create|update|delete|test` manage outbound webhooks.
  `create` and `update` take `--display-name`, `--destination-url`,
  `--description` and `--callback-timeout`. A `--destination-url` that is not
  https, has no host, or uses an IPv6 literal host, a blank `--display-name`
  (empty, whitespace or invisible-only), a negative `--callback-timeout`, or
  an `update` with no field flag exits `2` before anything is sent. `test`
  queues a delivery and returns it pending; it does not report whether the
  endpoint answered. `delete` is a soft delete: `get` still returns the
  webhook with `deletedAt` set, and `list` omits it. `update` on a deleted
  webhook exits `0` and changes it, and it stays deleted. `list` pages are
  larger than `--page-size`: a size below 5 is raised to 5, plus one row, so
  use `--limit` for an exact count.

### Changed

- `github.com/spf13/pflag` moves to 1.1.0: `--help` shows boolean flags as
  `--debug[=true|false]`, and a bad integer, boolean or duration value reads
  `must be an integer`, `must be true or false` or `must be a duration like
  "30s" or "5m"` instead of a Go parse error. Exit codes are unchanged.
- `github.com/sigstore/sigstore` moves to 1.11.3, `sigstore-go` to 1.4.0,
  `go.yaml.in/yaml/v3` to 3.0.6, `golang.org/x/mod` to 0.43.0 and
  `golang.org/x/term` to 0.48.0 (with `golang.org/x/sys` 0.50.0).

### Fixed

- A `--url` with embedded credentials printed the username in its warning
  (`https://<token>@host` puts a secret there); the warning no longer names it.
- `docs agents -o -` wrote a file named `-`; `-` now means stdout, as it does
  on the new `docs readme` and `docs changelog`.
- A negative `--max-retries`, `C1I_MAX_RETRIES` or `max_retries` was accepted
  and treated as 0; it now exits 2. `0` still disables retries.
- `apps delete` help, README and agents.md said `apps list` rows show deleted
  apps; it omits them. `apps get` shows `deletedAt`.
- A `~/.c1i.yaml` that exists but is invalid YAML, not a mapping, a directory,
  or unreadable was ignored (0.9.2), so `--url` ran and a missing `--url` said
  "url is required". It now exits 2 naming the file; a missing file is still
  fine, and completion, `docs`, `help` and `version` ignore a broken one.
- `accounts set-owner` with a repeated `--user-id` used to use the last one
  (0.9.2); it now exits 2 before any request. The `--user-id` flag on `apps`
  and `entitlements` `add-owner|remove-owner` refuses a repeat the same way.
- `mcp servers test-connection --dry-run` no longer sends the probe (0.9.2
  did); it now previews like other mutations.
- `--debug` and `--max-retries` now work on `docs search` and `docs page`,
  which also gain the path and redirect guards and retry a 5xx.
- `docs guide configure-new-app` and `request-access` said c1i has no command
  to make an entitlement requestable or to read access-profile membership.
  They now give the recipe (a published, visible-to-everyone access profile
  plus `access-profiles requestable-entitlements add`) and point at
  `requestable-entitlements list`. The `configure-new-app` guide also said
  `apps get` on a deleted app exits 4; it exits 0 with `deletedAt` set.
- `docs agents` is no longer described as "short" in `docs --help`, and its
  `service-principals delete` note matches live behavior: `get` on a deleted
  principal exits 4.
- `mcp toolsets update --help` said `--description` alone updates only the
  description. The server requires `--display-name` on every update and 400s
  without it ("DisplayName value length must be between 1 and 255 runes",
  exit 2); the help and README now say so.
- **Every auto-paginating command now stops on a stuck cursor** instead of
  looping forever, keeps the rows already printed, warns on stderr that
  results are INCOMPLETE and exits `6`. A cursor counts as stuck on a
  repeated `nextPageToken`; on two pages in a row of rows already seen (for
  rows with an id, 25 or more rows in all); after 100 empty pages in a row;
  and after 100,000 pages in a row with no new row. `export events` is exempt
  from the last two. This covers every list command, `grants list --wait`,
  `api --paginate` and the `auth login` role menu. A page whose rows all lack
  the id the command reads exits `6` instead of printing unchecked rows;
  `grants list`, the entitlement lists and `automations executions list`,
  whose ids can legitimately be missing, still print such rows.
- `grants list` reads a grant's account and entitlement ids from the binding
  when the expanded objects are missing.
- **`automations list`, `automations executions list`, `functions usage`,
  `functions list` and `functions commits` could loop forever**, re-printing
  the same rows: on a large enough result set, `/api/v1/automations`,
  `/api/v1/automation_executions`, `/api/v1/functions` and
  `/api/v1/functions/{id}/commits` ignore `page_size`/`page_token` and return
  the first page under a fresh `nextPageToken` every time. `automations
  list`, `automations executions list` and `functions usage` now read `POST
  /api/v1/search/automations` and `POST /api/v1/search/automation_executions`,
  which page correctly, with output rows unchanged. `functions list` and
  `functions commits` stop on a stuck cursor as described above.
- **`role-mining suggestions|runs|custom-analysis list` and
  `findings routing-rules|transformation-rules list` would drop a page
  silently** if the server ever paginated them: they made one request and
  ignored `nextPageToken`. They now warn on stderr when one is returned.
  None of these routes paginate today.
- `tasks approve` on a task with no current step told you to pass
  `--policy-step-id`, which cannot supply one; the error now says the task has
  no current step and to re-read it with `tasks get`.
- **List and search commands that read via `POST` were never retried on a
  transient 5xx or network error**, unlike GET-based lists: `users`, `grants`,
  `entitlements`, `tasks`, `policies`, `findings` and `mcp` searches among
  them. A `POST` to `/api/v1/search/*`, or to an `/api/v1/` path ending in
  `/search` or `/list`, is now retried like a GET; every such route is a
  read. Other `POST`s are still retried only on 429.
- **`functions usage` overclaimed with `--page-token`.** It scans only that
  page, yet printed "no automations call function X"; it now says no
  automation on this page calls it.
- **`tasks list` and `requests list` emitted a row of empty values** for a
  result with no `task` object. Such a result is now skipped, as
  `automations executions list` already does.
- The docs no longer say every list command auto-paginates; they name the
  single-request ones and their stderr `partial result` warning.
- `users list` help and the README now say its search route returns only
  directory-origin users by default, omitting local-origin and
  system users.

## [0.9.2] - 2026-10-21

### Security

- Builds with Go 1.27.3. `crypto/x509` Verify now filters out chains through a
  small set of distrusted intermediate CAs.

### Upgrading from 0.9.1

With no cached spec, a failed `docs openapi`, `docs endpoints` or
`docs endpoint` now exits 4, 5, 6 or 8 instead of 1, and a 429, a transient
5xx or a network error is retried up to 4 times by default, so an unreachable
host takes several seconds to fail; `--max-retries 0` restores a single
attempt. When the config directory resolves to a relative path (a relative
`HOME`, `%AppData%` or `XDG_CONFIG_HOME`), every command that needs stored
credentials fails instead of using the working directory. With a relative
`HOME`, `~/.c1i.yaml` is ignored.

### Changed

- `golang.org/x/term` moves to 0.47.0 and `golang.org/x/sys` to 0.49.0.

### Fixed

- **`--debug` and `--max-retries` did nothing on `docs openapi`,
  `docs endpoints` and `docs endpoint`.** The spec fetch now uses the shared
  transport, so it traces, refuses a redirect to a different path or host, and
  treats a response over 32 MiB as a failed fetch. With no cache to fall back
  on, it retries a 429, a transient 5xx or a network error up to 4 times by
  default, and a failed fetch exits 4 for a 404, 5 for a 429, 6 for a 5xx or a
  redirect loop, and 8 otherwise, instead of 1. With a cache, it makes one
  attempt unless you set `--max-retries` or `C1I_MAX_RETRIES`.

- **An unreadable OpenAPI cache under a day old failed the `docs` OpenAPI
  commands** instead of refetching, for example when the cache path was a
  directory. They now fetch the spec.

- **The token-file sweep could delete a token another c1i process had just
  written**, when that process renamed it over an expired file the sweep had
  read. The sweep now removes a file only if it is still the one it read.

- **A relative `HOME`, `%AppData%` or `XDG_CONFIG_HOME` put credentials and
  tokens under the working directory.** When the config directory resolves to
  a relative path, the credential file fallback now fails with an error naming
  it (a browser `auth login` then deletes the credential it just created), and
  the token file cache is skipped.

- **`upgrade` no longer runs `go env`.** It ran the go command to find
  `GOBIN` and `GOPATH`, which made Go write telemetry counters under your
  config dir. It now reads the environment and Go's env file itself. It reads
  that file even when Go isn't installed, so a `GOBIN` set there marks a
  binary in that dir as a `go install`.

- **With a relative `HOME`, c1i read and wrote `.c1i.yaml` in the working
  directory**, so a `.c1i.yaml` planted in a repository could point it, and
  any `C1I_CLIENT_ID`/`C1I_CLIENT_SECRET` credentials, at another host. It
  now neither reads nor writes the config file then; `auth login` warns that
  the URL wasn't saved.

- The README's uninstall steps now say where each install method puts the
  binary, and that the Linux config directory follows `XDG_CONFIG_HOME`.

## [0.9.1] - 2026-10-09

### Security

- **v0.9.0 binaries were built with Go 1.27.1, which has 9 published
  vulnerabilities in code c1i calls. Upgrade.** This release builds with Go
  1.27.2 and `golang.org/x/net` 0.60.0, fixing 13 vulnerabilities in Go
  1.27.1's standard library and `x/net` 0.59.0's `http2`, 9 of them in code
  c1i calls: GO-2026-6617, -6613, -6612, -6611, -6610, -6609, -6608, -6607,
  -6605, -6604, -6603, -6600 and -6599. `google.golang.org/grpc` moves from
  1.83.2 to 1.84.0, and `grpc-gateway` and `timestamp-authority` to their
  latest releases.

### Upgrading from 0.9.0

No flags change. The OpenAPI spec cache moves to
`~/.c1i/cache/api-openapi.yaml`, so the first offline `docs openapi`,
`docs endpoints` or `docs endpoint` after upgrading fails until one fetch
succeeds. A spec refresh deletes any other file in `~/.c1i/cache/`, and a
write to the file token cache deletes the expired and unusable token files in
its tokens dir. The `docs endpoints --filter` no-match message no longer
names `c1i mcp` or `access-reviews`, since the spec now covers both.

### Changed

- **API discovery uses the current public API contract**, including MCP server,
  tool, and toolset operations. `docs openapi`, `docs endpoints`, and
  `docs endpoint` fetch `https://www.c1.ai/api/openapi.yaml` and use a
  source-specific cache at `~/.c1i/cache/api-openapi.yaml`.

### Fixed

- **`docs endpoint` output changed from run to run.** A `$ref` shared by
  several fields was expanded under whichever one a random map order reached
  first, and left bare under the rest. The order is now fixed, so the same
  endpoint prints the same schema every time.

- **A non-spec response could poison the OpenAPI cache for 24 hours.** A 200
  whose body isn't an OpenAPI document, such as a captive portal's sign-in
  page, was cached and served as the spec. Now only a body that parses as one
  is cached; otherwise the existing cache is used, or the command fails. A
  download that fails partway falls back the same way, and the cache file is
  replaced atomically. Any fallback to an expired cache now prints a one-line
  warning on stderr with the cache's age and the failure.

- **With no home dir, the `docs` OpenAPI commands cached the spec in the
  working directory**, under `./.c1i/cache/`. They now fetch the spec and use
  it without a cache.

- **Old cache files stayed on disk forever.** A cache file renamed or dropped
  by a release, such as the `openapi.yaml` that `api-openapi.yaml` replaces,
  was never removed. Refreshing the OpenAPI spec now deletes any file in
  `~/.c1i/cache/` that the running version doesn't use. It leaves
  subdirectories alone, and skips the sweep when the cache dir is a symlink.

- **Stale access-token files stayed on disk forever.** Without a usable OS
  keyring, c1i caches one token file per set of credentials under
  `<UserConfigDir>/c1i/tokens/`. Writing one now deletes the others it would
  refuse to load, such as expired or corrupt ones, and temp files over a minute
  old. Keyring tokens can't be listed, so they aren't swept. The README now
  lists what an uninstall leaves behind and how to remove it.

- **`requests create grant --duration` documented a format the server
  refuses.** Its help and the README suggested `24h` or `7d`, which the API
  rejects with `invalid google.protobuf.Duration value` (exit 2). They now say
  it takes a protobuf duration in seconds, such as `86400s`, matching
  `tasks update-grant-duration` and `entitlements create --duration-grant`.

- **The docs didn't say service principal delete and credential revoke are
  soft.** `service-principals get` on a deleted principal and
  `service-principals credentials get` on a revoked credential still return
  the record with exit 0 and no field marking it. Their help and the README
  now say so: the lists omit them, and `users get` shows a deleted principal
  as `DELETED`.

- The README's bash completion example wrote to `/etc/bash_completion.d`,
  which needs root; it now installs per user. `docs endpoints --filter` help
  now says it also matches operation descriptions.

## [0.9.0] - 2026-10-06

### Upgrading from 0.8.x

A terminal `c1i auth login` with no stored credential now asks one question
before showing the device code. A script that drives login through a
pseudo-terminal should pass `--choose-roles=false` (keep all roles) or
`--scoped-role`. Non-terminal logins are unchanged. An exported
`C1I_DRY_RUN` (or `--dry-run`) now makes `c1i auth login` exit 2.

### Added

- **`c1i auth login` can limit its credential to chosen roles.** Pass
  `--scoped-role <role>` (a name such as `basic-user`, or an id) or
  `--choose-roles` for a menu after browser approval. The new credential is
  checked with C1 before it is stored, named after its role, and its scope is
  printed. Reading roles uses a temporary credential that login deletes; if
  that delete fails, login names it and exits 1.
- **`c1i roles list` and `c1i roles get`** list and inspect IAM roles, the ids
  `service-principals credentials create --scoped-role` takes.
- **`c1i upgrade`** (alias `update`) installs a newer release from the C1.ai
  distribution center after verifying its manifest's Sigstore signature and
  the download's SHA-256. `--channel` picks `stable`, `latest` or `preview`;
  `--check` prints a JSON report and `--dry-run` previews the install.
  Homebrew, `go install` and container installs get their upgrade command
  instead.

### Changed

- `c1i auth login` rejects `--dry-run` and `C1I_DRY_RUN` (exit 2) instead of
  ignoring them and creating a credential.
- A terminal `c1i auth login` with no stored credential now asks whether to
  limit the credential before showing the device code;
  `--choose-roles=false` skips the question.
- `c1i auth login` verifies a new credential before storing it, so a narrowly
  scoped one is no longer rejected and one that fails the check no longer
  replaces the stored credential. Every login prompt honors Ctrl-C, and a
  browser login names the credential it replaces.
- Commands that resolve the current user (`tasks list --assigned-to-me`,
  `requests list`, `requests create`) exit 6, not 1, when introspect returns
  a body that isn't JSON.
- A redirect from https to http is refused (exit 2) instead of followed.
- Dependencies are updated to their latest releases.

### Fixed

- `c1i auth login` no longer overwrites a `~/.c1i.yaml` it can't parse when
  saving the URL; it warns and leaves the file as it was. A `~/.c1i.yaml`
  holding only `---`, `~` or `null` no longer crashes it.

## [0.8.0] - 2026-09-25

### Added


- **`c1i mcp classifiers`: manage MCP gateway AI governance.** This renames
  the former guardrails concept in c1i's user-facing CLI. List, inspect,
  create, update, and delete named classifiers; bind them to enforcement
  targets; inspect and instantiate templates; splice a template rule; manage
  the singleton agent policy; and manage or search tool gates. Nested policy
  and rule updates use JSON files and an explicit update mask so an ordered
  cascade is never replaced accidentally.
- **`c1i access-reviews`: manage access-review campaigns and reports.**
  List and inspect campaigns, create and update a campaign from validated JSON
  input, list generated reports, and request JSON, CSV, or XLSX report
  generation.
- **`c1i access-profiles` now manages the full request-catalog lifecycle.**
  Update or soft-delete a profile; add, remove, list, or replace its
  requestable entitlements; add, remove, or list its visibility entitlements;
  and get, create, set, delete, resume, or run bundle automation. Add and
  remove mutations use an application-scoped `--app-id` plus repeatable
  `--entitlement-id`; replacement and bundle configuration use validated JSON
  files.

- **`c1i findings`: manage public security findings and their governance
  rules.** Search and inspect findings; create a custom finding; change state
  or assignee; create remediation tasks; run bulk state or task actions; manage
  routing and transformation rules; inspect or update detector settings; and
  search audit events or shadow-MCP occurrences. JSON body files preserve
  nested oneof actions and rule documents unchanged.

- **`c1i role-mining`: manage role mining from analysis to access profile.**
  Queue organization or personal analyses; search, inspect, and state-change
  suggestions; inspect or replace configuration; inspect runs and analysis
  results; evaluate entitlement selections and cohort users; and create an
  access profile from a cohort. JSON files preserve profile filters and
  entitlement selections unchanged.

- **`c1i entitlements proxy-bindings`: manage public REST entitlement proxy
  bindings.** Get, create, and delete the visibility/tracking link between
  app-scoped source and destination entitlements; the Console's internal
  gRPC-web binding search is intentionally outside this public-API command
  surface, and delegated provisioning remains an explicit separate step.

- `c1i service-principals` (alias `sp`): manage service principals (tenant-owned
  non-human identities). Full CRUD on the principal (`list`, `get`, `create`,
  `update`, `delete`), its client credentials (`credentials list/get/create/
  update/revoke` — the secret is shown once at creation), and its subject
  bindings (`bindings add/list/delete` for function, SSO application, AuthZEN
  server, and edge subjects; a draft API). This surface is not in the public
  OpenAPI spec, so these first-class commands are the way to reach it.

- **Access-token cache cuts audit-log noise.** c1i now caches the OAuth access
  token in the OS keyring when available, with a hardened `0600` file fallback
  on Unix-like headless hosts, and reuses it across invocations until it
  nears expiry. A burst of one-shot commands no longer mints — and logs — a
  `client_credentials` grant each time. Measured live, 12 sequential commands
  drop from 12 authentication events to 1. A cached token the server rejects
  (clock skew, or a revocation) is dropped and re-minted once automatically.
  Opt out with `C1I_NO_TOKEN_CACHE=1`. The cached token is strictly
  shorter-lived than the client secret already stored beside it, so it widens
  no exposure.

### Fixed

- **MCP gateway dry-run safety.** `mcp gateway call` now rejects `--dry-run`
  before it creates a gateway client or sends a request: c1i cannot safely
  preview or suppress a tool's side effects.
- **MCP gateway compound-host routing.** Default gateway URL derivation now
  preserves a compound routing suffix, so `mcp gateway list-tools` and `call`
  reach the live gateway without requiring `--gateway-url`.
- **Current Go toolchain and runtime dependencies.** Release builds now use Go
  1.27.1; the lint gate uses golangci-lint 2.13.2, which supports that
  toolchain. Updated OAuth, terminal, JOSE, and Go runtime dependencies are
  included in the release.
- **Agent runbook discovery.** `docs guide` now lists a concise purpose beside
  every embedded workflow, `docs agents` provides a task-to-guide index, and
  shell completion offers guide names with the same summaries. The README now
  shows the PowerShell loading command. Checks ensure every guide has a summary
  and every embedded cross-reference resolves.
- **C1.ai branding.** Documentation now uses C1.ai for the product and its
  corporate website; technical GitHub, package, distribution, and endpoint
  references retain their existing hosts.
- **Output guidance for agents and scripts.** Prefer `--fields` for known
  fields in JSON read output; use `jq` for filtering, reshaping, aggregation,
  sorting, and values from mutation confirmations.

- **Operational command guidance.** Built-in help now makes tenant URL
  precedence, REST-only dry-run scope, raw API pagination, and public OpenAPI
  endpoint discovery explicit for scripts and agents.

- **Bundle-automation selection safety.** `access-profiles bundle-automation
  run --refs-file` now refuses JSON `null`; pass a JSON array, including `[]`
  for an intentionally empty selection. A null repeated field is unset and
  could otherwise run without the intended restriction.
- **Service-principal and command-discovery documentation.** The create response
  is correctly documented as `.servicePrincipal.id`, and the embedded command
  reference now includes the `findings` and `role-mining` groups.

- **Quick Start, automation, and agent guidance.** The first-run example now
  passes `--url` explicitly on every C1 command and verifies the authenticated
  identity before listing users; a concise workflow for agents and scripts now
  appears before the command reference. It neither relies on an optional
  config-save prompt nor silently targets a different tenant.

- **Credential restrictions and expiry precision.** `service-principals
  credentials create` now rejects an empty `--scoped-role` or `--allow-cidr`
  before it can create an unrestricted credential, and preserves fractional
  seconds in `--expires`.

## [0.7.0] - 2026-09-04

### Upgrading from 0.6.x

Two breaking changes in this release, both narrowing inputs that used to be
silently accepted. A script that relied on either behaviour needs a look.

**Repeatable flags no longer split on commas, and an empty occurrence is a
usage error (exit 2).** Flags like `--user-id`, `--tool-id`, `--config-field`,
`--state`, `--query` and `--header` were comma-split, so `--tool-id a,b` meant
two ids; it now means one id literally named `a,b`. Pass each value as its own
occurrence — `--tool-id a --tool-id b` — the form every help string and
documented example already used. Separately, an empty occurrence (`--user-id
""` from an unset shell variable) is now rejected before the request rather
than dropped: on `apps set-owners`, which replaces the full owner list, that
empty had silently set one owner and exited 0.

**A negative `--limit` or `--page-size` is a usage error (exit 2).** `--limit
-1` had behaved exactly like the documented `--limit 0` — every row, exit 0 —
with nothing able to catch the typo, and a negative `--page-size` cost a round
trip to be refused by the server. Both are now rejected before any request,
naming what `0` does. `0` and positive values are unaffected, and a raw `api
--query page_size=-1` still reaches the server, since `--query` is not this
flag.

### Added

- **`c1i tasks restart`, `reset`, `skip-step`, `process` and
  `update-grant-duration`.** The task action family was five commands wrapping
  thirteen server routes; these add the five whose behaviour could be
  demonstrated. All ten now share one runner — `approve`, `deny`, `comment`,
  `close` and `reassign` each hand-rolled the same request-and-confirm
  sequence, and their help text and dry-run output are unchanged.

  Verified by effect rather than exit code. `restart`, `reset` and `skip-step`
  all rotate the task's current policy step; `restart` and `skip-step` add one
  history entry, `reset` four, because it restarts the policy rather than the
  step. Neither `restart` nor `reset` reopens a closed task — the state stays
  `TASK_STATE_CLOSED`. `process` changes nothing observable on a healthy task;
  the stalled case was not reproduced. `update-grant-duration` lands as
  `grantDuration` on the task, takes a protobuf duration (`3600s`, not `1h`),
  and is refused once the task reaches provisioning with `cannot update grant
  duration for a ticket in a provision step`.

  Which actions a task accepts depends on its state; the rest are refused with
  `action not permitted`. Read the task's own list with
  `c1i api --path /api/v1/tasks/<task-id> --fields actions`.

  Not wrapped: `escalate` could not be demonstrated even with emergency grants
  enabled on the entitlement, `update-request-data` takes a free-form object
  that wants a body-file flag, and `approve-with-step-up` needs a step-up
  transaction id the CLI cannot obtain.

- **`c1i entitlements create`.** Modelling a manually-managed app took three
  raw `api` calls -- resource type, resource, then entitlement -- with the ids
  hand-carried between them. One command now does it, and reuses objects you
  already have: pass `--resource-type-id` to skip the first call, and
  `--resource-id` as well to skip the second. `--owner-id` is set
  inline rather than needing a follow-up call, and `--duration-grant` is a flag
  rather than a hand-written body field.

  On a partial failure nothing is rolled back; the error names what that run
  created, the flags to re-run with, and the create-only flags that retry has
  to drop, so the command it prints is one that works. `--dry-run` previews
  all three requests.

  Empty values are usage errors (exit 2) before anything is sent, rather than
  silent fallbacks: `--owner-id ""` from an unset shell variable would have
  created an ownerless entitlement at exit 0, and an empty
  `--resource-type-display-name`/`--resource-display-name` would have quietly
  reused `--display-name`. Only a `CUSTOM` resource type can repeat on one
  app; the help now says so, quoting the server's own
  `app resource type already exists`.

- **`c1i access-profiles` — list, get and create access profiles**, which the
  API calls request catalogs and routes under `/api/v1/catalogs`.
  `access-profiles list` emits NDJSON and auto-paginates;
  `access-profiles get <access-profile-id>` unwraps the API's
  `requestCatalogView.requestCatalog` envelope so the catalog's own keys are at
  the top level; `access-profiles create --display-name <name>` sends only the flags
  you pass, so the server's defaults apply to the rest. `--published` and
  `--visible-to-everyone` take effect at create time, so a catalog can be
  created already published.

  Three server behaviors the commands account for, each verified live.
  `access-profiles list` rows carry no member count: the list endpoint reports
  `memberCount` as `0` for every catalog while
  `access-profiles get` on the same id answers a real count, and the
  endpoint takes no parameter (only `page_size`/`page_token`) that could
  populate it — so the key is omitted rather than emitted as a zero that reads
  like "no members". A catalog's visibility bindings can only be added once it
  is published: `POST /api/v1/catalogs/{id}/visibility_bindings` on an
  unpublished catalog is a `400`, and so is one on a `--visible-to-everyone`
  catalog; unpublished says `catalog must be published to add an access
  entitlement`, visible-to-everyone says `catalog is visible to everyone, cannot
  add access entitlements`, and the identical call on a catalog published but not
  visible to everyone returns `200`. And
  delete is a soft delete — the catalog leaves `access-profiles list` while
  `access-profiles get` still returns it at exit `0` with `deletedAt` set.

  The sub-resource routes (requestable entitlements, visibility bindings,
  bundle automation) and `access-profiles delete`/`update` are not yet wrapped; reach
  them through `c1i api`.

- **`c1i tasks close` and `c1i tasks reassign`.** An identity can open a task
  it cannot resolve -- `approve` and `deny` fail with `action not permitted`
  when the caller is not on the current policy step, while these two succeed.
  Neither prints a task state: the action endpoints echo the task's state from
  *before* the action. For `close` that state is the opposite of what happened;
  for `reassign`, which leaves the state alone, it is merely uninformative.

### Changed

- **`c1i docs agents` now includes a "Finding things in the docs" workflow.** A
  decision tree pointing agents at the right `docs` command for what they need:
  a product concept via `docs search` then `docs page` for the full page (search
  returns only a truncated snippet plus a `url` to the public docs), an
  endpoint's existence or shape via `docs endpoints --filter` then `docs
  endpoint`, a runbook via `docs guide`, and the raw spec via `docs openapi`.

- **`c1i mcp tools approve` now takes one or more tool ids.** Approving a
  toolset meant one invocation — a fresh process, token and TLS handshake —
  per tool; `approve id1 id2 id3` now does them in a single process. The API
  has no batch approve, so each id is still its own request (one confirmation
  line each, failures don't stop the rest, non-zero exit if any fail), but the
  round-trip and startup cost drops sharply. Backward compatible: a single id
  behaves exactly as before.

- **Fixtures and command documentation now use placeholder identifiers**, and
  a test keeps them that way: it rejects tenant-copied object ids, tenant
  hostnames, and prose naming the tenant an observation came from.
  Placeholders are stable and self-describing; a copied identifier addresses
  nothing the reader owns. Help text states what the API does and leaves the
  supporting measurement in the working notes. Entries already in this
  changelog keep the figures they were written with.

- **BREAKING — repeatable flags no longer split on commas, and an empty
  occurrence is a usage error (exit 2).** Every repeatable string flag
  (`--user-id`, `--to-user-id`, `--tool-id`, `--config-field`, `--state`,
  `--classification`, `--policy-type`, `--exclude-policy-id`, `--query`,
  `--header`) was a pflag `StringSlice`, which CSV-splits each occurrence and
  so destroys an empty one during parsing: `--user-id "" --user-id REAL`
  arrived as `["REAL"]`, too late for any command-level check to see. On
  `apps set-owners`, which replaces the full owner list, an unset shell
  variable silently set one owner and exited 0. They are now `StringArray`,
  registered and read through one shared pair of helpers that reject an empty
  or whitespace-only occurrence before anything is sent. The break: `--flag
  a,b` is now one value, not two — repeat the flag instead (`--flag a --flag
  b`), the form every help string and documented example already used.
- **BREAKING — a negative `--limit` or `--page-size` is now a usage error
  (exit 2)** instead of being accepted or sent. `--limit` never reaches the
  API, so `--limit -1` had silently behaved exactly like the documented
  `--limit 0`: every row, exit 0, with nothing able to catch it. A negative
  `--page-size` had cost a round trip to be refused by the server. Both are
  now rejected before any request, naming what `0` does instead. `0` and
  positive values are unaffected, and a raw `api --query page_size=-1` still
  goes to the server, since `--query` is not this flag.
- **Corrected the `--page-size` documentation.** Its wording invited
  over-generalising one tenant's measurements, one behavior was undocumented
  outright, and `cmd/agents.md` covered none of it:
  - The ~5-row floor is not universal: `policies list` floors at 6 and
    `mcp servers catalog list` has no floor.
  - A value over the max is not rejected. c1i clamps it and sends the max, so
    an oversized batch silently shrinks.
  - `--page-size 0` means the server's default of 25, and those rows may then
    overshoot like any other size. Verified on six endpoints: `--page-size 0`
    returns exactly what `--page-size 25` returns on each.

  How far a page overshoots varies per endpoint and per size, so no figure in
  these docs should be read as a limit. `--limit N` remains exact — it is
  enforced client-side per row, even when a page overshoots.

  `c1i docs agents` documented none of this and now covers it, with a test
  pinning that section.

### Fixed

- **`c1i docs search` help now states it has no true no-match.** The search is
  semantic (Mintlify nearest-neighbour) with no relevance threshold, so every
  query returns up to 10 plausible-looking hits — a nonsense query included.
  The upstream returns no score to surface, so the help and `docs agents` now
  say plainly that a returned hit is not proof a concept exists (and an
  unexpected result is not proof it is absent); use `docs endpoints --filter`,
  which has a real no-match, to check whether an endpoint exists.

- **`c1i docs agents` no longer implies `apps get`'s empty `appOwners` will
  fill if you wait.** Use `c1i apps owners <app-id>`. The same guidance in
  `apps set-owners --help` is unchanged.

- **`c1i --url` rejects a malformed host instead of building a nonsense base
  URL.** Inputs like `https://`, `//`, `://host`, or a host with an embedded
  space or control character were accepted and turned into a base URL such as
  `https://https://` that only failed later, far from the input. They now fail
  at parse time with a usage error (exit 2): a host must be non-empty and free
  of spaces, control characters, and `/`.

- **`c1i auth login` under a redirect no longer treats `/dev/null` as a
  terminal.** Terminal detection now uses the TTY ioctl rather than the
  character-device bit (which `/dev/null` also sets), so a non-interactive
  `auth login` with no URL configured returns the "url is required" usage
  error instead of trying to prompt.

- **`c1i auth login --help` now surfaces the mixed-case-`--url` re-login
  remedy.** A credential stored by a pre-v0.4.0 build under a mixed-case
  keychain key is no longer found (the key is lower-cased since v0.4.0);
  re-running `auth login` re-stores it. The behavior and remedy shipped in
  v0.4.0 — this only adds the pointer at the point of use.

## [0.6.0] - 2026-08-27

### Upgrading from 0.5.x

> v0.5.1-rc.1 and v0.5.2 were published without separate changelog headings;
> their user-visible fix is folded into this section.

**Typed `get` commands now print the resource, not the API's envelope.** This
is the breaking change in this release. `apps get <id>` emitted
`{"app":{"id":…}}` and now emits `{"id":…}`, so `jq -r .id` returns the id
where it previously returned `null` — the reason for the change. Anything
reading *through* the wrapper must drop that hop: `.app.id` becomes `.id`,
`.userView.user.id` becomes `.id`, and `--fields function.id` becomes
`--fields id`. Nothing is lost — every key the envelope carried beside the
resource, `expanded` included, is now a top-level sibling. Two things
deliberately did **not** change: mutation output (`apps create` still returns
`{"app":…}`, so `.app.id` is still right there) and `c1i api`, which is a raw
passthrough. One asymmetry to know: `mcp servers get` has no `id` field at all
— its identity is `connectorId` — so read `.connectorId` there.

Two exit codes also changed. Both are narrower failures that previously
reported success or a generic error, so a script that branched on them needs a
look:

- `auth whoami` on a `200` carrying no usable identity (`null`, `{}`, or an
  all-null identity) now exits **6** ("C1 failed") instead of **0**. A body
  that is not a JSON object at all — truncated, empty, an array, a scalar —
  also moves from the generic **1** to **6**.
- A `--fields` spec naming a wrapper key now **exits 2** rather than
  returning less. 0.5.x documented `--fields function.id` as supported, and
  `--fields userView`/`app`/`taskView` resolved; against unwrapped output they
  match nothing, which is already a usage error. Migrate to the unqualified
  name (`--fields id`).
- No other exit code moves. `c1i api`'s new partial-result warning goes to
  **stderr** only; stdout is byte-for-byte unchanged, so a parser reading
  stdout is unaffected. A caller folding stderr into stdout with `2>&1` will
  see the new line.

### Added

- **`c1i api` now warns when it discards a pagination cursor.** A bare `api`
  call emits one page and exits 0, so a partial result was indistinguishable
  from a complete one -- unlike every first-class list command, which
  auto-paginates. When a response carries a non-empty `nextPageToken` and
  `--paginate` was not passed, `api` now prints a warning to stderr naming
  `--paginate` and noting that it emits NDJSON rows rather than a single JSON
  object. stdout is unchanged, so parsers are unaffected. An empty or absent
  token means a complete result and stays silent. Note the warning reports a
  partial result, not "the first page": `--query page_token=...` makes it a
  later one. `--paginate` is offered rather than promised -- on an endpoint
  whose cursor never advances it aborts with the existing stuck-cursor error,
  which is still better than the silent truncation it replaces.

- **`auth whoami` now reports the tenant it resolved, machine-readably.**
  Two client-resolved keys join its JSON summary (and its `--verbose` dump):
  `tenant`, the base URL this invocation resolved, and `tenantSource`, where
  that URL came from (`flag`, `env`, or `config`). Before this, the resolved
  tenant was readable only from `auth status`'s prose or from the stderr
  warning that fires *only* when the URL came from `~/.c1i.yaml` -- never for
  `--url` or `C1I_URL` -- so no machine-readable signal existed on the two
  explicit paths, and toolkits that gate writes on "confirm the tenant first"
  had to `sed` that warning line. `c1i auth whoami --url <tenant> --fields
  tenant` is now the check. The keys are emitted only after the credentials
  are proven against that tenant, so an auth failure still exits 3 with no
  tenant rather than naming a target the caller cannot reach; `tenant` is
  always the client-resolved URL, including under `--verbose`, so the check
  reads the same in either mode. `auth status`'s text output is unchanged --
  anything parsing it keeps working -- and no `--json` flag was added to it,
  since a second JSON surface for the same fact is exactly the duplication
  that drifts. Docs updated: `cmd/agents.md`, `README.md`, `cmd/docs_guide.go`.

- **`step_kinds` on `policies list` / `policies search` rows.** Nothing in a
  policy row could tell an auto-approval policy from an approval gate: on a
  live tenant both are `POLICY_TYPE_GRANT`, `system_builtin`, `step_count: 1`,
  `rule_count: 0`. Callers that needed the tenant's auto-approval grant policy
  had to match on the English display name -- not portable, since one tenant
  spells it "Auto-approval" and the next "Auto approval" -- or pay an N+1
  `policies get` per policy. The discriminator was in the list response all
  along (`policySteps.grant.steps[0]` is `accept` vs `approval`); the row
  builder counted the steps and dropped their kinds. Rows now also carry
  `step_kinds`, naming each step's kind in order -- one of `approval`,
  `provision`, `accept`, `reject`, `wait`, `form`, `action`, the seven the
  policy schema declares, with an unrecognized name passed through as itself
  so a kind added later needs no CLI change. So
  `c1i policies list | jq -c 'select(.policy_type=="POLICY_TYPE_GRANT" and
  .system_builtin and .step_kinds==["accept"] and .baseline_policy_id==null)'`
  identifies it with no extra request.

  The `.baseline_policy_id==null` clause states an intent rather than changing
  the result. A row with a non-null `baseline_policy_id` has no baseline of
  its own -- the schema makes the two mutually exclusive -- so its
  `step_kinds` is `[]` and the `==["accept"]` test already excludes it. The
  clause is there to say that exclusion is deliberate, and to keep the recipe
  correct if `step_kinds` ever starts reporting a delegated sequence.

  Delegating policies are not covered by that one-liner, so find them
  separately and follow the reference:

  ```
  c1i policies list | jq -c 'select(.baseline_policy_id) |
    {id, display_name, baseline_policy_id}'
  ```

  Then re-select the target out of the same listing and apply the baseline
  test to it, walking until `baseline_policy_id` comes back `null`; the schema
  bounds these chains at depth 5, so this terminates:

  ```
  c1i policies list | jq -c 'select(.id=="<baseline-policy-id>")'
  ```

  Follow the reference through `list`, not `policies get`: `get` is a verbatim
  passthrough of the API object, so it carries `policySteps` and
  `baselinePolicyId` and neither of the derived keys the test above reads.
  Applying that test to a `get` would silently match nothing.

  `step_kinds` describes the **baseline** step sequence -- the one that runs
  when no conditional rule matches. `policySteps` is not a map of phases: one
  entry is the baseline, keyed by the lowercased policy type, and any others
  have opaque UUID keys that the `rules` array routes to conditionally. Only
  one sequence ever executes, so reporting them together would describe a run
  that never happens. `step_count` is unchanged -- it still counts every step
  in every sequence -- so the two legitimately differ on a policy with
  conditional routing; `rule_count > 0` is the signal that alternative
  sequences exist. `step_kinds` is always a JSON array (`[]`, never `null`);
  a step whose kind cannot be read is reported as `"unknown"`, and a policy
  with no baseline entry reports `[]`, so a selector fails closed either way.

  Rows also gain `baseline_policy_id` (`null` when unset, following
  `deleted_at`). On a `POLICY_REFERENCES_POLICY` tenant a policy may delegate
  its baseline to another policy instead of holding one, which the schema
  makes mutually exclusive with a baseline entry -- so `step_kinds` is `[]`
  for a perfectly healthy policy, and `rule_count` does not distinguish it
  (it is 0 unless conditional rules are also configured). Without this key
  such a row is indistinguishable from a broken one, which is why the recipe
  above tests it rather than leaving the reader to notice. Verified against a
  live tenant that accepts `baselinePolicyId`.

- **`grants list --wait`, with `--wait-stable`, `--wait-min` and
  `--wait-timeout`.** Grant provisioning is asynchronous, so a read taken right
  after a grant or revoke can catch the set mid-change. `--wait` re-reads every
  page every 5s until the same grants come back `--wait-stable` times in a row
  (default 3, minimum 2), then prints that settled set; progress goes to
  stderr, so stdout stays pure NDJSON. `--wait-timeout` (default 4m) bounds the
  whole wait. The 5s poll interval is fixed and not a flag, so `--wait-stable`
  and `--wait-timeout` are the tunable parts; a `--wait-stable` that cannot fit
  inside `--wait-timeout` is rejected up front rather than left to time out.
  `--wait` is also rejected with `--page-token`, since a pinned cursor is not a
  stable set.

  `--wait-min` sets a floor on how many grants must be present before the wait
  can settle (default `0` = today's behavior). It exists because an empty
  result is perfectly stable: a filter matching nothing settles at the first
  opportunity, roughly 10s at the defaults, and exits `0` with zero rows. Run
  right after a grant -- the workflow `--wait` advertises -- that reads as "it
  did not happen" when the truth is "not yet", since provisioning runs about a
  minute. The default stays `0` because empty-and-stable is the *correct*
  answer when waiting for a revoke; `--wait-min 1` is how you say which of the
  two you meant.

  `--wait-stable` defaults to 3, not 2, deliberately. Two equal reads cannot be
  told apart from a pause mid-change. The case that motivated it is reported
  from the field rather than measured here: MCP tool discovery streams
  (0 -> 40 -> 101 with pauses between batches), so a presence check -- "at
  least one row exists" -- approved 20 of 28 tools and reported success. Three
  is still a heuristic, not a proof: raise `--wait-stable` past the longest
  mid-stream pause you have actually seen, remembering that `n` reads span
  `(n-1)` five-second intervals.

  Two behaviors worth knowing before scripting against it. `--wait` settles on
  the WHOLE matching set, so it fetches every page on every poll regardless of
  `--limit`; `--limit` only truncates what is finally printed. And a server
  that re-issues one `nextPageToken` forever is now an error ("API returned the
  same nextPageToken twice in a row..."), exit 1, matching the guard
  `api --paginate` already carried -- without it each poll would become a
  request storm bounded only by `--wait-timeout`, then blame provisioning for
  the timeout.

- **`apps owners`, `apps add-owner`, and `apps remove-owner`.** `apps get`'s
  `appOwners` field was empty on every app checked, while `GET .../owners`
  returns the owners `apps set-owners` had already written, but reading
  it meant hand-rolling `c1i api --path=...`, and adding a single owner meant
  a read-modify-write through `set-owners` -- which PUTs the full list and can
  silently drop a concurrent change. `apps owners <app-id>` lists owners
  (NDJSON, auto-paginated); `apps add-owner <user-id> --app-id <id>` and
  `apps remove-owner <user-id> --app-id <id>` change one owner at a time via
  POST/DELETE `.../owners/{user_id}`, so they do not read-modify-write the
  list the way `set-owners` does. Both writes honor `--dry-run`; `apps owners`
  is a read, so the flag is a no-op there. Owner writes remain asynchronous:
  45-150s to show up in `apps owners`, measured across `set-owners`,
  `add-owner`, `remove-owner` and the owner `apps create` assigns (the
  narrower 96-129s below is `set-owners` alone).

### Changed

- **BREAKING: every typed `get` now prints the resource itself, not the API's
  wrapper object.** Before, `apps get <id>` printed
  `{"app":{"id":"…",…}}` and `users get <id>` printed
  `{"userView":{"user":{"id":"…",…},…},"expanded":[…]}`, so `jq -r .id`
  returned `null` at exit 0 on all twelve of them, while every `list` row
  already exposed a flat `.id`. The resource's own fields are now at the top
  level: `jq -r .id` works, and `--fields id` yields `{"id":"…"}` instead of
  rebuilding the wrapper as `{"app":{"id":"…"}}`. **Anyone reading `.app.id`,
  `.userView.user.id`, `.policy.id`, `.taskView.task.id`,
  `.appEntitlementView.appEntitlement.id`, `.mcpServer.connectorId`,
  `.tool.id`, `.profile.id`, `.catalogEntry.id`, `.automation.id`,
  `.function.id` must now read `.id` (`.connectorId` for `mcp servers get`,
  whose resource has no `id` field at all).** Affected:
  `apps|policies|automations|functions|users|requests|entitlements get`,
  `mcp servers get`, `mcp tools get`, `mcp toolsets get`,
  `mcp toolsets get-by-entitlement`, `mcp servers catalog get`. Nothing is
  dropped: everything the envelope carried beside the resource -- `expanded`
  on the three `*View` responses, plus their `objectPermissions`, `userId`,
  and `*Path` keys -- is preserved as a top-level sibling, so
  `.expanded` is now read at the top level too. Naming a wrapper key in
  `--fields` is correspondingly gone: `users get <id> --fields userView` is now
  a zero-match usage error (exit 2), because that key is no longer in the
  output. An unrecognized response shape is passed through unchanged rather
  than partially unwrapped. Mutation output is unaffected: `apps create` still
  answers under an `app` key, so `jq -r .app.id` remains correct there.

- **`--page-size` now says it is a request, not a promise, and every list
  command says it the same way.** Measured against a live tenant, one page of
  `apps list --page-size 10` returned 23 rows, `--page-size 25` returned 42,
  and `policies list --page-size 10` returned 12; `--page-size 1` returned 5
  rows on seven of the nine endpoints whose collection was large enough to
  show a floor at all (`policies list` floors at 6 instead, and
  `mcp servers catalog list` has no floor -- it returned 1), and
  `--page-size 0` made the server substitute its own default page size of 25,
  the row count then following that endpoint's own overshoot -- on `apps list`
  the same 42 rows `--page-size 25` returned. Five commands --
  `users list`, `tasks list`, `entitlements list`, `requests list`,
  `accounts list` -- returned exactly what was asked at every size tested from
  the floor of 5 up, whenever the collection held that many rows. So the
  overshoot is per-endpoint and the flag guarantees nothing either way.
  `--limit` was exact everywhere. The help text said only
  `Results per page (max 100)` and gave no warning.
  All 27 files registered `--page-size` and `--page-token` by hand (`--limit`
  already had `addLimitFlag`), and the wording had already drifted into five
  variants. The registrations now go through one registrar in `cmd/flags.go`
  (`addPaginationFlags`, `addPaginationFlagsWithMax`) and the caveat is stated
  once. Per-endpoint ceilings are unchanged but no longer restated in two
  unrelated places: the `mcp tools history` / `mcp bindings history` ceiling of
  200 is real (`page_size=201` 400s with `value must be inside range [0, 200]`,
  200 does not), and the help text and the clamp now read it from one value
  instead of a literal in the flag description and a second literal in a
  per-command clamp function. `--page-token`'s description also states what it
  already did: supplying it fetches exactly one page.
  Five guards in `cmd/pagination_flags_test.go` fail the build if a command
  registers a pagination flag outside the registrar, if the trio is
  incomplete, if the caveat text goes missing, if a command's advertised max
  stops matching the one it enforces, or if either history command's 200
  ceiling is dropped to the default 100.

- **The `--wait` poll loop is now one shared primitive (`cmd/wait.go`).** It
  was written for `apps set-owners` and was the only polling loop in `cmd/`;
  it is now `runWait(cmd, waitOp{...})` with a pluggable `Done` predicate, plus
  `addWaitFlags` so `--wait`/`--wait-timeout` are declared identically
  everywhere. `apps set-owners` behavior and output are unchanged -- its
  `appOwners` wording was corrected separately, see Fixed below.

  Two predicates ship: `untilPresent` (what `set-owners` always did -- every
  requested id has shown up) and `untilStable` (the polled value held steady
  across N consecutive reads), which presence-waiting cannot express and which
  `grants list --wait` uses.

- **The `request-access` guide's Verify step now waits instead of telling you
  to.** `c1i docs guide request-access` handed an agent a bare `grants list`
  plus prose about re-running it in a minute or two -- exactly the poll-by-hand
  workflow `--wait` replaces, and exactly the case where an empty read is
  mistaken for a denial. It now shows `--wait --wait-min 1` after a grant and
  says which exit code means what.

  The revoke direction is documented, not solved. `--wait` settles on whatever
  is steady, and a grant that has not been deprovisioned yet is perfectly
  steady, so exit 0 can still list the row -- meaning "not yet, re-run", not
  "the revoke failed". `--wait-min` is a floor and cannot express a ceiling,
  and the guide now says so rather than implying a bare `--wait` waits *for*
  empty.

### Fixed

- **Flags that shipped undocumented are now documented, and a guard keeps it
  that way.** Six flags were reachable from `--help` but named in neither
  README.md nor `cmd/agents.md`: `apps set-owners --wait`/`--wait-timeout`,
  `auth token --json`, `mcp servers register --token-sharing`/
  `--source-app-id`, and `completion --no-descriptions`. An agent that can't
  find a flag rebuilds it by hand -- a hand-rolled pagination loop where
  `--paginate` would have done, a hand-rolled MCP registration where
  `--tool-prefix` would have. All six are now documented.
  `cmd/agents.md` also gained a "Global flags" section: the
  agent-facing index named only three of the six persistent flags, leaving
  `--debug`, `--max-retries`, and `--error-format` discoverable from the
  README alone. It now also points at `--list-key` and `--allow-delete-body`
  next to the `c1i api` conventions they apply to.

  `TestEveryFlagIsDocumented` (`cmd/flag_docs_coverage_test.go`) fails CI on
  any long flag absent from both docs, and
  `TestGlobalFlagsDocumentedInAgentsDoc` holds the persistent flags to both.
  Matching is boundary-anchored, so `--wait` is not satisfied by a doc that
  only mentions `--wait-timeout`. The exemption map is empty.

- **`cmd/agents.md` no longer tells agents that `mcp gateway` ignores
  `--debug`/`--max-retries` or follows redirects unguarded.** Both were false.
  `cmd/mcp_gateway.go` threads both flags into the gateway's bearer mint and
  its JSON-RPC calls, and `mcpgateway` is built on the shared
  `internal/transport`, which applies the empty-path and redirect guards
  unconditionally. The cost of the first one was concrete: an agent debugging a
  hanging `mcp gateway call` would read the doc and never try the one flag that
  shows where it stopped. `CLAUDE.md`'s "both are currently silently inert on
  the packages that issue their own HTTP" was the stale source of the claim and
  is corrected too.

- **`auth token`'s help no longer claims the token is "audience-scoped to the
  C1 API host".** The CLI neither requests nor observes that: the token request
  sends only `client_id`, `grant_type`, `client_assertion_type` and
  `client_assertion` (no `audience`, no `resource`), and nothing decodes the
  returned token. The only `aud` in the tree is on the client-assertion JWT
  sent *to* the token endpoint. Dropped from the README too.

- **The `--debug`/`--max-retries` scope exception is documented in all four
  docs, and guarded.** The fetching `docs` subcommands (`docs search`,
  `docs page`, `docs openapi`, `docs endpoints`, `docs endpoint`) call
  `http.DefaultClient` directly instead of `internal/transport`, so both flags
  are inert there and no path or redirect guard applies. README.md, CLAUDE.md
  and `.claude/commands/c1i.md` all stated the opposite as an unqualified
  universal -- README's was the strongest ("everywhere the CLI sends HTTP").
  An agent debugging an empty `docs search` would run `--debug`, see no trace,
  and conclude no request was sent. `cmd/agents.md` also now records that these
  five don't share one host: three fetch `conductorone.com` (cached 24h, so a
  run can return rows without sending a request at all) while `docs search` and
  `docs page` call a third party, `api.mintlify.com`.

  `TestFlagScopeExceptionDocumented` fails CI when any of the four documents
  mentions either flag without carving out the exception;
  `TestDocumentedFlagScopeExceptionIsStillReal` pins the exception to the code,
  failing in both directions -- if a file starts sending HTTP outside
  `internal/transport`, or if these stop and the carve-outs go stale. It parses
  the AST rather than grepping one spelling, so `http.Get`/`Post`/`Head`/
  `PostForm` and an `http.Client` constructed any idiomatic way (composite
  literal, `new()`, a value var or struct field) all count, while a
  `*http.Client` parameter correctly does not. It walks the whole repo rather
  than `cmd/` alone -- `internal/` is the likelier home for the next one --
  skipping `.claude/`, since the worktrees gitignored above would otherwise
  make it fail locally while passing in CI.

- **`apps create` and `apps delete` are in the README.** Both shipped without
  ever being listed in the Apps section, so the only way to find them was
  `--help`. Documented alongside their neighbours, including that `apps create`
  auto-assigns the caller as an owner and returns the new app under an `app`
  key, and that `apps delete` marks the app with `deletedAt` rather than
  erasing it. `apps delete`'s own help text claimed its endpoint was absent
  from the OpenAPI spec; it is published (`DELETE /api/v1/apps/{id}`, operation
  `c1.api.app.v1.Apps.Delete`), so that sentence is gone from the help too.

- **`auth whoami` no longer reports success on a 200 that carries no usable
  identity.** `null`, `{}`, and `{"userId":null,"principleId":null}` all
  decode without error, so each was accepted as a valid response: the summary
  printed with its identity fields null (`userId: null`) and exited 0 -- a
  pre-write check reading "confirmed" off a response that proves nothing.
  All three are now a `nonJSONResponseError` (exit 6, "C1 failed") in both
  output modes, and so is a body that isn't a JSON object at all (a
  truncated, empty, array, or scalar body), which previously fell through a
  bare `fmt.Errorf` to the generic exit 1. The check is deliberately
  permissive about *which* id is present -- either `userId` or `principleId`
  is enough, since a service principal can carry `principleId` alone.

- **`apps set-owners` no longer claims new owners appear in `apps get`'s
  `appOwners` field.** Measured against a live tenant, `appOwners` was empty
  on every app checked -- all 47, spanning 45 connector-managed apps across
  three access models plus apps created for the test -- while 46 of those 47
  had owners in `GET .../ownerids`. That read -- the one that does converge --
  takes 96-129s across four converged writes -- a fifth was still pending at
  108s -- not the previously documented ~60-90s.
  Updated the command's help text and success message, `cmd/docs_guide.go`,
  and `cmd/agents.md` to drop the `appOwners` claim and point at the owner
  reads that do work (`apps owners`, added above; `ownerids` in the
  `set-owners` help, which is the read `--wait` polls).
- **`policies --help` no longer lists `provision` among the step types
  `create`/`update` accept.** Its `Long` said "six usable types (approval,
  provision, accept, reject, wait, form)", but `validatePolicySteps` refuses a
  `provision` step outright, at exit 2:
  `a "provision" step is never allowed in a policy body — it's read-only and server-computed`.
  Someone reading the old text could have built a policy body around a step
  type the CLI rejects before the request is even sent. `Long` now gives the
  schema's seven for the read side and names the two the write path rejects,
  rather than asserting a count of what it accepts. The other rejection, also
  re-confirmed live at exit 2, is
  `an "action" step is not supported by create/update yet`.
  Both refusals are raw-string literals, so the line a user pastes from their
  terminal greps straight back to the check that emitted it.

  Re-measured while extracting the shared wait primitive: the help text now
  states the discriminating half of the observation rather than just the
  coverage -- `appOwners` was `[]` on all 46 apps *including the 45 that
  `GET .../ownerids` reported owners for*, so an empty `appOwners` is not
  evidence an app has no owners.

- **`.claude/worktrees/` is gitignored.** Agent worktrees land there, and
  untracked they stamped every local build `+dirty` -- a string that reaches
  the wire in the user-agent and the MCP gateway handshake's
  `clientInfo.version` -- and a `git add -A` would have committed one as a
  gitlink (mode 160000), an embedded-repo pointer no clone can resolve.

## [0.5.0] - 2026-08-21

### Added

- **`functions usage` gained `--page-size`, `--page-token`, and `--limit`.**
  It already auto-paginated through every automation but had no way to opt
  out, unlike every other auto-paginating command. It now follows the same
  pattern as `functions commits`.

- **`deleted_at` on more list rows.** `apps`, `entitlements`, `connectors`,
  `functions`, `mcp tools`, and `mcp toolsets` list rows now carry
  `deleted_at`, and `grants list` carries `entitlement_deleted_at` and
  `app_user_deleted_at` for the objects behind a grant. The response structs
  did not declare the field at all, so the CLI was discarding what the API
  sent.

  For the six primary listings this is forward-looking rather than immediately
  useful: those endpoints exclude soft-deleted records, so the value is `null`
  in practice and there is no flag to request deleted rows. It matters on
  `grants list`, where a grant outlives the entitlement or account it points at
  — so `jq 'select(.entitlement_deleted_at)'` finds grants whose backing object
  is gone.

- **Every command now warns to stderr which tenant it's targeting when the
  URL came from `~/.c1i.yaml`.** Nothing on the command line names the
  config file, so a stale entry there used to send a command to the wrong
  tenant with no visible sign — this is the fall-through step in the
  incident that motivated this change: an agent exported `C1I_URL` in one
  shell call, lost it in the next, and silently got results from whatever
  tenant `~/.c1i.yaml` named. `--url` and `C1I_URL` don't print this warning
  — both are an explicit choice for that invocation, and warning on every
  normal `C1I_URL` use would just train people to stop reading it. The
  warning is stderr-only (stdout stays clean NDJSON/JSON) and prints once
  per invocation, not once per request in a paginated list.

### Changed

- **BREAKING — the external MCP server URL flag is now `--server-url`, not
  `--url`.** On `mcp servers register`, `mcp servers test-connection`, and
  `mcp servers update-credentials`, the local `--url` flag shadowed the global
  persistent `--url`, so on exactly those three commands there was no flag that
  could select the tenant — it had to come from `C1I_URL` or `~/.c1i.yaml`, and
  a `--url` intended as the tenant was silently sent as the external server's
  address instead. The three now take `--server-url` for the external server,
  and the global `--url` selects the tenant there as it does everywhere else.
  The `externalConfig` JSON field is still `url`, so `--external-config-file`
  payloads and `--print-config-template` output are unchanged.

- **BREAKING — `mcp servers search` no longer reports `tool_count: 0` when
  `--tool-state` is omitted.** The API only computes a per-server tool count
  when the request carries a `tool_state` filter; a filterless request never
  runs the count and leaves the field at its unset zero value. The CLI was
  surfacing that unset zero as `tool_count: 0`, indistinguishable from a
  server that genuinely has none — live-verified on a server with 729 tools
  (47 approved, 664 pending, 18 removed) that reported `tool_count: 0` by
  default and the correct `47` with `--tool-state approved`. `tool_count` is
  now omitted entirely unless `--tool-state` is passed; a `jq 'select(.tool_count
  == 0)'` pipeline no longer matches every filterless row regardless of how
  many tools a server actually has. Passing `--tool-state` is unaffected,
  including a genuine 0 for a state with no matching tools.

- **BREAKING — no `--url`, `C1I_URL`, or `~/.c1i.yaml` at all now exits `2`
  (usage), not `1` (generic).** A missing URL is a missing required argument,
  the same class of problem `requireNonEmpty` already maps to `2` for a
  missing flag — this path returned a bare error instead of the `usageError`
  wrapper, so it fell through to `1`. Message text is unchanged, only the
  exit code.

- **BREAKING — a wide sweep of bad-flags/args conditions now exits `2`
  (usage) instead of `1` (generic), and every 4xx API status other than
  401/403/404/408/429/499 now exits `2` instead of `1`.** Both are the same
  underlying defect: a bare `fmt.Errorf` (or an unlisted HTTP status)
  falling through `cmd/errors.go`'s `exitCode()` to the generic code instead
  of the documented usage one. Affected commands include `auth login`
  (`--client-id` without `--client-secret`, no URL configured at all),
  `api` (malformed `--body`/`--body-file` JSON), `functions list`
  (`--published-only`/`--draft-only`), `mcp bindings
  create|delete|by-tools|history` (empty/conflicting `--tool-id`/
  `--toolset-id`), `mcp servers update|update-credentials|test-connection`
  and `mcp toolsets update` (nothing to update, an invalid `--type`/`--auth`,
  a missing config, mutually exclusive config flags), `mcp tools approve
  --state removed`, `mcp gateway list-tools|call` (an underivable gateway
  URL), `docs endpoint` (an unknown path), and the "could not determine the
  current user/policy step, pass the flag explicitly" guards in `requests
  create-grant|create-revoke|list`, `tasks list --assigned-to-me`, and `tasks
  approve`. The 4xx rule is a status-range check (`400 <= code < 500`, minus
  the five already-classified codes), not a per-status list, so it also
  covers 409/413/414/422 and any future status the API adds without another
  code change.

  `408` and `499` are carved out of the range rather than swept in: both mean
  the request ended without the caller having done anything wrong, so
  neither is a usage error (`2`); and neither is evidence that C1 itself
  failed, so neither is `6` either — both fall to the generic `1` instead.
  This API has been observed to produce both, from different error paths.
  `425` has no such observation behind it and stays in the usage range on
  that basis, not by omission. Neither `408` nor `499` can be forced
  deterministically against the live API, so both are proven by unit test
  only. Message text is unchanged everywhere; only the exit code.

- **BREAKING — more list rows emit real JSON numbers and `null`, not strings.**
  The same fix as the earlier stringified-values change, applied to the fields
  it missed. `apps list`'s `user_count` and `entitlements list`'s `grant_count`
  were quoted strings, and `jq` orders every string above every number, so
  `select(.grant_count > 5)` matched **every** row — 3000 of 3000 on one
  tenant, where 146 qualify. They are now numbers. Absent values that came out
  as `""` are now `null`: `grants list`'s `deprovision_at`, `automations
  list`'s `last_executed_at`, `automations executions list`'s `completed_at`,
  `functions list`'s `published_commit_id`, and `mcp servers connections
  list`'s `connected_at`, `authorized_as_email`, and `authorized_as_name`. `""`
  is truthy in `jq`, so a presence filter over those matched every row too —
  579 of 579 grants, none of which had one set.

  Key names and ordering are unchanged; only value types. A consumer comparing
  these against strings, or testing an absent value with `== ""`, must switch
  to the native types — and note that `jq -r` now prints `null` where it
  printed an empty line.

- **BREAKING — a list row (or `api --paginate` item) whose `--fields`/
  `C1I_FIELDS` projection matches nothing is no longer printed.** Each row was
  projected independently as it streamed, so a bogus field name still wrote
  one `{}` per row before the whole-result zero-match check (further down the
  pipeline) turned it into exit `2` — a consumer piping stdout without
  checking the exit code saw only syntactically valid, semantically empty
  JSON and no signal anything was wrong; live-verified as 46 lines of `{}`
  from `apps list --fields <typo>`, still exit `2`. A row that projects to
  `{}` is now skipped instead of written; the zero-match exit `2` is
  unchanged (stdout is simply empty when nothing matched anywhere), and a
  field present on only some rows now prints only the rows where it's
  actually present. A consumer counting output lines for a sparse `--fields`
  spec will see fewer lines than before.

  `--limit` now also counts rows actually **written**, not rows scanned, so
  it composes correctly with a sparse `--fields`: previously a filtered-out
  (skipped) row still counted against `--limit`, so `--limit N` combined
  with a sparse field could stop pagination having written fewer than `N`
  lines, or before a later page's real matches were ever fetched —
  live-verified as `tasks list --fields outcome --limit 5` returning only 4
  lines pre-fix, 5 post-fix. Combining `--limit` with a sparse `--fields`
  may now fetch further pages than before, since more pages can be needed
  to actually reach `limit` written rows; `--limit` alone, or `--fields`
  alone, is unaffected.

  The per-page request size stays at the requested `--page-size` throughout
  such a scan; it no longer collapses toward `--limit` (as small as a
  handful of rows per request instead of the intended page size) just
  because matches are sparse — that collapse would have made the "fetch
  more pages" tradeoff above far more expensive than it needs to be, turning
  a few full-sized pages into many mostly-wasted small ones.

  **Worst case, worth knowing plainly: a `--fields` spec that matches
  nothing at all, combined with `--limit`, scans the collection to
  completion before erroring** — there is no way to know "nothing ever
  matched" short of exhausting it, and a typo is the ordinary way to reach
  this case. Live-measured: `tasks list --fields <typo> --limit 2 --debug`
  made 193 requests and scanned ~9,650 rows over ~41s before exiting `2`
  on this tenant; on `entitlements list` (~35,000 rows here) that's
  minutes. This is not a new failure mode `--fields` introduces — it's the
  same rule `accounts list --unmapped-only` and `functions usage` already
  have for their own client-side filtering (documented in `cmd/agents.md`):
  a filter applied after the fetch can't bound the work when nothing
  matches, no matter what `--limit` says. `--fields`/`--limit` now simply
  joins that existing, documented behavior rather than being a special
  case. No cap or first-page validation was added for this — the latter
  would false-error on a legitimately sparse (but real) field.

- **`functions source --out-dir` writes files `0600` instead of `0644`**, and
  the directory `0700` instead of `0755` — now including a pre-existing
  directory, not just one this command creates. Fetched function source is
  developer-authored code, and code commonly inlines credentials — API keys,
  webhook secrets, third-party tokens. The CLI cannot tell whether a given
  function's source does, so it no longer writes it group- or world-readable.
  `0700` rather than a looser `0750`: the files inside are already `0600`, so
  group `r-x` on the directory buys nothing against this threat model — a
  group member could never read file content, only list filenames (which can
  themselves be informative, e.g. `stripe-webhook-secret.ts`) and stat
  metadata. `--out-dir` pointed at an existing, more permissive directory
  (e.g. a script's own prior `mkdir dir && chmod 777 dir`) is tightened,
  with a warning to stderr naming the old mode — never silently, and never
  loosened if it was already stricter than `0700`. Any setuid/setgid/sticky
  bit on the directory is stripped outright rather than preserved, even if
  the permission bits alone didn't need tightening: at `0700` there is no
  group or other access left, so none of the three bits have any effect to
  preserve. Anyone relying on the old modes, or on that directory staying
  wide open, will need to widen it back deliberately after running this
  command.

### Fixed

- **`c1i completion <unknown-shell>` printed help and exited `0`** instead of
  failing. It now exits `2`. Cobra creates the `completion` command lazily while
  executing, which was after this CLI stamps its unknown-subcommand guards onto
  the tree — so that one command never got them. `eval "$(c1i completion
  $SHELL)"` with an unset or misspelled `$SHELL` silently evaluated help text
  instead of erroring.

- **`c1i docs agents` rendered a doubled `v` in its header**, e.g.
  `(vv0.4.1-...)`. The template read `(v{{VERSION}})`, but `Version` (from
  `debug.ReadBuildInfo()`) already carries its own leading `v`. Cosmetic, but
  `cmd/agents.md` is `go:embed`-ed, so it shipped inside every binary.

- **`--debug` and `--max-retries` were silently inert on `mcp gateway`
  commands, and `c1i auth login` had no request timeout at all.** `mcp
  gateway list-tools --debug` (and `call`) now trace like every REST command;
  `--max-retries` now retries a 429 from the gateway (5xx/transport failures
  still don't retry a JSON-RPC call, since it isn't safe to assume one had no
  side effect); and a hung auth host can no longer hang `auth login` forever.
  All of the device-flow requests `auth login` makes now also send the CLI's
  user-agent and are covered by the same empty-path and redirect-trust-scope
  guards a REST command gets.

- **Every authenticated command's token mint and refresh now retries a
  429**, where it previously failed immediately as a not-authenticated
  error. This is the client_credentials request `newClient` makes on every
  command's first call and on token expiry, not just `auth login`/`auth
  token` — the retry lives in the shared transport those share, so the
  blast radius is every command, not the handful that talk to the token
  endpoint directly. This closes a real gap against README's own
  claim that 429 is retried "for every command": before this
  release that was false for the token mint specifically. Live-verified:
  `auth token --max-retries 2` against an endpoint that 429s once then
  succeeds now exits `0` where it previously exited `3` after the first
  429.

- **A new per-attempt timeout applies to every HTTP request this CLI
  sends** — previously there was no timeout at all on any of them,
  authenticated or not, so a hung connection could block a command
  indefinitely. It's 10 minutes for REST and MCP gateway requests (sized
  for the longest observed real call, an MCP `tools/call` tool invocation
  at 182 seconds — roughly 3x headroom), and 30 seconds for `auth login`'s
  device-flow requests and every command's OAuth2 token mint/refresh
  (deliberately tighter: those are all fast request/response exchanges
  with no reason to need minutes). Per attempt, not per command: a
  retried request gets a fresh budget, not a shrinking share of one
  deadline. Fixed, not configurable — if you hit either ceiling for real,
  report it and it can grow a flag then.

- **BREAKING — an MCP gateway response whose body can't be fully read no
  longer exits a flat `1`.** Body-reading moved inside the shared
  transport, which now classifies by whether a status arrived at all: a
  non-2xx status classifies exactly as a complete response with that
  status would (e.g. exit `4` for a 404, exit `6` for a 500 — verified for
  both), and a 2xx status (nothing to key off) classifies as
  `*mcpgateway.TransportError`, exit `8`, since a body that can't be read
  at all isn't a well-formed response. Before, every case here was a bare,
  unclassified error (exit `1`) regardless of status. Narrow: an
  already-rare I/O-error path (the connection drops mid-response), and for
  the non-2xx branch this is a strict improvement (the real status now
  drives the exit code instead of collapsing to generic).

- **The MCP gateway handshake reported a hardcoded `"dev"` client version**,
  so a released binary always misidentified itself to the gateway
  (`clientInfo.version` in the `initialize` request) regardless of what
  `c1i version` printed. It now reports the same build-derived version as
  everything else — the same fix category as the retry/debug/timeout gaps
  above: the gateway path missing something the REST client already had.

  Internal refactor behind all five entries above: the auth-independent
  parts of the API client — retry/backoff, user-agent, debug tracing, the
  path guard, and the redirect trust-scope guard, all of which already
  existed in `internal/client` — moved into a new `internal/transport`
  package below it; the per-attempt timeout did not exist anywhere before
  and is new in that same package. `internal/login`, `internal/tokensource`,
  and `internal/mcpgateway` now build on `internal/transport` directly
  instead of each hand-rolling (or, in these three cases, simply lacking)
  their own subset.

### Security

- **`gosec` and `gitleaks` now gate CI**, alongside the vulnerability scan.
  Both cover classes the existing gates do not: `gofmt`, `go vet`, and
  `golangci-lint` all pass on a committed credential. Findings are triaged with
  per-line `#nosec` comments carrying a verified reason, never a blanket rule
  exclusion, and the gate rejects a bare or unjustified annotation so that
  cannot quietly become the norm.

- **The v0.4.0 and v0.4.1 binaries contain reachable standard-library
  vulnerabilities; upgrade rather than continuing to run them.** They were
  built with Go 1.25.7, and a release binary embeds the standard library, so
  the vulnerability ships inside the artifact. Scanning as that toolchain
  reports 14 reachable on Linux and 13 on macOS and Windows, across `net/url`,
  `net/http`, `crypto/tls`, `crypto/x509`, `encoding/asn1`, `net/textproto`,
  `net`, and `os`. This release builds with Go 1.26.7 and upgrades `x/text` and
  `x/sys`; `govulncheck` now reports none, and CI and the release build both
  gate on it, scanned per platform because reachability is build-tag dependent.

## [0.4.1] - 2026-08-20

### Fixed

- **`c1i version` reported `v0.4.0+dirty` on the 0.4.0 binaries.** The version
  comes from version-control state at build time, and the release build's own
  `go mod tidy` step rewrote `go.mod` before compiling — so every binary was
  stamped as built from a modified tree. `go.mod` listed `spf13/pflag` as an
  indirect dependency while the code imports it directly. Only the reported
  string was wrong: the binaries were otherwise correct and their checksums
  verified. CI now fails when `go mod tidy` changes anything, so a release
  build is no longer the first thing to notice.

## [0.4.0] - 2026-08-20

### Added

- **`policies list|get|search|create|update|delete|validate-cel`** — first-class
  commands for C1 policies (approval/provisioning/certification workflows).
  `create`/`update` refuse client-side (exit 2) to send a request with
  empty/missing steps for a policy's baseline entry — `POST /api/v1/policies`
  with no `policySteps` silently succeeds and returns a deny-everything
  policy (a single `{"reject":{}}` step), with no validation error; pass
  `--allow-deny-all` if that's genuinely intended. They also refuse an
  unspecified `--policy-type`, an empty `rules[].condition`, a `provision`
  step, a step with none of its `approval`/`provision`/`accept`/`reject`/
  `wait`/`form` arms set, `fallback`/`fallbackUserIds` on an approver arm
  that doesn't support them, `fallback:true` with nothing to fall back to,
  and the `agent` approver arm's own rules (a required `agentMode` and
  `agentFailureAction`; agent steps only in grant/certify policies;
  comment-only mode in a certify policy; `policyIds` when the mode is
  change-policy; `reassignToUserIds` when the failure action reassigns) —
  most of these are bare server errors that otherwise surface as an opaque
  `HTTP 500` rather than a `400`. `update` builds the API's required
  `{"policy": {...}, "updateMask": "..."}` wrapper for you (a flat body
  400s). `validate-cel` checks a CEL condition (root variable `subject`, not
  `user`) without creating or updating anything, and exits 2 on a condition
  that does not compile so `validate-cel '<cond>' && ...` is safe to script.
  `list`/`search` rows carry `deleted_at` — `null` on a live policy, so
  `jq 'select(.deleted_at)'` selects only soft-deleted ones. See README's
  "Policies" section for the full flag surface and guard list.
- **`docs agents [-o FILE]`** — print a short, agent-facing bootstrap doc (no
  auth required, like the other `docs` subcommands): tenant/auth, output
  contracts, exit codes, pagination, and when to prefer a first-class command
  over `c1i api`. It does not enumerate every command or flag — use the cobra
  command tree (`c1i --help`, `c1i <group> --help`) for that, since it can't
  drift out of sync with the binary the way a static doc can. Root and `docs`
  help now point agents at it first, instead of framing the goal as finding
  "the right API calls."
- **`api --allow-delete-body`** — explicit opt-in that lets `--method DELETE`
  carry a `--body`/`--body-file`. Some C1 endpoints are body-taking DELETEs
  (e.g. `.../remove-membership`, which needs `{"appUserId": "..."}` to say
  which membership to remove), and without an opt-in they were completely
  uncallable through `c1i api` — the documented escape hatch for exactly this
  case. The default is unchanged: `--method DELETE --body` without the flag
  still refuses with the same error (now also naming the opt-in), so the
  guard still catches an accidental body on an ordinary DELETE. `--dry-run`
  previews the method, path, and body when the opt-in is set.
- **`docs guide [name]`** — print an embedded, task-oriented runbook (no auth
  required, like the other `docs` subcommands). Run with no argument to list
  the available names. Ships with `register-mcp-server`, `assign-toolset-
  everyone`, `test-mcp-gateway` (a pre-flight checklist for verifying a
  server's tools are approved, entitled, and served through the gateway), and
  `delegate-entitlement-provisioning` (an entitlement "proxy binding" alone
  grants nothing — this walks through the required second step,
  `provisionerPolicy.delegated`).
  Content is embedded as Go string constants — no network call, unlike
  `docs search` / `docs page`.
- **`docs guide` gains three app/access-request runbooks:
  `configure-new-app`, `request-access`, and `inspect-and-approve-task`.**
  `configure-new-app` stands up a manually-managed app, sets its owners, and
  creates a custom entitlement for it via the 3-call resource-type/resource/
  entitlement sequence (no first-class `entitlements create` exists).
  `request-access` walks the requester side of a grant/revoke request —
  finding a real app/entitlement/user, previewing with `--dry-run`, filing
  the request, and verifying the resulting grant — and notes that real
  requestability is decided by catalog membership, not an entitlement's
  `grantPolicyId` (a weak signal either way). `inspect-and-approve-task` is
  the single source for approver-side mechanics: reading a task's embedded
  policy (`stepApproverIds`, the `actions` gate, `policy.current`/`.next`),
  commenting (unlike approve/deny, not gated the same way), and the
  approve/deny step-resolution asymmetry (approve requires a resolvable
  current step; deny proceeds without one).
- **`auth token`** — mint and print a short-lived OAuth2 bearer token from the
  stored credentials, for driving raw API calls yourself (e.g. `curl -H
  "Authorization: Bearer $(c1i auth token)"`). Prints just the token by default;
  `--json` also emits the token type and absolute expiry. The token is
  audience-scoped to the C1 API host and is never written to disk.
- **`mcp servers register --print-config-template --auth <mode>`** — emit a
  ready-to-edit `hostedConfig` / `externalConfig` JSON skeleton for the chosen
  auth method (`oauth2`, `aws-sigv4`, `google-service-account`, plus the simple
  methods), instead of hand-writing the file-based config. Valid JSON on stdout
  (guidance on stderr), so `--print-config-template --auth oauth2 2>/dev/null >
  config.json` yields a config that feeds straight back into `register
  --hosted-config-file`. `register --help` now also names the auth field shapes,
  documents the `tokenSharing` × auth-method compatibility rules, and links to
  the api-reference page.
- **`apps create`** — create a new app (a container to register MCP servers
  under) via `POST /api/v1/apps`. Only `--display-name` is required;
  `--description` is optional. Honors `--dry-run`. Previously the zero-state
  flow dropped to the raw `api` escape hatch.
- **`apps delete <app-id>`** — soft-delete an app via `DELETE /api/v1/apps/{id}`
  (sets `deletedAt`, retained for audit). Complements `apps create` so a
  container app made by mistake can be cleaned up without the raw `api` escape
  hatch. Honors `--dry-run`.
- **`apps set-owners <app-id> --user-id …`** — set an app's owner list via
  `PUT /api/v1/apps/{id}/owners` (replaces the full set; `--user-id` repeatable).
  Owner provisioning is asynchronous, so the command notes that new owners take
  ~60-90s to appear in `apps get` (superseded -- see the correction under
  [Unreleased] above); a success means the request was accepted.
  Honors `--dry-run`.
- **`apps set-owners --wait` / `--wait-timeout`** — optionally block after the
  `PUT` and poll `GET /api/v1/apps/{id}/ownerids` (every 12s, default timeout
  4m) until every requested `--user-id` shows up as provisioned, printing
  progress as it goes. On timeout, exits non-zero with a message clarifying
  that provisioning is still pending and not necessarily a failure — owner
  provisioning has been observed to take from under two minutes up to several.
  Without `--wait`, behavior is unchanged; `--wait` combined with `--dry-run`
  still only previews the `PUT` and never polls.
- **`mcp gateway list-tools` / `mcp gateway call`** — drive the C1 MCP gateway
  over its streamable-HTTP MCP transport (the same handshake an MCP host does:
  initialize → notifications/initialized → tools/list / tools/call), closing the
  configure-then-verify loop so you can list and invoke a registered server's
  tools without hand-rolling the protocol. The gateway URL is derived from
  `--url` (inserting `-mcp` into the host) or set with `--gateway-url`; your
  standard C1 token is accepted, so no extra auth setup is needed. `list-tools`
  emits NDJSON (`--full` adds each tool's input schema); `call <tool> --args
  '{…}'` prints the tool result.

### Changed

- **BREAKING — c1i requires `https`; another scheme is rejected, not rewritten.**
  A non-`https` URL used to be silently rewritten to `https://<host>` with a
  warning, so a caller who typed `http://` got a request they did not ask for.
  It now exits `2` naming the scheme. There is no plain-`http` path and no
  override — a bearer token is never sent over a scheme the caller did not ask
  for.
  This also removes advice that never worked: the bare-name error previously
  suggested an explicit scheme "e.g. `http://localhost:8080`" for local
  development, which the rewrite had always defeated.
  A single-label host still works with an explicit scheme (`https://c1-staging`),
  which is how an internal-resolver hostname is reached.

- **BREAKING — a bare tenant name is no longer expanded to a domain.**
  This changes exit codes for anything branching on them: `--url mycompany`
  used to become `https://mycompany.conductor.one` and proceed, so a script saw
  exit `0` when that guess happened to work — or a downstream `3`/`4`/`6` when it
  did not. It now exits `2` deterministically, before any request is sent.
  With a second tenant domain family in use (`*.c1eu.ai`, for EU tenants) the
  expansion was ambiguous, and it silently pointed an EU tenant at a US host —
  a confusing auth failure, or worse, a different real tenant. The error names
  where the value came from: the `--url` flag, `C1I_URL`, `~/.c1i.yaml`, or the
  interactive login prompt. That matters most for a stale entry in the config
  file, where nothing on the command line mentions it. Pass a full host instead
  — `mycompany.conductor.one` or `mycompany.c1eu.ai`. A bare `localhost` is
  rejected too, where it previously became the meaningless
  `https://localhost.conductor.one`.
  Stored credentials for `*.conductor.one` tenants are unaffected: both the
  primary and legacy keychain keys derive from the resolved URL, and the retired
  shortcut resolved to exactly what the full host resolves to, so no
  re-authentication is needed. An EU tenant never had a credential reachable
  through the shortcut, which only ever expanded to `.conductor.one`.

- **New exit code `8` for a failure beyond C1, so `6` no longer covers an
  upstream failure.** **Breaking change for anything branching on exit codes:**
  exit `6` previously covered two situations that call for opposite responses:
  C1 itself failing, and an upstream MCP connector failing. An agent could not
  tell "C1 is down, wait and retry" from "the Slack connector is down, retrying
  won't help." What moved to `8`: an upstream connector failure (a JSON-RPC
  error carrying code `0`), and protocol-level JSON-RPC errors — `-32601`
  (method not found), `-32700` (parse error), `-32600` (invalid request).
  `-32601` moved *from* exit `2`: this client only ever sends four fixed,
  spec-required methods, so a caller cannot cause "method not found" — it means
  a protocol mismatch or a bug here, and exit `2` sent people hunting their own
  command line. A test now pins that method set, so adding an outbound method
  fails the build rather than silently invalidating the reasoning.
- **BREAKING — a JSON-RPC error object carrying no `code` field now exits `1`, not `6`.**
  The field was a plain `int`, so an absent code decoded to `0` — indistinguishable
  from a genuine code `0`, and therefore misreported as an upstream connector
  failure. Presence is now tracked, so "no code" is generic and unclassified,
  which is what it is.
- **BREAKING — a bare `400` from the API now exits `2` (usage), not `1`.** Most `400`s here
  are a value the CLI forwarded without local validation — a bad page token, an
  out-of-range page size, a misspelled enum, a malformed id — and for those,
  exit `2` is right and no retry will help. Be aware of the limit, though: some
  `400`s are state or business-rule rejections rather than bad input. Approving
  an already-closed task returns `400 task is closed`, and that now reports exit
  `2` even though nothing about the invocation was wrong. Exit `2` on an API
  `400` therefore means "the server rejected this request outright" — read the
  message before concluding your flags were wrong. Mapping `400` to the nearest
  existing bucket was a deliberate simplification rather than adding per-status
  carve-outs. `409` and other unlisted statuses still exit `1`.
- **BREAKING — NDJSON rows emit real JSON booleans and numbers, not strings.**
  List commands stringified every non-string row value, so `stable` came out
  as `"true"` and counts as `"7"`. That silently broke the documented reason
  NDJSON exists here — piping to `jq` — because a non-empty string is always
  truthy: `jq 'select(.stable)'` matched entries whose value was the string
  `"false"`, and `jq 'select(.tool_count > 5)'` compared strings, not numbers.
  Now `stable` and `connected` are `true`/`false`, and `tool_count`,
  `required_scope_count`, `optional_scope_count`, and `grant_source_count` are
  bare numbers. Key names and ordering are unchanged; only value *types*
  changed. A consumer comparing these against the strings `"true"`/`"false"`
  or `"7"` must switch to the native types. `--fields` projection is
  unaffected (it already round-tripped rows as `map[string]any`).
- **BREAKING — ID arguments are now positional.** A command that addresses one
  existing resource by its own id now takes that id as the **first positional
  argument** instead of a flag; parent/scope ids remain flags. This makes the
  whole CLI consistent (flat commands like `users get <user-id>` already worked
  this way). Migrate:
  - `mcp servers get\|update\|update-credentials\|delete\|resync-tools --connector-id X --app-id A`
    → `mcp servers <verb> X --app-id A` (and `test-connection` takes `[<connector-id>]` positionally).
  - `mcp tools get\|approve\|delete\|history --id X --app-id A --connector-id C`
    → `mcp tools <verb> X --app-id A --connector-id C`.
  - `mcp toolsets get\|update\|delete --id X …` → `mcp toolsets <verb> X …`;
    `mcp toolsets get-by-entitlement --app-entitlement-id X --app-id A` → `… X --app-id A`;
    `mcp toolsets requestable-connectors --user-id X` → `… X`.
  - `tasks approve\|deny\|comment --task-id X` → `tasks <verb> X`.
  - `accounts set-owner --app-user-id X --app-id A --user-id U` → `accounts set-owner X --app-id A --user-id U`.
  Collection (`list`/`search`), create, and relationship (`mcp bindings *`)
  commands are unchanged (their ids stay flags). The old flags now error with
  "unknown flag".
- **Ctrl-C now cancels cleanly.** The root command wires `cmd.Context()` to a
  `signal.NotifyContext` on SIGINT/SIGTERM, so a long-running command (e.g.
  `apps set-owners --wait` polling for async owner provisioning) sees its
  context canceled and can exit with a clear message instead of the process
  being hard-killed with no output. A first Ctrl-C cancels gracefully; a
  second reverts to the OS default hard-kill.
- **`mcp servers catalog list`** rows now include `base_url`, `default_tool_prefix`,
  `stable`, `required_scope_count`, and `optional_scope_count` (in addition to
  the existing fields, kept as-is). The catalog holds many near-duplicate
  entries for the same service — a thin REST wrapper (`slack`, base_url
  `https://slack.com/api`) alongside the vendor's own hosted MCP endpoint
  (`slack-mcp`, base_url `https://mcp.slack.com/mcp`) — and `display_name` /
  `service_name` alone didn't reliably tell them apart. `required_scope_count`
  / `optional_scope_count` summarize each entry's OAuth scope tiering, which
  turns out to live per auth mode (`authModes[].scopes` vs `.optionalScopes`)
  rather than as a single catalog-wide list; the entry-level `defaultScopes`
  field some assumed carried it is empty on every catalog entry seen in
  production. `mcp servers catalog get --help` documents the details.
- **BREAKING — an empty required flag value** (e.g. `--app-id ""`) now exits `2` (usage),
  matching a missing required flag, instead of `1` (generic). The check
  (`requireNonEmpty`) applies this consistently across every command that uses
  it, so automation branching on exit codes sees a stable usage signal.
- **BREAKING — `mcp gateway call` now exits `7` when the tool itself fails.**
  Previously, a tool result with `isError: true` (the tool ran, but reported
  its own failure — e.g. a timed-out deployment) exited `0` like a success,
  because nothing inspected `isError`; only a transport/protocol failure (a
  non-2xx HTTP status, or a JSON-RPC `error` response) was ever non-zero. The
  new exit code `7` is distinct from the existing 3/4/5/6 transport codes —
  it means "the call completed but the tool reported an error," a different
  failure class entirely. **The full result is still printed to stdout
  exactly as before**, `isError` and all, so an in-band consumer (e.g. an
  LLM host reading the error text out of the `content` array) is unaffected;
  only the process exit code changes.

### Removed

- **`cmd/skill.md` / `docs_skill.go`** — retired into `cmd/agents.md` /
  `docs agents`. An audit found the bulk of `skill.md` was either redundant
  with `c1i <cmd> --help` or a raw-REST manual with no equivalent guidance
  toward first-class commands; per-resource NDJSON field-name tables were
  dropped outright (they drift on every schema change and nothing validated
  them). `docs skill` is kept as a cobra alias of `docs agents` — both emit
  identical output — so existing scripts and habits keep working.

### Fixed

- **An id of `/` or `.` no longer returns the whole collection with exit `0`.**
  The empty-id guard added previously inspects the request this CLI builds, but
  `/` escapes to `%2F`, and the API redirects that to a trailing-slash path — the
  exact shape the guard refuses — and then to the bare collection. Go's HTTP
  client follows redirects below the guard's layer, so `users get "/"` printed
  every user and reported success. The REST client now **refuses to follow any
  redirect** and reports the `3xx` and its target as a usage error (exit `2`),
  because following one silently converts a single-object read into a collection
  read. A redirect is followed only when the path is identical (a trailing-slash
  difference counts as a change) AND the target host is in the same trust scope —
  identical modulo scheme/port, or a `label.`-prefix relationship with at least
  two labels, covering `apex ↔ www`. The host restriction is a security boundary,
  not tidiness: a followed redirect is re-authenticated, so following one to an
  arbitrary host would hand the caller's bearer token to whatever the `Location`
  named. A chain that doesn't settle within five hops fails as exit `6`.
  Verified with `--debug` that normal calls perform zero redirects today and are
  unaffected. This lives in `internal/client`; `internal/mcpgateway` and
  `internal/login` build their own HTTP clients and still follow redirects.
  Exit `2` is a deliberate simplification: a bad id is the only cause of a `3xx`
  seen so far, but a redirect on an otherwise well-formed request would not be
  the caller's mistake and would still report `2`.
- **An unreachable MCP gateway now exits `8`, not `1`.** A DNS failure or a
  refused connection during the gateway handshake returned a bare error that
  collapsed to generic. Exit `8` already means "a system beyond C1 failed",
  which is exactly this; the earlier work classified JSON-RPC response codes and
  never reached the transport path, which fails before any JSON-RPC body exists.
  A rejected credential still exits `3` and a real C1 `5xx` still exits `6`.
- **`api` no longer exits `0` printing a non-JSON body.** A `--path` that escapes
  the API prefix can reach the web app, which answers `200` with an HTML
  document; `c1i api` printed it verbatim and reported success, so a downstream
  parser broke with no signal. A `200` whose body is not JSON is now an error
  (exit `6`). Exit `6` rather than `1` because the failure is known, not
  unclassified: the remote replied, just not with the JSON contract `api`
  promises — the same "replied but not usefully" case `6` already covers for
  `5xx`, wearing a success status code. An empty body still succeeds, since some
  endpoints answer a write with nothing.
- **`--url` is normalized instead of silently coerced.** The host is now
  lower-cased, so `HTTPS://TENANT.CONDUCTOR.ONE` works — it previously failed as
  "not authenticated", because the credential key was case-sensitive while DNS
  and HTTP hosts are not. A protocol-relative `//tenant.example` is handled
  rather than mangled into `https:////tenant.example`. Credentials embedded in
  the URL are dropped with a warning on stderr instead of silently; the password
  is never echoed.
  **If you previously authenticated with a mixed-case `--url`**, that credential
  was stored under the old exact-case key and is no longer found. Run
  `c1i auth login` once to re-store it.
- **`api --path` without a leading slash says so.** It concatenated onto the
  host, producing `https://tenant.conductor.oneapi/v1/users` and a DNS error that
  never named the real problem. Now a usage error (exit `2`) quoting the path.
- **The `policies --steps-file` guard rejects a non-object step.** A string,
  number, array, or `null` inside `steps[]` was silently skipped by the arm check
  and reached the server, which answered with a raw protobuf parse error. Each is
  now refused client-side (exit `2`) naming the JSON kind it found.
- **An argument or flag value that isn't valid UTF-8 is refused client-side.**
  It reached the server and returned a bare `500`, reporting a caller mistake as
  a remote failure (exit `6`). Now exit `2`, checked once for every command and
  every flag rather than per command. A hostile-but-valid-UTF-8 id still goes to
  the server and gets its normal `400`. Note the check is uniform, so a file path
  containing invalid UTF-8 — legal on Linux, though unusual — is also refused;
  requiring UTF-8 arguments is deliberate rather than maintaining a list of which
  flags are exempt.

- **An empty id argument no longer returns the whole collection with exit `0`.**
  `c1i users get ""` (and `apps`, `policies`, `functions`, `automations`) printed
  the full `{"list":[...]}` and reported success: `cobra.ExactArgs(1)` counts `""`
  as an argument, the empty id rendered a trailing empty path segment, and the
  API redirected that to the collection endpoint. The shared REST client now
  refuses any request whose path carries an empty segment — before anything is
  sent — and exits `2`. It is one check at the point every REST request passes
  through, so every command built on that client is covered, including a raw
  `api --path /api/v1/policies/`. It does **not** cover the three subsystems
  that issue HTTP themselves (`internal/tokensource`, `internal/login`,
  `internal/mcpgateway`); none of those builds a path from a caller-supplied id
  today, but `mcp gateway call` takes a positional argument and is guarded by
  its own JSON-RPC validation rather than by this check.
  **Breaking change for anything branching on exit codes:** `tasks approve ""`
  and `tasks deny ""` previously exited `4` (that endpoint answers `404` rather
  than redirecting); they now exit `2`, which correctly classifies an empty
  argument as caller error rather than "not found".
- **The refusal message no longer claims to be an API error.** It read
  `Error: API error: refusing to send GET /api/v1/policies/: …`, which was a
  false claim — no request reached the wire. Prefixes inherited from call sites
  are now dropped for this error in both text and `--error-format json` output.
  Every other error keeps its full context.
- **`--fields` on list commands and `api --paginate` now errors (exit `2`)
  when the spec matches nothing anywhere in the result, instead of silently
  printing an empty `{}` per row and exiting `0`.** Single-object `get`
  commands already treated a total miss as a usage error; list output went
  through a different code path (the NDJSON emitter) that never checked, so
  `c1i users list --fields totally.bogus.path` looked like "zero users
  matched" instead of "your field path is wrong" — an agent reading exit `0`
  plus empty rows as "no data" rather than "bad flag" could burn a couple of
  guesses before thinking to drop `--fields` and look at the real shape.
  Fixed via a single central hook (`rootCmd`'s `PersistentPostRunE`) rather
  than a check repeated at every list command's call site, so no future list
  command can add itself without the guard; a tree-walk test fails CI if any
  subcommand ever defines its own `PersistentPostRunE`/`PersistentPreRunE`
  and silently disables it. The rule matches the single-object case exactly:
  it's a *zero-match* check over the **whole result**, not per-row — a field
  present on some rows and absent on others still exits `0` (sparse data is
  expected, not an error), and rows are always streamed out as they're
  fetched, never buffered, so a paginated result's rows are fully printed
  before the error is returned. Note for anyone piping output
  (`c1i ... --fields ... | jq ...`): `$?` after a pipe reads the pipe's *last*
  command, not `c1i`'s, so the stderr message is the durable signal to check
  for, not a naive `$?`.
- **A credential stuck in an unreachable OS keyring was misreported as "no
  credentials found: run `c1i auth login`."** `keychain.Load` falls back to
  its 0600 file store both when the keyring has never seen a credential and
  when the keyring is merely unreachable (headless Linux/containers without
  a D-Bus session bus) — but it discarded that distinction once it decided to
  fall through, so a real credential sitting inert in the keyring looked
  identical to never having logged in. Following the old advice made things
  worse: it wrote a second, file-backed credential while the original
  keyring entry stayed unreachable. Load now says plainly that the file
  store is empty *and* the keyring is currently unavailable, names the
  underlying keyring error, and notes that `auth login` will store a new
  credential in the file store rather than recover the keyring one. The
  genuinely-never-logged-in message is unchanged, and this still surfaces as
  `client.AuthError` (exit 3), same as before.
- **The `docs guide` drift guard (`TestGuideCommandsResolveAgainstCobraTree`)
  now validates positional-argument counts, short flags, and single-quoted
  values, and flags "c1i ..." text it can't check.** An audit of the guard
  found it only checked `--flag` names, so a guide invocation with a missing,
  extra, or unregistered short flag passed the guard while the real binary
  exited 2. It now resolves each invocation's Args validator against the
  positionals actually left over (distinguishing them from flag values,
  including inline `--flag=value`/`-fvalue` forms), checks `-f` shorthand
  flags via `ShorthandLookup`, and tokenizes single-quoted values (previously
  only double quotes were tracked, so a single-quoted JSON value containing
  a space and a literal `--` was misread as an unregistered flag). It also
  now fails on a `c1i ...` mention that sits outside the three shapes it
  extracts (an unquoted mid-sentence reference, or a line not starting with
  `c1i`) when that mention carries a `--flag`-shaped token, rather than
  silently skipping it.
- **`docs guide register-mcp-server` and `mcp servers test-connection --help`
  both described the response fields in the wrong case.** Both documented
  `tool_count` / `failure_reason`; the live response is camelCase
  (`toolCount`, as a string, and `failureReason`), verified against a test
  tenant. `register`'s and `resync-tools`' help text make no comparable
  output-field claims, so neither needed a matching fix.
- **`README.md`'s `mcp servers test-connection` line had no HOSTED-vs-EXTERNAL
  annotation**, inconsistent with `cmd/skill.md` and with README's own
  `resync-tools` line. Both README lines now note `# EXTERNAL only; 400 on
  HOSTED`.
- **`docs endpoints --filter` now names the known hidden endpoint families
  instead of only pointing at `docs search`.** A filter that matches nothing
  used to say only "try `docs search`," which reads as "this endpoint
  doesn't exist" for the endpoints that are real, work live, and are simply
  absent from the public OpenAPI spec on purpose. The miss message now names
  the two families verified against the live public spec and a live C1
  tenant — the MCP admin surface (`mcp_servers`/`mcp_tools`/`mcp_toolsets`, covered
  by `mcp servers`/`mcp tools`/`mcp toolsets`) and access reviews
  (`access_review`/`access_reviews`, reachable via `api --path`) — with the
  concrete next step for each, before falling back to `docs search` for
  anything else. Two other candidate "hidden" families from the same
  customer report turned out not to fit this message: `bundle_automation` is
  already in the public spec (`docs endpoints --filter bundle_automation`
  finds it), and `managed_state_bindings` isn't a standalone endpoint at all
  — `AppManagedStateBindingRef` is a request-body field on the existing
  `connectors` (`CreateDelegated`) endpoint.
- **`mcp bindings --help` now disambiguates itself from entitlement proxy
  bindings.** `mcp bindings` operates on MCP tool↔toolset bindings only. A
  customer's agent, grepping c1i for "bindings," had no signal that the
  entitlement→entitlement "proxy binding" object (used for delegated
  provisioning) is a different thing entirely that c1i has no dedicated
  command for. The command's `--help` now states both explicitly and points
  at the new `docs guide delegate-entitlement-provisioning` runbook.
- **`entitlements --help` now documents that some system-builtin
  entitlements share a canonical ID across apps.** Verified live: the base
  "Access" entitlement carries the identical id
  (`287oY0rG4UirjDNFEYguMBvxyim`) on GitHub, Salesforce, Bitbucket Cloud,
  Snowflake, and Google Workspace apps alike (the same pattern observed for
  MCP's "All approved tools"/"Read tools" system toolsets). A
  customer's agent lost real time ruling out data corruption before
  realizing this was intentional. `--help` now states it and calls out that
  an entitlement id is only unique per app — always key on (app-id, id).
- **`login` failures now use the exit-code taxonomy.** The OAuth device-flow
  helpers returned bare errors for non-2xx responses from the device, token, and
  personal-client endpoints, so every login failure collapsed to exit `1`
  regardless of cause. They now surface a typed `client.APIError` (mapping the
  status to `3` auth / `5` rate-limited / `6` server) or, for an OAuth
  `access_denied`/`expired_token` response, a `client.AuthError` (exit `3`) — so
  automation wrapping `c1i login` sees the same stable signals as the rest of the
  CLI.
- **`--fields` now bridges snake_case/camelCase.** List commands emit rows in
  snake_case while single-object reads emit camelCase, so `--fields displayName`
  on a list command silently returned `{}`. Field matching now falls back to a
  case- and separator-insensitive comparison when an exact key match misses, so
  a projection in either style resolves against either output. Exact matches are
  unchanged (they always win), and the output keeps the source key spelling —
  `--fields` selects keys, it never renames them.
- **`--fields` on a single-object `get` no longer silently returns `{}` with
  exit `0`.** Every `get` command (`users`, `apps`, `functions`, `automations`,
  `requests`, ...) passes the API response through as-is, wrapped under the
  endpoint's own top-level key (`function`, `app`, `userView.user`, ...). An
  unqualified `--fields id` — the obvious first thing to try, and exactly what
  the unfiltered output shows — matched nothing at the root and printed `{}`
  while still exiting `0`, reporting success for a request that returned no
  data. Two changes close this: (1) a name that doesn't resolve from the root
  is now also searched for inside the wrapper, depth-insensitively, so
  `--fields id,displayName` on `functions get` finds `function.id`/
  `function.displayName` without the caller needing to know the wrapper key
  (the full path still works and is tried first; if the same name exists at
  more than one depth, the shallowest match wins, with same-depth ties broken
  by the alphabetically first full path, deterministically — the same
  tie-break rule already used for the snake_case/camelCase fallback above);
  (2) regardless of (1), a `--fields` spec matching **nothing at all** in the
  response — a genuine typo, or a field that truly doesn't exist — is now a
  usage error (exit `2`) instead of a silent `{}`. This is a zero-match check
  only, by design: a typo among several fields (`--fields id,dispalyName`)
  still exits `0`, silently dropping just the misspelled one, because
  `--fields`/`C1I_FIELDS` is a persistent, session-wide setting and one spec is
  routinely reused across differently-shaped responses — erroring on any
  unmatched name would make a session-wide `C1I_FIELDS` fail on every command
  whose response legitimately lacks one of the names. List/NDJSON output is
  unaffected: list rows are already flat maps the CLI builds itself, not a
  wrapped API passthrough, so the defect never applied there and no-match
  rows there still emit `{}` per row.
- **`mcp gateway` failures now classify to the standard exit-code taxonomy.**
  A gateway HTTP failure previously exited `1` for everything except a 401/403
  at the handshake step (which alone was mapped to `3`); a 404/429/5xx from
  `list-tools` or `call` — including any failure after a successful handshake,
  since the one-off classifier only ran on `Initialize` — was indistinguishable
  from a generic error. `*mcpgateway.HTTPError` now unwraps to a
  `*client.APIError`, so every gateway call threads through the same taxonomy
  every other API failure gets (401/403 → 3, 404 → 4, 429 → 5, 5xx → 6),
  without losing the response body from the error message. The one-off
  handshake-only classifier is removed as redundant.
- **A JSON-RPC-level `mcp gateway` failure now classifies too, not just an
  HTTP-level one.** The fix above covers a non-2xx HTTP response; a gateway
  answering 200 with a JSON-RPC `error` (initialize/tools/list/tools/call all
  go through the same JSON-RPC envelope) still exited `1` regardless of code —
  verified live: naming a nonexistent tool (`-32602`) or an unimplemented
  method (`-32601`) both exited `1`, and so did every upstream connector
  failure (an unreachable external MCP server, a vendor API error), which
  arrives as JSON-RPC code `0`. `-32602` now exits `2` (usage — the caller
  named a tool with bad arguments). `-32601`, the other protocol-level codes,
  and an upstream connector failure exit `8` — see the exit-`8` entry under
  Changed for that split. Any other JSON-RPC code still exits `1`, unchanged. Error
  messages are unchanged, only the exit code.

  No HTTP status is fabricated for these: the gateway answers 200, and
  `--error-format json` renders a status when one is present, so inventing one
  would put a false fact about the wire into machine-readable output.
- **`requests create grant`/`requests create revoke --user-id`'s "defaults to
  self if omitted" is now true for both.** Omitting it used to send no
  `identityUserId` at all, which the API rejects with a
  `500 {"code":2,"message":"user_id is required"}` — a documented default
  the flag never actually had, on both commands (they share the same wire
  contract and the same help text). Both now resolve the caller's own user id
  via the same introspect-based `currentUserID` lookup `requests list`'s
  default requester scope and `tasks list --assigned-to-me` already use,
  costing one extra `GET /api/v1/auth/introspect` call only when `--user-id`
  is omitted. `--dry-run` also resolves self before building its preview
  (authenticating before the dry-run check, like `tasks approve`/`deny`
  already do to resolve the task's policy step) so the previewed body
  includes `identityUserId` and matches what the real call actually sends —
  an earlier version of this fix left `--dry-run` previewing a body without
  it while the real call sent one; `README.md`'s dry-run section now lists
  both commands alongside `tasks approve`/`deny` as needing credentials when
  `--user-id` is omitted. An explicit `--user-id`
  still needs no extra call, dry-run or not. Verified live end to end: a
  grant created with `--user-id` omitted, then revoked with `--user-id`
  omitted, both populated `identityUserId` with the caller's own id.
- **`extractSSEResponse` now follows the SSE spec exactly.** Multiple `data:`
  lines within one SSE event are joined with `\n` (previously concatenated
  with no separator, which could corrupt a multi-line payload), and exactly
  one optional leading space after `data:` is stripped — previously
  `TrimSpace` also ate meaningful leading/trailing whitespace inside the
  payload. The response event is now selected by matching the request's
  JSON-RPC `id` first, falling back in order to an event carrying `result`/
  `error`, then the last event, then the raw body on a scan error — so a
  reply to a different in-flight request can no longer be mistaken for the
  caller's own.
- **`extractSSEResponse` no longer falls back to "the last event" when no
  event answers the request.** A follow-up review of the fix above found that
  if a stream carried no event matching the request's id
  and none carrying `result`/`error` — e.g. only a progress notification —
  the old third-tier fallback returned that notification's bytes as if they
  were the response. `decodeMessage` parses that fine (it has neither
  `result` nor `error`), so `mcp gateway call`/`list-tools` read "the server
  never answered" as a successful empty response. It now returns the raw
  body instead, the same as the existing scan-error path, so the failure
  surfaces as a visible decode error rather than a silent success. This is a
  latent bug, not one observed in the wild: C1's gateway has never been seen
  returning a multi-event SSE stream on a POST across three independent
  live-capture sessions, so this fallback tier was unreachable against C1
  today; it guarded a spec-permitted shape the client advertises support for
  but has not observed.
- **`extractSSEResponse`'s result/error scan no longer discards a response
  whose `id` isn't a plain non-null integer.** A follow-up review of the fix
  directly above found that its tier-2 scan (the event carrying
  `result`/`error`) was gated on the event's `id` decoding as a non-null
  `*int`, so an event with a string `id`, or with `id: null`, was skipped by
  tier 2 and fell through to the new raw-body return — turning a legitimate
  response into a confusing decode failure. Like the two items above this is latent
  against C1 today — `extractSSEResponse` only runs when the response is
  `text/event-stream`, and C1 has never been observed returning that on POST.
  It differs in how little it would take to fire: the others need a
  multi-event stream, whereas this needs only a single SSE-framed error
  response, because JSON-RPC 2.0 *requires* `id: null` specifically
  when the server couldn't determine the request's id — "If there was an
  error in detecting the id in the Request object (e.g. Parse error/Invalid
  Request), it MUST be Null" (jsonrpc.org/specification) — so any
  spec-compliant gateway that framed responses as SSE would hit this the
  first time it answered a malformed request with a `-32700`/`-32600` error,
  and have its actual error replaced by "parsing gateway response: invalid
  character...". The
  result/error scan no longer looks at `id` at all — presence of
  `result`/`error` is already sufficient to distinguish a response from a
  notification or a server-initiated request, both of which carry
  `method`/`params` and never `result`/`error`.
- **`mcp gateway call` no longer fails open when `isError` is present but not
  a JSON boolean.** A follow-up review of the change that added the `isError`
  check found that `toolResultIsError` decoded into a
  `bool` field, so a server sending `isError` as the string `"true"`, a
  number, an object, or an array made `json.Unmarshal` fail on the type
  mismatch — and the old code treated that decode failure as `isError: false`
  (success), narrowly reintroducing the exact "tool failure read as success"
  bug exit code `7` exists to catch. Any `isError` value other than `false`,
  `null`, or absent (all still success) or the literal `true` (still exit `7`)
  now also exits `7`, with a diagnostic that calls out the non-boolean value
  so it reads differently from a genuine `isError: true` failure. This is a
  deliberate, accepted tradeoff: MCP defines `isError` as a boolean, so any
  non-boolean value already means a non-conformant tool server, and a
  spec-violating falsy value like `isError: 0` will now also be reported as
  an error rather than special-cased back to success. This path requires a
  non-conformant server to trigger; it has not been observed against C1's own
  gateway.

- **`apps set-owners --wait` no longer claims to be "still waiting" before it
  has waited.** The poll loop queries once immediately, with no delay, so a
  first-pass miss printed "Still waiting for owners to provision … (0s
  elapsed)…" — which read as though time had already passed. The first check
  is now silent; subsequent polls report progress as before. The success line,
  the timeout error, the poll interval, and the default timeout are unchanged.
- **`mcp gateway` HTTP errors now name the failing RPC.** MCP is a
  single-endpoint protocol, so every gateway failure reported the same
  `POST` and path and gave no way to tell an `initialize` failure from a
  `tools/list` or `tools/call` one — including in `--error-format json`. The
  error now carries and renders the JSON-RPC method, and still includes the
  response body. Exit-code classification is unchanged and is now pinned by a
  test across 401/403/404/429/500/503.
- **`mcp gateway list-tools` can no longer paginate forever.** The
  `tools/list` cursor loop had no termination guard, so a gateway that kept
  returning the same cursor — or an ever-changing one — would spin
  indefinitely. It now fails with a clear diagnostic when a cursor repeats, and
  has an absolute page-count backstop. Both paths return an error rather than a
  partial list: silently truncating the tool list is the exact failure this
  client already had fixed once, and returning "what we got" would reintroduce
  it in a new form.
- **`c1i api` invalid-invocation guards now exit `2` (usage), not `1`.**
  **Breaking change for anything branching on exit codes:** `--limit`/
  `--list-key` without `--paginate`, `--body`/`--body-file` given together, an
  unsupported `--method`, a body on `--method GET`, a body on `--method
  DELETE` without `--allow-delete-body`, and a malformed `key=value` in
  `--query`/`--header` all used to return a bare, unclassified error (exit
  `1`). They're now wrapped in the same `usageError` that every other bad
  flag/argument combination already uses, so `c1i api` joins the rest of the
  CLI in exiting `2` for a malformed invocation. This includes the
  `--method DELETE --body` refusal added in the previous entry above, which
  shipped exiting `1` and now exits `2` — a caller that special-cased `1` for
  that specific refusal needs to check `2` instead. No error message text
  changed, only the exit code.
- **A stray positional argument is no longer silently ignored on ~38
  commands.** Any runnable command that left `Args` unset fell back to
  cobra's `ArbitraryArgs`, so e.g. `c1i mcp servers list somejunk` ran
  normally, ignored `somejunk`, and exited `0` — reading as success for a
  probably-typo'd invocation. Every runnable command whose `Args` was nil now
  defaults to `cobra.NoArgs` at startup, so a stray argument is rejected with
  a usage error (exit `2`) instead. This never touches a command that already
  declares its own `Args` (e.g. a `get <id>`-style command with
  `cobra.ExactArgs(1)`), and command groups (`mcp`, `mcp servers`, ...) keep
  their existing "print help on no args / error on an unknown subcommand"
  behavior unchanged.
- **`docs guide test-mcp-gateway` no longer claims every gateway-exposed tool
  needs a toolset grant.** Disproven live: a caller with no grant on the C1
  app's `search_tools` entitlement still gets `search_tools` back from `mcp
  gateway list-tools`. The guide now distinguishes tools discovered from a
  registered connector (HOSTED/EXTERNAL/tunneled MCP server) — which do
  require holding the entitlement of a binding toolset — from C1's own
  built-in `c1_*` tools, whose gateway exposure tracks the caller's
  underlying role and permissions instead, unaffected by any toolset grant.
  This is about exposure/listing only; whether `c1_*` tool *execution* is
  similarly unconfined was not re-verified. `docs guide
  assign-toolset-everyone` gets a matching one-sentence caveat, since the
  toolset mechanism it walks through has no effect on `c1_*` tools either.
- **`cmd/agents.md` no longer implies a task's `outcome` only appears once
  it closes.** Disproven live: two tasks were `TASK_STATE_OPEN` and already
  carried `GRANT_OUTCOME_ERROR` (provisioning failed mid-flow). The
  omission mechanism was right — `outcome` is dropped while unspecified —
  but the semantic inference wasn't: an open task can already carry a real
  outcome, so the doc now says to key off `state`, not the presence of
  `outcome`, to tell whether a task is still pending.
- **`cmd/agents.md`'s tenant/auth section named the wrong command for
  confirming the tenant.** It pointed at `c1i auth whoami` for "who and
  where you are," but `whoami`'s output (`userId`, `principleId`, `email`,
  `displayName`, `counts`) never includes the tenant URL — `c1i auth
  status` is what prints it (`Authenticated to <base-url>`). The doc now
  names `auth status` for the tenant and `auth whoami` for the identity,
  which matters here specifically because the surrounding section is about
  not silently targeting the wrong tenant.

## [0.3.0] - 2026-07-16

### Added

- **`requests list`** — the requester lens on access requests (the grant and
  revoke tasks you file), backed by `POST /api/v1/search/tasks` scoped to those
  task types. By default it lists requests you opened or are the subject of, so
  after a `requests create` you can poll status without dropping to `api`. Scope
  with `--user-id` (another user) or `--all` (whole tenant), and narrow with
  `--app-id`, `--entitlement-id`, `--state open|closed`, and `--type
  grant|revoke`. Complements `tasks list`, which is the approver's My Work lens.
- **`requests get <request-id>`** — fetch a single access request (the `task_id`
  returned by `requests create`) via `GET /api/v1/tasks/{id}`, returned as pretty
  JSON including its current policy step and outcome.
- **`export events`** — bulk-export the C1 system log (OCSF-formatted audit
  events) as an NDJSON stream, one event per line, auto-paginating the full
  result set via `POST /api/v1/systemlog/events`. Redirect to a file to archive
  events or ship them to an external system. Filter with `--since` / `--until`
  (RFC3339), order with `--sort asc|desc` (default `asc`, chronological), and
  resume an incremental sync with `--since-event-uid`. `--fields` projection
  applies per event.
- **`mcp servers`** — manage the MCP-server lifecycle over REST (newly exposed by
  the C1 API). Reads: `list`, `get`, `search` (with per-server tool counts),
  `catalog list`/`get` (browse HOSTED templates), and `connections list` (the
  caller's per-user connections). Lifecycle: `register` (HOSTED via `--catalog-id`
  or EXTERNAL via `--url`), `update` (metadata via update_mask), `delete`, and
  `resync-tools`. Config helpers: `update-credentials`, `test-connection`, and
  `discover-oidc`. Auth uses convenience flags for the simple methods (`--auth
  none|bearer-token|custom-header|basic-auth`) plus a `--hosted-config-file` /
  `--external-config-file` JSON escape hatch for OAuth2 / AWS SigV4 / Google
  service-account configs; secrets are sealed server-side and never returned on
  read. Mutations honor `--dry-run`.

## [0.2.1] - 2026-07-10

### Added

- **`grants list`** — query access grants (who has access to what), backed by
  `POST /api/v1/search/grants`. Filter by `--app-id`, `--user-id`,
  `--app-user-id`, or `--entitlement-id` (with `--app-id`); at least one filter
  is required. Each NDJSON row carries the entitlement, the account and its
  identity user, grant timestamps, and `grant_source_count` (0 = direct grant,
  otherwise the number of groups/roles the access is inherited through).
- **`get <id>` for core resources**: `c1i users get`, `c1i apps get`, and
  `c1i entitlements get <id> --app-id` return a single object as pretty JSON,
  removing the need to `list | grep`.
- **`--dry-run` / `C1I_DRY_RUN`**: preview a mutating request (method, path,
  pretty-printed body) without sending it. Covers every write command
  (`requests create`, `tasks approve`/`deny`/`comment`, `accounts set-owner`, the
  `mcp` mutations) and non-GET `api` calls. Previews run without credentials,
  except `tasks approve`/`deny`, which authenticate to resolve the task's current
  policy step.
- **`--debug` / `C1I_DEBUG`**: trace each HTTP request to stderr (method, URL,
  status, elapsed time, including retries). Headers and bodies are never logged.
- **`api` escape hatch rounded out**: `--method PATCH` is now supported;
  `--body-file` reads the JSON body from a file (or `-` for stdin, mutually
  exclusive with `--body`); `--query key=value` and `--header key=value` are both
  repeatable.

### Fixed

- README documented `api --method` as GET/POST/PUT/DELETE only; PATCH is now
  supported and the docs list all five methods.

## [0.2.0] - 2026-07-10

First changelog entry; releases through v0.1.5 predate this file (see the
[GitHub releases](https://github.com/ConductorOne/c1i/releases)).

### Added

- **Automatic retries** for transient API failures, with exponential backoff +
  jitter honoring `Retry-After`. `429` is retried for any method; `5xx`
  (500/502/503/504) and network errors are retried only for idempotent methods
  (GET/PUT/DELETE), never for POST. Configure with `--max-retries` /
  `C1I_MAX_RETRIES` (default `4`; `0` disables).
- **Output field projection** via `--fields` / `C1I_FIELDS` — trim emitted JSON
  to selected dot-path keys (e.g. `id,user.email`), preserving nesting. Applies
  to list, single-object `get`, and `api` output; a big token saver for agents.
- **Structured errors and exit codes**: `--error-format json` /
  `C1I_ERROR_FORMAT` emits `{error,status,method,path,body}`, and the process
  exits with a code callers can branch on — `0` ok, `1` generic, `2` usage,
  `3` auth (401/403), `4` not-found (404), `5` rate-limited (429), `6` server
  (5xx).
- `tasks approve` / `tasks deny` accept `--policy-step-id` (auto-derived from the
  task's current step when omitted).

### Changed

- Auth output now names the credential backend in use (e.g. "macOS Keychain",
  or the file path) on `login` and `status`; `logout` reports whether anything
  was removed and warns when env-var credentials still override.
- Documentation refreshed across the README, the embedded agent skill
  (`c1i docs skill`), and the command reference to cover the above.

### Fixed

- Headless Linux: fall back to the 0600 file credential store when the OS
  keyring is unavailable (e.g. no `dbus-launch`), instead of failing login.
- Access-request bodies (`task/grant`, `task/revoke`) are sent flat, not wrapped
  under a `task` key.
- `tasks approve`/`deny`/`comment` parse the updated task from `taskView.task`
  (previously printed empty `task_id=`/`state=`).
- IDs interpolated into request paths are URL-escaped (`client.Path`), so values
  containing `/`, `?`, `#`, or spaces address the intended resource.
- `Retry-After` parsed as 64-bit (32-bit safe); numeric precision preserved in
  projected and paginated output (no float64 rounding of large integers).
- `--error-format` now rejects unrecognized values instead of silently
  degrading to text.

### Internal

- CI enforces `gofmt` via golangci-lint; module-wide formatting normalized.

[Unreleased]: https://github.com/ConductorOne/c1i/compare/v0.13.0...HEAD
[0.13.0]: https://github.com/ConductorOne/c1i/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/ConductorOne/c1i/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/ConductorOne/c1i/compare/v0.10.1...v0.11.0
[0.10.1]: https://github.com/ConductorOne/c1i/releases/tag/v0.10.1
[0.9.2]: https://github.com/ConductorOne/c1i/releases/tag/v0.9.2
[0.9.1]: https://github.com/ConductorOne/c1i/releases/tag/v0.9.1
[0.9.0]: https://github.com/ConductorOne/c1i/releases/tag/v0.9.0
[0.8.0]: https://github.com/ConductorOne/c1i/releases/tag/v0.8.0
[0.7.0]: https://github.com/ConductorOne/c1i/releases/tag/v0.7.0
[0.6.0]: https://github.com/ConductorOne/c1i/releases/tag/v0.6.0
[0.5.0]: https://github.com/ConductorOne/c1i/releases/tag/v0.5.0
[0.4.1]: https://github.com/ConductorOne/c1i/releases/tag/v0.4.1
[0.4.0]: https://github.com/ConductorOne/c1i/releases/tag/v0.4.0
[0.3.0]: https://github.com/ConductorOne/c1i/releases/tag/v0.3.0
[0.2.1]: https://github.com/ConductorOne/c1i/releases/tag/v0.2.1
[0.2.0]: https://github.com/ConductorOne/c1i/releases/tag/v0.2.0
