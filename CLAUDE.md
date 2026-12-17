# c1i

CLI for the C1.ai API. Go module: `github.com/ConductorOne/c1i`.

## Branding

The product is branded **C1.ai**. Rules:

- All user-facing text (help strings, CLI output, README) should use **"C1.ai"**,
  not "ConductorOne".
- Corporate website links use `https://www.c1.ai/`.
- The GitHub org remains `ConductorOne` — do not rename import paths or the
  module.
- The legal entity is still "ConductorOne, Inc." — do not change LICENSE or
  copyright notices.
- Retain `conductorone.com` and `conductor.one` when they identify a technical
  endpoint, package, distribution, or tenant host.

## Build & Test

Run the full check before pushing — CI enforces gofmt via golangci-lint, so
`go build`/`go test` alone is not enough. Tools run at CI's pinned versions
(`.github/workflows/ci.yaml`; `TestCIToolVersionsMatchClaudeMd` keeps them in
step): whatever is on PATH drifts and once missed a gosec finding CI caught.

```sh
go build ./...
go vet ./...
go test ./...
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run --timeout=3m ./...   # includes gofmt; CI gates on this
go mod tidy && git diff --exit-code go.mod go.sum   # CI gates on this
go run github.com/securego/gosec/v2/cmd/gosec@v2.30.0 -quiet -nosec-require-rules -nosec-require-justification ./...   # CI gates on this
GOBIN="$PWD/dev/bin" go install golang.org/x/vuln/cmd/govulncheck@v1.9.0   # once; run per GOOS, see Dependency scan
go run github.com/zricethezav/gitleaks/v8@v8.30.1 detect --source . --no-banner   # CI gates on this; scans history,
                                       # so a fingerprint pins to the commit
go test -count=1 -shuffle=on ./...     # CI gates on this; catches tests that
                                       # leak package-level command state
```

A test that sets a command's out/err/in writer directly (`SetOut` etc.) must
call `restoreCmdWriters(t)` (`cmd/writer_guard_test.go`): cobra keeps the writer
on the shared command, so a later test running it writes into a dead buffer.
`TestMain` fails the run if any writer is still set after all tests
(`checkWritersAfterRun`); it runs once, so a leak a later test happens to clear is
not caught — the restore is the real fix.

One shuffled run proves only its own seed. Before pushing, sweep seeds in a
clean environment (no `C1I_*` variables, an empty HOME), as CI runs. Build the
`./cmd` test binary once and run each seed from `cmd/` against it; each run is
serial (its tests share global command state), so run seeds side by side, 8 at a
time. Use 8 seeds by default and 25 when test files, `cmd/root.go` or
`cmd/mutation.go` change:

```sh
go test -c -o dev/cmd.test ./cmd
export GC="$(go env GOCACHE)" GM="$(go env GOMODCACHE)"
SEEDS=8  # set to 25 when test files, cmd/root.go or cmd/mutation.go change
JOBS=8   # keep the sweep's concurrency bounded
(cd cmd && seq "$SEEDS" | xargs -P "$JOBS" -I{} sh -c 'env -i PATH="$PATH" HOME="$(mktemp -d)" \
  GOCACHE="$GC" GOMODCACHE="$GM" ../dev/cmd.test -test.count=1 -test.shuffle=on -test.timeout=5m \
  > ../dev/sweep-{}.log 2>&1 || { grep -m3 -E "shuffle|--- FAIL" ../dev/sweep-{}.log; exit 255; }')
```

Don't edit the tree while it runs: tests parse `cmd/*.go` at run time, so an
edit makes the frozen binary disagree with the source. On a shared host, run tests under resource
limits (a cgroup or `systemd-run --scope` capping tasks, memory and CPU) and
never run an unbounded sweep; a runaway run once forced a host reboot. A test
must never exec the test binary (`os.Args[0]`, `os.Executable()`) or spawn
`go test`; run the code in-process instead. `testenv.Run` enforces it at
runtime (a child that inherits `C1ITEST_PARENT_PID` exits 2 without running);
`TestNoTestExecsTheTestBinary` is only an early warning.
Test-only waits (login poll, retry backoff) shrink through `internal/timing`,
set by `internal/testenv`; production is unscaled and pinned by a test.

Don't set `GOTOOLCHAIN=local` for this unless `go version` matches `go.mod`;
it runs whatever Go is on PATH instead of the version CI uses.

Never weaken, loosen, or delete a test to make a change pass. For a new test,
confirm it fails before your fix and passes after — a test that compiles but
never fails proves nothing.

Before tagging a release, try to break the built binary, not only follow the
documented flows: boundary values (`""`, `" "`, `.`, `..`, `" .. "`, an unknown
well-formed id, duplicates), garbage `C1I_*` env values, error paths, and
partial apply on multi-step commands.

### Releasing

Pushing a tag runs `.github/workflows/release.yaml`, which calls the shared
workflow in `ConductorOne/github-workflows` at `@v4`. Before tagging:

- Cut the release in a docs-only PR: move `## [Unreleased]` content under
  `## [<version>] - <date>`, update the compare links at the bottom, and refresh
  the README upgrade block. `README.md` and `CHANGELOG.md` are embedded verbatim
  and `cmd/agents.md` is embedded with `{{VERSION}}` substituted at run time
  (`docs readme|changelog|agents`); tests compare the rendered output, so the
  files must change together.
- Run the full check, the seed sweep and the dependency scan above on the
  `main` commit you will tag, after its CI passes.
- Read the commits to the shared `release.yaml` since the previous tag. A
  change there can fail a release that passed every check here: v0.10.0
  failed in preflight after ConductorOne/github-workflows#159 (see
  ConductorOne/github-workflows#174).
- Tag the `main` commit with a strict `v`-prefixed semver tag (for example
  `v0.13.0`), push the tag, and watch the Release run to the published
  release. Every tag push starts the workflow; a tag the shared workflow's
  input validation rejects fails before building.

## Dependency scan

Dependabot is not enabled on this repo, so do its job by hand: run this before
opening any PR, and act on what it reports.

```sh
# govulncheck: build it for the host once (Build & Test); `GOOS=x go run` would build a binary that cannot execute.
rc=0; for goos in linux darwin windows; do GOOS=$goos dev/bin/govulncheck -show verbose ./... || rc=$?; done; test $rc -eq 0
go list -m -u -f '{{if and (not .Indirect) (not .Main) .Update}}{{.Path}} {{.Version}} -> {{.Update.Version}}{{end}}' all
```

- govulncheck (here and in CI) exits non-zero only on *called*
  vulnerabilities, so read its output. Bump any vulnerable module to its fixed
  version, called or not — in your PR if it touches `go.mod`, otherwise in a
  separate `chore(deps)` PR.
- Bump an outdated direct dependency (`go get <path>@latest && go mod tidy`) in
  a `chore(deps)` PR. A PR that adds a dependency adds its latest release.
- In the same PR, check what `.github/workflows/` pins: actions with
  `gh release list -R <owner/repo> -L 1`, `go install`ed tools with
  `go list -m <module>@latest` (golang/vuln no longer publishes GitHub
  releases, so `gh` reports a stale version for govulncheck).

## Scratch files

Temp output, test data, and debug dumps go in `dev/`. Its contents are
gitignored (the directory itself is tracked, so it exists after a clone), so
nothing dropped there can be committed by accident. Scratch at the repo root has
no such protection: `git add -A` in a dirty root once committed 18 scratch files
to this public repo, so `TestNoUnexpectedFilesAtRepoRoot` fails the build on any
tracked root file outside its allowlist. Stage explicit paths rather than `-A`.

## Project Layout

- `cmd/` — Cobra command definitions (one file per command)
- `internal/client/` — Authenticated HTTP client
- `internal/config/` — URL parsing and keychain service helpers
- `internal/keychain/` — Credential storage. Three backends, in precedence
  order: `C1I_CLIENT_ID`/`C1I_CLIENT_SECRET` env vars (read-only), OS keyring
  (go-keyring), and a 0600 file under `os.UserConfigDir()` (fallback for
  headless Linux/CI/containers).
- `internal/login/` — OAuth device flow
- `internal/mcpgateway/` — JSON-RPC/streamable-HTTP client for the MCP
  gateway (backs `mcp gateway call`/`list-tools`)
- `internal/tokensource/` — OAuth2 token source
- `internal/transport/` — shared HTTP layer: timeout, retries, `--debug`
  tracing, the empty-path and redirect guards
- `internal/redact/` — the one credential-masking rule behind `--dry-run`
  previews and `--debug`/error output (`redact.IsSecretKey`)
- `internal/envbool/` — the one boolean parser for env vars, config values and
  flags
- `internal/selfupdate/` — resolves and applies `upgrade` releases from the
  distribution center (index, signed manifest, sha256)
- `internal/testenv/` — isolates a test binary from the real home, config and
  `C1I_*` settings; import it only from `_test.go` files

## Conventions

- Output: NDJSON for list/search commands, pretty JSON for single-object
  commands, plain text for auth.
- All list commands auto-paginate. `--page-token` disables auto-pagination.
  A negative `--limit` or `--page-size` is a usage error (exit 2), rejected
  before any request; `--page-size` over the server max is clamped, not
  rejected, so treat it as a request, not a promise, and use `--limit` for an
  exact count.
- `docs` subcommands require no authentication.
- **Keep comments concise.** Whenever you write or change a comment, say the
  non-obvious thing and stop — a why, a constraint, or a gotcha the code can't
  express. Don't restate the code, recap how a bug was found, or narrate review
  history. Long comments drift and nobody updates them, so brevity is a
  maintenance property, not a style preference. This repo is also public, so a
  comment is published text — brevity limits both noise and the chance of
  leaking an internal tenant/hostname/ticket ID. Applies to comments you touch;
  don't go reformatting untouched ones.
- **Commit messages and PR text are public too.** Never name a tenant or its
  host, an internal repo, or a ticket ID in a commit message, PR title or PR
  body; say what was verified live, not where. The placeholder test scans
  tracked files only, so nothing catches these; grep before pushing.

### Global flags (persistent, on `rootCmd`)

- `--url` / `C1I_URL`, `--fields` / `C1I_FIELDS` (JSON field projection),
  `--max-retries` / `C1I_MAX_RETRIES` (default `client.DefaultMaxRetries`),
  `--error-format` / `C1I_ERROR_FORMAT` (`text`|`json`), `--dry-run` /
  `C1I_DRY_RUN` (preview a mutating request without sending it), `--debug` /
  `C1I_DEBUG` (trace HTTP requests to stderr). They reach every command that
  sends HTTP, `docs search` and `docs page` included.

### Patterns to follow when adding/changing commands

- **ID arguments (enforced convention):** a command that addresses **one
  existing resource by its own id** takes that id as the **first positional
  argument**; the ids that merely **scope/parent** it (and everything else) are
  **flags**. Concretely:
  - Single-object read/mutate/action (`get`, `update`, `delete`, `approve`,
    `deny`, `comment`, `set-owner`, `resync-tools`, `source`, `usage`, …):
    the resource's own id is positional (`Use: "get <thing-id>"`,
    `cobra.ExactArgs(1)`, read via `args[0]`); parent ids stay flags
    (`--app-id`, `--connector-id` when it is a *parent*). An action that
    applies the *same* mutation to several instances pluralizes that
    positional rather than moving to a flag (`mcp tools approve <tool-id>...`,
    `cobra.MinimumNArgs(1)`, loop over `args`) — the id stays positional,
    scope ids stay flags. Don't validate the
    positional id with `requireNonEmpty` — `cobra.ExactArgs` enforces presence;
    match the flat commands (`users get <user-id>`). **Presence is not
    non-emptiness:** `ExactArgs(1)` accepts `""`, `"/"`, or `"."`, and each
    used to reach the collection endpoint and print the whole list with exit
    0. The **shared REST client** now closes this two ways: it refuses any
    request whose path has an empty, `.`, or `..` segment up front, for
    every method (`client.PathError` → exit 2). Segments are
    percent-decoded and a `;params` suffix is ignored, so `%2E` and `..;x`
    count; the server routes a dot path with no redirect. And it refuses
    to follow a 3xx whose target path differs
    from the request's (`client.RedirectError` → exit 2, catches `"/"`,
    which the API 301s to the collection). A per-command check
    is still unnecessary *for commands built on it* — but don't reason as
    though a positional id were guaranteed non-empty or single-resource-
    shaped, and see "Adding a new client/subsystem package" below if your
    command doesn't go through that client.
  - A sub-resource or sub-list nested under **exactly one** owner id in the path
    (`/thing/{id}/…`) also takes that owner id positionally — e.g.
    `functions commits|usage|source <function-id>`,
    `mcp toolsets requestable-connectors <user-id>` (path
    `/users/{id}/…/requestable_connectors`).
  - **Flags** (never positional) for: searches / filtered or multi-scope
    collections (`list`, `search`, `/search/*` endpoints, and lists scoped by
    **more than one** id such as `mcp tools list --app-id --connector-id`);
    creates (`create`, `register`); and relationship/multi-id ops
    (`mcp bindings *`).
  - **Membership verbs** (`owners`, `set-owners`, `add-owner`, `remove-owner`)
    take the collection owner's id (app/entitlement) positionally; the member
    (`--user-id`) is always a flag, so every owner verb in a family shares one
    positional. `TestOwnerCommandsSharePositional` enforces it.
  - Never use a bare generic `--id` flag for a resource's own id — it must be
    the positional. Parent-scope ids keep descriptive flag names.
  This mirrors `users/apps/entitlements/automations/functions/requests get
  <x-id>`; the MCP and tasks commands follow the same shape
  (`mcp servers get <connector-id> --app-id`, `mcp tools get <tool-id> --app-id
  --connector-id`, `tasks approve <task-id>`). Keep README.md and `cmd/agents.md`
  in lockstep when this changes.
- **`Args` is optional, but if set it must match `Use` (enforced convention):**
  a runnable command need not declare `Args` — `attachSubcommandGuards`
  (`cmd/errors.go`) stamps `cobra.NoArgs` on any that leave it nil, so a stray
  positional is rejected with exit 2. Don't hand-add `Args: cobra.NoArgs` to a
  zero-positional command; the guard already covers it, and removing the guard
  would silently reopen the gap. If a command *does* take a positional,
  `Use` must document it (`<id>` / `[<id>]`) and `Args` must match that shape —
  `TestArgsUseConsistencyAcrossTree` (`cmd/args_positional_test.go`) walks the
  whole tree and fails CI on a mismatch. Exactly what it enforces: a required
  positional must be rejected one short of the documented count and accepted at
  it (no upper bound — `docs search <query>` deliberately uses
  `MinimumNArgs(1)`); an optional positional must declare non-nil `Args` that
  accepts 0 and the documented count; a command documenting none must not
  require one. Rejecting a *stray* positional is the guard's job, not the
  test's.
- **Blank values exit 2, centrally (enforced convention):** every set string
  flag and every positional with no visible character (empty, whitespace or
  invisible-only, `hasVisibleRune`) exits 2 before any request.
  `validateBlankFlags` and `validateBlankArgs` run in the root
  `PersistentPreRunE`; add no per-command check. Where an exact `""` means
  something, register the flag with `allowEmpty(cmd, reason, names...)`
  (`emptyIsSent`, `emptyIsOmitted`, `emptyOverridesEnv`); whitespace is still
  refused. Never on a filter: an empty one silently widens a list. A
  flag-specific hint goes through `setBlankHint`. `requireNonEmpty` stays only
  where the command itself requires a flag cobra does not (`annotateRequired`,
  or required in one mode). The rule covers flags only: `C1I_*` env vars and
  `~/.c1i.yaml` values go through their `globalEnvSettings` parsers, so a
  setting whose blank value is wrong needs a parser there too (`fields` uses
  `parseFieldSpec`, the same function projection does).
  `TestBlankStringFlagsExitUsage` and `TestBlankPositionalsExitUsage` walk the
  tree; `TestEmptyAllowedInventoryIsPinned` pins every opt-out (adding or
  removing one is a deliberate edit there), and
  `TestEmptyAllowedFlagsAcceptEmpty` checks each still takes `""` without a
  usage error (where omitting the flag is itself an error, `""` must give
  exactly that error), and that an `emptyIsSent` one sends its own field as
  `""`;
  `TestBlankAllowedFlagsAreJustified` fails an opt-out without a reason, on a
  filter, or missing where help promises an empty value clears; an opt-out
  on a list command (it paginates, or is named list/search/history/...) must
  be named in `listCommandNonFilters` with why it is not a filter;
  `TestRequiredUsageMatchesAnnotation` fails a hand-written "(required)" that
  lacks the annotation. Never use `Changed()` or
  `TrimSpace(v) == ""` as the signal when a value's content matters:
  `--page-token ""` once disabled auto-pagination and returned page 1 at exit 0.
  Use `flagGiven` for mode/exclusivity checks (an exact `""` on an
  `emptyIsOmitted` flag counts as not given) and `pageTokenGiven` for
  `--page-token`; `TestNoPresenceAsContent` fails on `.Changed` or
  `TrimSpace(x) == ""` outside its reasoned allowlist.
- **One "deleted" rule (enforced convention):** a pre-read decides soft
  deletion with `deletedAtPath`/`isDeletedAt` (`cmd/deleted.go`): the object's
  own `deletedAt`, present and neither `null` nor `""`, read at its envelope
  path, never a scan of the response. A missing object exits 6. An app read
  goes through `requireLiveApp`/`liveAppPreRead`; `TestAppPreReadCommands`
  pins every user's exits and `TestAppPreReadCommandsAreListed` fails on one
  it misses. A stub that answers `{}` to every GET wraps its route in
  `withLiveRefs`.
- **A guard covers every channel and sink, not a name.** Validate a value on
  every channel it can arrive by (flag, `C1I_*` env var, `--body-file`) and
  wherever it is used (path, body, query); `--dry-run` must refuse exactly what
  a real run refuses. `C1I_DRY_RUN=yes` was once coerced to false and sent the
  mutation it meant to preview. `~/.c1i.yaml` is validated the same way; a
  file that cannot be read or parsed exits 2, except on `docs`, `help`,
  `version` and completion, which skip the error; a readable file is still
  validated there, and completion checks only `error_format`.
  Scope a rule by what the value does, not its flag name, and back a name-keyed
  rule with a tree test that fails on a flag it misses.
- **Guards read user JSON in either spelling (enforced convention):** the API
  takes exactly `policyId` and `policy_id` as one field (any other casing is
  an unknown field) and 400s on both, so a check on a `--*-file` object reads
  it through `bodyField`/`bodyFieldAs`/`bodySetsField` and fills with
  `setBodyField` (`cmd/body_fields.go`), never `m["camelCase"]`; a checked
  field in both spellings exits 2. `TestBodyKeyReadsAreFolded` fails on a
  multi-word key read by literal or const, or compared with a ranged key,
  outside its per-function exemptions (a key in a local variable escapes it);
  `TestEveryJSONFileFlagHasSpellingTwin` holds every file flag to a
  snake_case twin or a stated exemption. Inline JSON flags (`api --body`, the
  raw escape hatch; free-form `--input`, `--claims`) are out of scope.
- **A new flag must be named in a top-level doc (enforced convention):**
  `TestEveryFlagIsDocumented` (`cmd/flag_docs_coverage_test.go`) walks the tree
  and fails CI on any long flag absent from **both** README.md and
  `cmd/agents.md`; `TestGlobalFlagsDocumentedInAgentsDoc` holds rootCmd's
  persistent flags to both docs, since they apply everywhere. This exists
  because agents rebuild by hand what a flag already does when no doc names it.
  Exemptions go in `flagDocExemptions` with a reason (persistent flags use the
  separate `globalFlagDocExemptions`, which the second test reads) —
  documenting the flag in one line is almost always the better fix.
- **API client:** build it with `newClient(cmd, baseURL)` (cmd/client.go), not
  `client.New` directly — the helper threads the global flags (retries, etc.).
- **Paths:** interpolate IDs into request paths with `client.Path("…/%s", id)`,
  never `fmt.Sprintf` — `Path` URL-escapes each segment (a raw ID with `/`, `?`,
  `#`, or a space would otherwise mis-address the resource).
- **Repeatable string flags:** register with `addRepeatableStringFlag` and read
  with `repeatableStringFlag` (cmd/flags.go), never a raw
  `cmd.Flags().StringSlice`/`StringArray`. `StringSlice` CSV-splits each
  occurrence and destroys an empty one before any check can see it (an unset
  `--user-id ""` silently shortened a list and exited 0 on `apps set-owners`);
  the shared pair uses `StringArray` and rejects an empty/whitespace-only
  occurrence as a usage error (exit 2) before the request is sent, and the
  break is that `--flag a,b` is one value, not two. `TestNoCommandUsesStringSlice`
  and `TestRepeatableStringFlagsGoThroughSharedRegistrar` fail on a
  hand-registration.
- **Update commands declare their fields once (enforced convention):** an
  `update` command builds its body and `updateMask` from an `updateSpec`
  (`cmd/update_fields.go`: `strUpdate`, `boolUpdate`, `optionalBoolUpdate`,
  `enumUpdate`, `durationUpdate`, `hookUpdate`), registered with
  `registerUpdateSpec`; the "nothing to update" error comes from the same
  table. `update-credentials` derives its mask from the config object it
  builds (its table only names flags), and body-file-only updates pass the
  caller's mask through `wrapUpdate`. Never append to a mask or write
  `"updateMask"` by hand: `wrapUpdate`/`setUpdateMask` take a literal or a
  `spec.build`/`bodyFileMask` result. `TestEveryUpdateCommandDeclaresItsFields`
  and `TestUpdateCommandsDoNotBuildMasksByHand` enforce it;
  `TestUpdateCommandsWireIsPinned` pins each update command's request across a
  flag matrix.
- **List commands run on one pagination engine (enforced convention):**
  `cmd/paginate.go` (`runPages`, driven by a `pageSpec`) owns the loop, token
  reuse, page-size tightening, `--limit` and the stuck-cursor and shape guards.
  Never hand-roll a page loop or read `nextPageToken` outside it and the `api`
  parsers (`TestNoPaginationLoopOutsideHelper`). A paged POST must pass
  `transport.ReadOnlyPOST`.
  The docs' single-request list (README.md, `cmd/agents.md`) must name exactly
  the commands whose RunE reaches `getFixedList`/`getFixedListKey`;
  `TestSingleRequestListsDocumented` derives that set from the code.
- **Test state (enforced convention):** pair every `viper.Set` with
  `clearViperOverrides` in the same test, and run the root only through
  `executeRoot*`/`runRootWithArgs` (`TestEveryViperSetIsClearedInItsTest`,
  `TestNoDirectRootExecuteInTests`). A new mutating command needs a
  `mutationTable` row, which the dry-run parity walk
  (`TestDryRunParityCoversEveryMutatingCommand`) reads.
- **Output:** list rows go through the `newEmitter(...)`/`.Encode` emitter;
  single-object reads through `writeObject`; **mutations** through
  `sendMutation`/`sendMutationBatch`/`sendMutationSequence` (`cmd/mutation.go`),
  which own the send, pre-send reads, `--wait`, the `--dry-run` preview
  (`writeMutationPreview` masks credentials on every path; extend the one name
  rule, `redact.IsSecretKey`, never a second list), and the
  output: the response unwrapped like the family's read, never projected (an
  explicit `--fields` is exit 2). Call `markMutating` in the command's `init`.
  A command that derives a wait target or partial failure from the write's
  response uses the `withResponse` hook, not its own post-send code.
  `TestMutationsWriteOnlyThroughHelper` enforces this. Every stderr line goes
  through `cmd/stderr.go` (`notice`, `progress`) or `cmd/errors.go`, so
  `--error-format json` makes stderr NDJSON. Server-sourced text in
  text-mode stderr, the `--debug` trace included, goes through `escapeControl`
  (the helpers and `debugWriter` already do): control characters and invalid
  UTF-8 bytes print visibly instead of acting on the terminal. A `--fields`
  that matches no key anywhere in the result is a usage error (exit 2), enforced in two
  separate places: the list path counts matches across rows via rootCmd's
  `PersistentPreRunE`/`PersistentPostRunE`, and `writeObject` checks the
  single-object path inline (`projectionMatchedNothing`). Never add either hook
  to a subcommand — it silently disables the list-side check for that whole
  subtree (`TestNoSubcommandDefinesOwnPersistentPreRunE`,
  `...PostRunE`).
- **A `get` refuses a `200` without its object (enforced convention):** a
  get declares where its resource sits, `writeResource(cmd, data, idKey,
  path...)` or `getResource(cmd, url, query, idKey, path...)`
  (`cmd/unwrap.go`), and `resourceAt` both unwraps it and exits 6
  (`nonJSONResponseError`) unless every path segment is an object and `idKey`
  is non-null and, if a string, non-empty. An id elsewhere in the response
  does not count. The `writeOptional*`/`getSingleton` variants skip the check,
  only for a read whose object may be absent (a singleton, a `latest`, an
  app's unset usage controls); `TestOptionalReadCallersArePinned` pins each
  caller with its reason. `TestGetRefusesMissingObject` drives every get in
  `getUnwrapCases` with the missing-object bodies.
- **Row values keep their real JSON types.** A row is `map[string]any`: put
  `bool` and numeric values in as-is, never `strconv.FormatBool`/`Itoa`. NDJSON
  exists here so agents can pipe to `jq`, and stringifying breaks that
  silently — every non-empty string is truthy, so `jq 'select(.stable)'`
  matches `"false"`, and `jq 'select(.tool_count > 5)'` compares strings.
  This recurred across six row builders before it was caught. The same
  truthiness trap applies to absence: never emit `""` for a field with nothing
  to report, or `jq 'select(.field)'` matches every row. Either omit the key
  (`serverCountRow`'s `last_called_at`, `taskRow`'s `outcome`) or emit untyped
  `nil` (`policyRow`'s `deleted_at`) — follow the surrounding row's convention.
- **Errors:** the client returns typed `client.APIError` (carries status),
  `client.AuthError`, `client.PathError`, `client.RedirectError` (a 3xx is
  followed only when the path is unchanged AND the host is in the same trust
  scope, never as an https→http downgrade — a followed hop is
  re-authenticated, so an unrestricted follow would leak the bearer token),
  and `client.RedirectLoopError` (a same-path chain that never settles in 5
  hops); `internal/mcpgateway` adds `TransportError` for an unreachable
  gateway and `PaginationError` for a `tools/list` cursor that never ends.
  `cmd/errors.go` maps them — plus its own `usageError`,
  `toolExecutionError`, `nonJSONResponseError`, `stuckPaginationCursorError`
  (a list's cursor stopped advancing), `refNotFoundError` (an unknown id or
  name: 4) and `upstreamError` wrappers, for failures with no natural
  client-level type, `helperLeftError` (a login's leftover credential, always
  1), and `mutationError` (`applied`, from `AttemptError`) — to exit codes:

  | Code | Meaning |
  |------|---------|
  | `0` | ok |
  | `1` | generic (including a step-up-required approval, which needs a human at the task page) |
  | `2` | usage (bad flags/args, an empty, `.` or `..` id, a blank flag or positional, a missing, malformed, `null` or wrong-shape `--*-file` input, a non-object element in an array `--*-file` or `--body-file`, a referenced id that exists but is soft-deleted or of the wrong kind (a deleted or wrong-type policy), a refused redirect (but `upgrade` and the `docs` commands exit `8`), a `4xx` C1 marks `step_up_required` (exit `1`), or any API `4xx` other than `401`/`403`/`404`/`408`/`429`/`499`) |
  | `3` | auth (`401`/`403`) |
  | `4` | not-found (`404`), or a referenced id that does not exist, whether the server or a client pre-check catches it |
  | `5` | rate-limited (`429`) |
  | `6` | C1 failed (API `5xx`, a redirect loop, a `200` with a non-JSON body, a stuck pagination cursor, a list page in a shape the command doesn't recognize, or a `get` answered `200` without the object it reads) |
  | `7` | tool-execution error (`mcp gateway call` result has `isError: true`) |
  | `8` | a system beyond C1 or the protocol layer failed (an unreachable gateway, an upstream connector failure, an EXTERNAL MCP server `test-connection` reports unreachable, or a protocol-level JSON-RPC error) |

`brokenPipeError` marks a stdout write that failed because the downstream
reader closed the pipe before c1i finished writing (EPIPE on Unix with SIGPIPE
ignored). It exits 0, silently, only when it is the whole error and the
command changes no state (`runExitCode`); joined with any other failure, that
failure's code wins. A command that changes state outside the mutation helpers
calls `markChangesState` in its `init` (auth login/rotate/logout, `upgrade`,
`mcp gateway call`), so its closed pipe exits 1 (a mutation's or upgrade's
`--dry-run`, `upgrade --check`); `api` decides per request (`apiWrites`) and
wraps a write's output failure with `appliedAfter`; cobra's `completion` scripts go through `wrapOutputErr`
via `wrapCompletionOutput`; a
write after its change wraps the failure with
`appliedAfter` (`mutationError{applied: appliedTrue}`).
`stepUpRequiredError` marks a plain approval C1 refused because the step
requires step-up; it exits 1 and names the task URL plus the retry flag.
`logoutRevokeError` marks a logout whose revoke failed, so nothing was removed;
it keeps the API error's exit code, because a rerun can still revoke. Only a
token request answering 401, or 400 `invalid_client` (C1's answer for a
deleted or expired client), or an API 401 makes logout treat the credential as
already invalid and remove it; a 404 on the client's own read keeps it (exit 4).

  Keep 6 and 8 distinct: 6 is worth retrying later, 8 usually is not. Wrap
  client errors with `%w` so `errors.As` can classify them, and wrap a bad
  flag/arg combination in `&usageError{}` so it exits 2 — a bare `fmt.Errorf`
  silently becomes exit 1.
- Retries (429/5xx + transport, idempotent-aware; `retrySafe` defers to
  `transport.ReadOnlyPOST` for POSTs) live in
  `internal/transport/transport.go`; `internal/client` only forwards the
  options through. Commands get them for free via `newClient`.
- **Help text is a claim about the server.** Don't state a default, scope, or
  restriction in a `Long`/flag description you haven't seen the API honor. Quote
  the server's own error string when documenting a restriction so it's greppable
  from both directions. Four shipped examples of getting this wrong: two
  EXTERNAL-only `mcp servers` subcommands that documented no scope, a `--user-id`
  that promised "defaults to self" and 500s without it, and a `delete` that
  silently cascaded to every bound toolset's entitlement.
  Docs and CHANGELOG are claims too: exercise the server behavior a doc
  describes before writing it, rather than checking prose against prose.
- **`api` is the escape hatch for endpoints with no first-class command.** It
  still goes through `newClient` and the output helpers, so retries and
  exit-code classification work as they do everywhere else; what it skips is
  `client.Path` escaping, since `--path` is raw caller input. If you find
  yourself documenting a raw `api` call for a common workflow, that's a missing
  command, not a documentation task.

### Adding a new client/subsystem package

A command built on the shared client (`newClient`) inherits the invariants above
for free. A **new package that talks to a remote service directly** (e.g. a
protocol client under `internal/`) does **not** — it must re-satisfy them
explicitly, and this is where they are most easily dropped. Before finishing such
a package, verify each of these against the new code:

- **Paginate to completion.** Any list/collection call must follow the API's
  cursor/next-page mechanism until it is exhausted and return the full set —
  never the first page only. Silent truncation reads as success.
- **Return typed, classifiable errors.** A non-2xx / auth failure must surface as
  (or wrap, with `%w`) an error type that `cmd/errors.go` maps to the exit-code
  taxonomy (3 auth, 4 not-found, 5 rate-limited, 6 C1 5xx, 8 upstream/protocol
  failure) — not a bare `fmt.Errorf`, which collapses to exit 1. A protocol
  client is exactly the case exit 8 exists for: keep "the service beyond C1
  failed" distinct from "C1 failed".
- **Escape ids in paths** (`client.Path`-style), use the shared output helpers in
  `cmd`, and honor the global flags where applicable.
- **Build on `internal/transport` (or `internal/client`, which wraps it).**
  Two things come free: `transport.New` applies the empty-path guard
  (`client.PathError` → exit 2) and the redirect guard (`client.RedirectError`
  → exit 2) to every client it builds. The global flags do **not** come free —
  see the next-but-one bullet. Every `internal/` package that issues HTTP is
  built this way, `internal/mcpgateway` and `internal/login` included.
- **Reject an empty id before sending, and don't trust a 3xx either.** A
  package that hand-rolls its own `http.Client` gets neither guard:
  `cobra.ExactArgs` will hand you `""` happily, and Go's default
  `http.Client` follows a 3xx transparently. An id of `""`, `"/"`, `"."` or
  `".."` reaching the collection endpoint by either path is the shape that produced
  the silent "returned the whole list with exit 0" bug.
- **Thread `--debug` and `--max-retries` through `globalTransportOptions()`
  (or `globalClientOptions()` for `internal/client`), both in `cmd/client.go`.**
  `transport.New` sources neither flag: with no options it ships tracing that
  shows nothing and a retry count the flag can't change. Build every
  non-REST client as `transport.New(base, globalTransportOptions()...)`; a
  later option overrides an earlier one (`docs openapi` appends its retry
  count). The one deliberate exception is `auth login`'s device-flow poll,
  where `PollForToken` forces `WithMaxRetries(0)`: the RFC 8628 poll interval is
  that call's retry strategy. `TestNoHTTPOutsideTransport` fails on any file
  that sends HTTP without the shared transport.

When implementing a wire protocol or stream parser (JSON-RPC, SSE, MCP, …), code
and test against the **full input space the spec permits**, not just the shape a
reference server happens to return today: multi-event streams, optional
fields/headers, paginated responses spanning multiple pages, and error payloads.
Add a test that drives the wired end-to-end path (e.g. via `httptest`), not only
the pure helper functions.
