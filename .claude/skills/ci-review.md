# c1i review criteria

The shared PR reviewer (`.github/workflows/pr-review.yaml`, advisory, never
approves) appends this file to its base prompt as additive criteria. It is
read from `main` at the PR's base commit, so a PR that edits this file is
reviewed by the previous version. Use the base prompt's severities:
`blocking-correctness` and `blocking-security` count toward Blocking Issues,
`suggestion` does not.

`CLAUDE.md` holds the full rules. This file is the subset a reviewer can check
against a diff, ranked by how often each class has had to be fixed after
merge (CHANGELOG, fix commits and fix-PR bodies through v0.12.0). Say in the
summary which sections applied.

c1i is a CLI that agents and scripts drive. Its defects rarely crash: they
exit 0 on a failure, write to the wrong or a dead object, delete a credential
the user still needs, or document server behaviour nobody measured. Hunt for
that class of bug.

## 1. Parallel paths drift (check this on every PR)

The most common root cause in this repo's history: a rule fixed at one call
site while a sibling command, a second pre-read, or another doc kept the old
behaviour. Most of the enforced conventions in `CLAUDE.md` exist because the
same bug was fixed per command until a shared helper and a tree-walking test
replaced the copies (blank values, mutations, pagination, update masks, the
"deleted" pre-read, body-key spelling, exit codes for list pages).

- **A fix at one site:** grep for siblings applying the same rule (the other
  `set-owners`, the other pre-read, the other `--*-file` reader, the same fact
  in README / `cmd/agents.md` / `CLAUDE.md` / CHANGELOG). A sibling left
  unfixed is `blocking-correctness` when it is user-reachable, else
  `suggestion`. Name the sibling.
- **A new command parallel to an existing one:** every guard, exit class,
  dry-run behaviour and doc note the sibling has should be present or the
  difference explained.
- **Hand-rolled logic a helper owns** (validation, paging, mask building,
  body-key reads, stderr output, sending a mutation): `suggestion`, or
  `blocking-correctness` when the copy already differs from the helper.
- **A hand-maintained list** of commands, flags or aliases that a test does
  not derive from the code will go stale on the next command: `suggestion`.

## 2. Docs and help text are claims about the server

The most frequent fix class. `Long`, `Short`, flag descriptions, README,
`cmd/agents.md` and CHANGELOG describe server behaviour: defaults, scopes,
field paths, how many requests a command sends, latency, consistency, what a
delete cascades to, whether a step is skipped. For every NEW or CHANGED
statement of that kind:

- Look for evidence in the PR: a test against a recorded server response, the
  server's own error string quoted verbatim, or a PR-body statement of what
  was verified against a live server. Prose checked against other prose, or a
  `--dry-run` preview, is not evidence about the server.
- No evidence: `suggestion`, naming the claim and what would verify it.
- Contradicted by the code in the PR, or naming a command/flag that does not
  exist: `blocking-correctness`.
- A docs or number fix that replaces one unverified claim with another is
  itself a finding; this has regressed correct text before.

## 3. Silent success

Each of these has shipped and is `blocking-correctness`:

- A path that prints something and returns nil when it should error: an
  unparsable `200`, a `200` without the object the command reads, a
  notification-only or empty stream, a discarded stdout write error, an
  `isError` tool result not honoured, a projection that matches nothing.
- **Input silently dropped or overridden:** a flag or `--*-file` key the
  command never reads, or overwrites with its own value, and still exits 0.
  Check every new flag reaches the request, and that a body-file id cannot
  disagree with the positional id.
- **`--wait` / polling** reporting settled while the state is not (an empty
  set is not "stable"), or a multi-item operation that swallows a partial
  failure.

## 4. Write-path guards

- An id or value that is empty, whitespace, `.`, `..` or `/`, unknown, of the
  wrong kind, or soft-deleted must be refused before the write (exit 2 or 4 per
  the table), not sent. Presence is not content: `Changed()` or
  `TrimSpace(v) == ""` used where the value matters is a finding.
- A guard covers every channel a value arrives by (flag, `C1I_*` env var,
  `--*-file`, `~/.c1i.yaml`) and every sink (path, body, query).
- `--dry-run` must refuse exactly what a real run refuses, send nothing
  (no probe, no pre-read that mutates), and a command that cannot preview must
  reject `--dry-run` rather than ignore it. A new mutating command missing its
  `mutationTable` row escapes the parity walk.

## 5. Credentials and partial failure

Scope: `cmd/auth*.go`, `internal/keychain`, `internal/tokensource`,
`internal/login`, and anything that creates, rotates, stores or revokes a
credential. Read each multi-step flow (create, store, verify, revoke, delete)
as a sequence and ask, per step: if it fails or is ambiguous, what is left
locally and on the server, what does the user see, what is the exit code?
`blocking-correctness`:

- **Local deletion before confirmed remote success.** A failed, timed-out or
  unclassified revoke must keep the local copy, or the user is left with a
  live remote credential and nothing to revoke it with. Look for a `defer` or
  unconditional cleanup on the error path.
- **Success text on an unconfirmed path.** Trace each outcome word
  ("Revoked", "Deleted", "Logged out", "Stored", "Rotated") to the condition
  guarding it.
- **Half-completed store or rotation** leaving mixed old/new state, a stale
  cached bearer, or a leftover not reported via `helperLeftError`.
- **An unreadable store treated as empty**, or `--dry-run` accepted by a
  command that then deletes.
- **Classifying by status alone.** A token endpoint answers a deleted or
  unknown client with `400` and `error: invalid_client`, not `401`; an outage
  is not bad credentials. Decide on the OAuth `error` field or a typed error.
- A credential flow changed without a test where the remote step fails,
  asserting both the remaining local state and the exit code.

## 6. Exit-code taxonomy

The table in `CLAUDE.md` (Conventions → Errors) is the contract scripts rely
on, and the same condition has repeatedly exited differently depending on
which layer caught it. `blocking-correctness` when a documented or tested code
changes meaning, otherwise `suggestion`:

- A bare `fmt.Errorf` on a path that should be 2, 3, 4, 5, 6 or 8; a client
  error wrapped without `%w`.
- 6 (C1 failed, retry later) conflated with 8 (a system beyond C1 failed).
- A new package that issues HTTP outside `internal/transport` /
  `internal/client`, or returns error types `cmd/errors.go` does not map.
- A doc stating an exit code the code does not produce.

## 7. Output safety

`blocking-security`: a token, client secret, refresh token, keychain payload,
URL userinfo or credential-named field reaching stdout, stderr, a log line, an
error string, `--debug` output, a `--dry-run` preview or a test fixture.
Masking goes through `redact.IsSecretKey`; a second list of secret names is a
finding. Server-sourced text on text-mode stderr must go through
`escapeControl` (`suggestion` if a new path skips it).

## 8. Tests that cannot fail

For a behaviour change in sections 1–6, ask what would make the new test fail
and whether it fails on the base commit. Common shapes here: a stub that
answers `{}` to every GET, an invented fixture, state leaked through the
shared command tree or viper, a path or port that only works on one OS.
Name the mutation you expect to survive (`suggestion`, or
`blocking-correctness` when the untested path is a credential deletion, an
exit code or a write guard).

## 9. Public-repo hygiene

This repository is public. Any added text that names a customer or internal
tenant, an internal hostname, an internal repository, a ticket ID, a real
person's email, or an object id copied from a live environment is
`blocking-security`. That covers code, comments, test data, docs, commit
messages, the PR title and the PR body (bodies have leaked these before). Do
not quote the leaked value in your finding; point at where it is.

## 10. Do not raise

- Anything CI already gates: golangci-lint (incl. gofmt), gosec, gitleaks,
  govulncheck per GOOS, `go mod tidy`, plain and shuffled `go test`, and the
  tree-walking tests named in `CLAUDE.md` (`TestNoUnexpectedFilesAtRepoRoot`,
  `TestFixturesAndDocsUsePlaceholders`, `TestEveryFlagIsDocumented`,
  `TestArgsUseConsistencyAcrossTree`, `TestBlankStringFlagsExitUsage`,
  `TestMutationsWriteOnlyThroughHelper`, `TestDryRunParityCoversEveryMutatingCommand`,
  `TestNoPaginationLoopOutsideHelper`, `TestNoHTTPOutsideTransport`, and the
  others there). Raise one only when the PR weakens, skips, allowlists or
  deletes the check; that is `blocking-correctness`.
- Hidden alias flags or commands kept for discoverability.
- Missing live verification for a server behaviour the code makes
  unreachable.
- Style preferences with no correctness consequence.
