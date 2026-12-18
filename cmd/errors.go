package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/ConductorOne/c1i/internal/redact"
	"github.com/ConductorOne/c1i/internal/tokensource"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Process exit codes. Agents branch on these instead of parsing stderr: e.g. 5
// means "rate limited, back off and retry", 3 means "re-authenticate". Keep
// these stable.
const (
	exitOK          = 0
	exitError       = 1 // generic / unclassified failure
	exitUsage       = 2 // bad flags or arguments
	exitAuth        = 3 // not authenticated, or API returned 401/403
	exitNotFound    = 4 // API returned 404
	exitRateLimited = 5 // API returned 429
	exitServer      = 6 // C1 failed: 5xx, a redirect loop, a 200 with a non-JSON body, a stuck pagination cursor, a list page in a shape the command doesn't recognize, or a get answered 200 without its object
	exitToolError   = 7 // an MCP tool call completed (transport/protocol succeeded) but the tool itself reported isError
	exitUpstream    = 8 // an upstream system, or the protocol layer itself, failed -- distinct from the C1 API failing (e.g. an unreachable MCP connector, or a JSON-RPC protocol-level error)
)

// usageError marks an error as a CLI-usage problem (bad flag/args) so it maps to
// exitUsage. It is installed via cobra's FlagErrorFunc.
type usageError struct{ err error }

func (e *usageError) Error() string { return e.err.Error() }
func (e *usageError) Unwrap() error { return e.err }

// logoutRevokeError reports a revoke that failed before logout removed
// anything. It keeps the API error's exit code: a rerun can still revoke.
type logoutRevokeError struct {
	ids              []string
	selfDeleteDenied bool
	err              error
}

func (e *logoutRevokeError) Error() string {
	ids := make([]string, len(e.ids))
	for i, id := range e.ids {
		ids[i] = printable(id)
	}
	which := strings.Join(ids, ", ")
	if e.selfDeleteDenied {
		return fmt.Sprintf("the C1 personal client %s was not revoked (%v), so nothing was removed; a scoped credential may be unable to revoke itself: revoke client %s in C1.ai, then rerun 'c1i auth logout'", which, e.err, which)
	}
	return fmt.Sprintf("the C1 personal client %s was not revoked (%v), so nothing was removed; rerun 'c1i auth logout', or revoke client %s in C1.ai and then run 'c1i auth logout'", which, e.err, which)
}

func (e *logoutRevokeError) Unwrap() error { return e.err }

// stepUpRequiredError says a plain approval was refused because C1 requires
// step-up authentication for the policy step. It exits 1 (not the server's 400
// usage class): the command needs a human action, not a flag fix.
type stepUpRequiredError struct {
	taskID       string
	taskURL      string
	redirectURL  string
	policyStepID string
	comment      string
	err          error
}

func (e *stepUpRequiredError) Error() string {
	where := "the task page in C1.ai"
	if e.taskURL != "" {
		where = printable(e.taskURL)
	}
	retry := "c1i tasks approve " + printable(e.taskID)
	if e.policyStepID != "" {
		retry += " --policy-step-id " + printable(e.policyStepID)
	}
	if e.comment != "" {
		retry += " --comment <same comment>"
	}
	retry += " --step-up-transaction-id <step_up_txn>"
	if e.redirectURL != "" {
		where := printable(e.redirectURL)
		if e.taskURL != "" {
			where += " (task: " + printable(e.taskURL) + ")"
		}
		return fmt.Sprintf("this approval needs step-up authentication: complete it at %s; C1 may apply the approval when you return, and if the task is still open re-run '%s' with the transaction id from the page URL", where, retry)
	}
	return fmt.Sprintf("this approval step requires step-up authentication: complete the step-up at %s; C1 may apply the approval when you return, and if the task is still open re-run '%s' with the transaction id from the page URL", where, retry)
}

func (e *stepUpRequiredError) Unwrap() error { return e.err }

// toolExecutionError marks an MCP tool call (`mcp gateway call`) whose result
// carried isError:true — the JSON-RPC request succeeded (and, if it went over
// HTTP, so did that), but the tool itself reported a failure. This is a
// different class of failure from the transport/protocol codes (3/4/5/6): the
// call completed; the *tool* failed. It maps to its own exitToolError so an
// agent branching on exit code can tell the two apart. Not exported: nothing
// outside cmd constructs one today, and keeping it here means exitCode's
// switch is the single place that has to agree with cmd/mcp_gateway_call.go
// on what it means.
type toolExecutionError struct{ err error }

func (e *toolExecutionError) Error() string { return e.err.Error() }
func (e *toolExecutionError) Unwrap() error { return e.err }

// nonJSONResponseError marks an HTTP-success response the caller cannot use:
// a body that isn't valid JSON (e.g. a path that escapes the API prefix and
// lands on a server answering 200 with an HTML document), or one that is valid
// JSON but carries none of what the endpoint promises (e.g. an introspect 200
// with no identity in it). Maps to exitServer: the request itself was
// well-formed, so this isn't a usage error; it's the remote side failing to
// honor the contract this CLI depends on, the same "remote responded but not
// usefully" bucket exitServer already covers for 5xx.
type nonJSONResponseError struct{ err error }

func (e *nonJSONResponseError) Error() string { return e.err.Error() }
func (e *nonJSONResponseError) Unwrap() error { return e.err }

// stuckPaginationCursorError: auto-pagination stopped because the cursor
// stopped advancing (see paginationCursorGuard). Rows already printed stand;
// the result is incomplete, so it maps to exitServer.
type stuckPaginationCursorError struct {
	route  string
	reason string // the cap that tripped; "" for a repeat
}

func (e *stuckPaginationCursorError) Error() string {
	if e.reason != "" {
		return fmt.Sprintf("results from %s are INCOMPLETE: %s", e.route, e.reason)
	}
	return fmt.Sprintf("results from %s are INCOMPLETE: pagination cursor stopped advancing", e.route)
}

// upstreamError marks a failure beyond C1, or in the protocol layer, that did
// not arrive as a classifiable HTTP status — an upstream connector failing, or
// a JSON-RPC protocol error. It maps to exitUpstream (8), distinct from C1
// itself failing (exitServer, 6). These arrive on an HTTP 200, so wrapping in
// *client.APIError would mean inventing a status that then renders as a false
// "status" field in --error-format json.
type upstreamError struct{ err error }

func (e *upstreamError) Error() string { return e.err.Error() }
func (e *upstreamError) Unwrap() error { return e.err }

// Run executes the root command, renders any error per --error-format, and
// returns the process exit code. main() is just os.Exit(cmd.Run()).
//
// cmd.Context() is wired to cancel on SIGINT/SIGTERM (first Ctrl-C cancels
// gracefully; a second reverts to the OS default hard-kill), so long-running
// commands — e.g. "apps set-owners --wait" polling for async provisioning —
// can honor cancellation instead of only a --*-timeout flag.
func Run() int {
	// Cobra creates "completion" lazily inside ExecuteC, i.e. after the guards
	// below would have run -- so it never got the synthetic RunE that turns an
	// unknown subcommand into a usage error, and "completion bogus-shell" printed
	// help and exited 0. Creating it here puts it under the same guard as every
	// other group. Initialize help before the guards so "c1i help" is resolved
	// for the notifier; attachSubcommandGuards exempts help from the NoArgs
	// stamp, preserving "c1i help <command>".
	rootCmd.InitDefaultCompletionCmd()
	rootCmd.InitDefaultHelpCmd()
	attachSubcommandGuards(rootCmd)
	wrapCompletionOutput(rootCmd)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		stop() // after the first signal, let a second Ctrl-C hit the default handler (hard-kill)
	}()

	notifier := startUpdateNotifier(ctx, os.Args[1:])
	ran, err := rootCmd.ExecuteContextC(ctx)
	notifier.finish(ran, err == nil)
	return finishRun(os.Stderr, viper.GetString("error_format"), ran, err)
}

// finishRun reports err from the command that ran and returns the exit code.
// A reader that closed stdout early on a read-only command reports nothing.
func finishRun(stderr io.Writer, format string, ran *cobra.Command, err error) int {
	if err == nil {
		return exitOK
	}
	ec := runExitCode(ran, err)
	if ec != exitOK {
		writeError(stderr, err, format, ran)
	}
	return ec
}

// attachSubcommandGuards walks the whole command tree once (at Run()) and
// closes two gaps that otherwise read as silent success:
//
//   - A command group (has subcommands, no Run/RunE of its own) fails on an
//     unknown subcommand instead of printing help and exiting 0. Without
//     this, `c1i mcp bogus` reads as success. Running a group with no args
//     still prints help (exit 0).
//   - A runnable command that leaves Args unset falls back to cobra's
//     ArbitraryArgs, so `c1i mcp servers list somejunk` silently ignores the
//     stray positional and exits 0. Any runnable leaf whose Args is nil gets
//     cobra.NoArgs here so a stray positional becomes a usage error (exit 2)
//     instead. This only ever sets Args when it is nil — a command that
//     already declares its own Args (e.g. a migrated `get <id>` command using
//     cobra.ExactArgs(1)) is never touched.
func attachSubcommandGuards(c *cobra.Command) {
	// cobra's own help command takes a command name: NoArgs would break
	// `help <cmd>` whenever it exists by the time this runs.
	if c.Name() == "help" && c.Parent() != nil && !c.Parent().HasParent() {
		return
	}
	for _, sub := range c.Commands() {
		attachSubcommandGuards(sub)
	}
	// Capture runnability before the group guard below potentially installs a
	// synthetic RunE — otherwise a pure group command would look "runnable"
	// by the time we get to the NoArgs check, and cobra.NoArgs would replace
	// the synthetic RunE's own usageError-wrapped "unknown subcommand"
	// message with cobra's plain "unknown command" one before RunE ever runs
	// (ValidateArgs happens first). Groups keep their existing behavior.
	wasRunnable := c.Runnable()
	if c.HasSubCommands() && c.Run == nil && c.RunE == nil {
		c.RunE = func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			return &usageError{fmt.Errorf("unknown subcommand %q for %q", args[0], cmd.CommandPath())}
		}
	}
	// Defaulting nil Args to NoArgs is only safe because a command that
	// legitimately takes a positional is required to set Args itself —
	// TestArgsUseConsistencyAcrossTree (cmd/args_positional_test.go) fails CI
	// if a Use string documenting "<id>" isn't backed by a matching Args. Do
	// not remove this stamp; it's what makes leaving Args unset elsewhere safe.
	if wasRunnable && c.Args == nil {
		c.Args = cobra.NoArgs
	}
}

// completionOutputWrapped marks a completion subcommand whose RunE already
// goes through wrapOutputErr, so a repeat call does not wrap it twice.
const completionOutputWrapped = "c1i/completion-output-wrapped"

// wrapCompletionOutput routes the completion scripts' write errors through
// wrapOutputErr: cobra returns the raw EPIPE, which would otherwise exit 1 on
// a closed pipe instead of 0 like every other read-only command.
func wrapCompletionOutput(root *cobra.Command) {
	for _, c := range root.Commands() {
		if c.Name() != "completion" {
			continue
		}
		for _, sub := range c.Commands() {
			if sub.RunE == nil || sub.Annotations[completionOutputWrapped] != "" {
				continue
			}
			runE := sub.RunE
			sub.RunE = func(cmd *cobra.Command, args []string) error {
				return wrapOutputErr(runE(cmd, args))
			}
			if sub.Annotations == nil {
				sub.Annotations = map[string]string{}
			}
			sub.Annotations[completionOutputWrapped] = "true"
		}
	}
}

// appliedState is a mutation error's `applied`: whether the change reached
// the server. It renders as false, true or "unknown".
type appliedState int

const (
	appliedFalse appliedState = iota
	appliedTrue
	appliedUnknown
)

func (a appliedState) MarshalJSON() ([]byte, error) {
	switch a {
	case appliedTrue:
		return []byte("true"), nil
	case appliedUnknown:
		return []byte(`"unknown"`), nil
	default:
		return []byte("false"), nil
	}
}

// batchSummary is the summary a batch's final error carries.
type batchSummary struct {
	Succeeded    int
	Failed       int
	NotAttempted []string
}

// mutationError is every error cmd/mutation.go returns. A non-zero exit
// overrides classification: a batch summary wraps no per-id error.
type mutationError struct {
	err     error
	applied appliedState
	steps   []stepResult
	exit    int
	batch   *batchSummary
}

func (e *mutationError) Error() string { return e.err.Error() }
func (e *mutationError) Unwrap() error { return e.err }

// appliedAfter marks err, a failure after a command outside the mutation
// helpers changed state, as applied; what names the change. An error that
// already carries an applied state keeps it.
func appliedAfter(what string, err error) error {
	if err == nil {
		return nil
	}
	if me := (*mutationError)(nil); errors.As(err, &me) {
		return err
	}
	return &mutationError{err: fmt.Errorf("%s but %w", what, err), applied: appliedTrue}
}

// exitCode classifies err into a stable process exit code.
func exitCode(err error) int {
	if err == nil {
		return exitOK
	}
	var me *mutationError
	if errors.As(err, &me) && me.exit != 0 {
		return me.exit
	}
	var stepUp *stepUpRequiredError
	if errors.As(err, &stepUp) {
		return exitError
	}
	var rn *refNotFoundError
	if errors.As(err, &rn) && rn.notFound == nil {
		return exitNotFound
	}
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		switch {
		case apiErr.StatusCode == 401 || apiErr.StatusCode == 403:
			return exitAuth
		case apiErr.StatusCode == 404:
			return exitNotFound
		case apiErr.StatusCode == 429:
			return exitRateLimited
		// 408 and 499 both mean the request ended without the caller having
		// done anything wrong, so neither is a usage error; and neither is
		// evidence that C1 itself failed, so neither is exitServer. Both
		// fall to the generic exitError. (This API has been observed to
		// produce both, from different error paths.)
		case apiErr.StatusCode == 408 || apiErr.StatusCode == 499:
			return exitError
		// Every other 4xx (400, 409, 413, 414, 422, ...) means the caller sent
		// something the server rejected -- a usage error, not exitError. A
		// per-status list would drift; this rule covers whatever the API adds
		// next too.
		case apiErr.StatusCode >= 400 && apiErr.StatusCode < 500:
			return exitUsage
		case apiErr.StatusCode >= 500:
			return exitServer
		default:
			return exitError
		}
	}
	// Ahead of AuthError, which wraps it: a half-set credential pair is a bad
	// environment, not a rejected credential.
	if errors.Is(err, keychain.ErrPartialEnv) {
		return exitUsage
	}
	var authErr *client.AuthError
	if errors.As(err, &authErr) {
		return exitAuth
	}
	var pathErr *client.PathError
	if errors.As(err, &pathErr) {
		return exitUsage
	}
	var redirErr *client.RedirectError
	if errors.As(err, &redirErr) {
		return exitUsage
	}
	var redirLoopErr *client.RedirectLoopError
	if errors.As(err, &redirLoopErr) {
		return exitServer
	}
	var toolErr *toolExecutionError
	if errors.As(err, &toolErr) {
		return exitToolError
	}
	var upstreamErr *upstreamError
	if errors.As(err, &upstreamErr) {
		return exitUpstream
	}
	var stuckErr *stuckPaginationCursorError
	if errors.As(err, &stuckErr) {
		return exitServer
	}
	if errors.Is(err, keychain.ErrInvalidRefuseFileCredential) {
		return exitUsage
	}
	var nonJSONErr *nonJSONResponseError
	if errors.As(err, &nonJSONErr) || errors.Is(err, tokensource.ErrBadTokenResponse) {
		return exitServer
	}
	var usageErr *usageError
	if errors.As(err, &usageErr) {
		return exitUsage
	}
	// A leftover helper's message embeds the server's error text, which the
	// usage-message sniff below could misread.
	var leftErr *helperLeftError
	if errors.As(err, &leftErr) {
		return exitError
	}
	if isCobraUsageError(err) {
		return exitUsage
	}
	// Last, so any other failure joined with the closed pipe keeps its code.
	if onlyBrokenPipe(err) {
		return exitOK
	}
	return exitError
}

// onlyBrokenPipe reports whether every branch of err ends in a
// brokenPipeError. A mutationError qualifies only as a bare applied: false
// (a dry-run preview); runExitCode still exits 1 unless nothing was sent.
func onlyBrokenPipe(err error) bool {
	switch e := err.(type) {
	case *brokenPipeError:
		return true
	case *mutationError:
		return e.applied == appliedFalse && e.exit == 0 && len(e.steps) == 0 && e.batch == nil && onlyBrokenPipe(e.err)
	case interface{ Unwrap() []error }:
		errs := e.Unwrap()
		for _, x := range errs {
			if !onlyBrokenPipe(x) {
				return false
			}
		}
		return len(errs) > 0
	case interface{ Unwrap() error }:
		return onlyBrokenPipe(e.Unwrap())
	}
	return false
}

// runExitCode is exitCode for the command that ran: a closed pipe exits 0
// only on a command that changes no state, or a preview of one.
func runExitCode(ran *cobra.Command, err error) int {
	ec := exitCode(err)
	if ec == exitOK && err != nil && changesState(ran) && !previewOnly(ran) {
		return exitError
	}
	return ec
}

// isCobraUsageError matches the usage failures cobra returns as plain errors
// (not through FlagErrorFunc): unknown command, unknown/malformed flag, missing
// required flag, and wrong argument count. These are only checked after the
// typed API/auth/usage errors above, so an API error body containing one of
// these substrings can't be misclassified.
func isCobraUsageError(err error) bool {
	msg := err.Error()
	for _, p := range []string{
		"unknown command",
		"unknown flag",
		"unknown shorthand flag",
		"required flag(s)",
		"flag needs an argument",
		"invalid argument",
		"arg(s)", // cobra's ExactArgs/MinimumNArgs/etc. messages
	} {
		if strings.Contains(msg, p) {
			return true
		}
	}
	return false
}

// writeError renders err to w. With format=="json" it emits one JSON object
// ({error, and for API errors status/method/path/body}); otherwise the familiar
// "Error: <msg>" text line. ran is the command that ran: a mutating one's
// errors carry `applied`, false unless the helper's error says otherwise; any
// other command's carry it only from a mutationError (a write after an auth or
// upgrade change).
func writeError(w io.Writer, err error, format string, ran *cobra.Command) {
	if f, _ := errorFormatFlag.parse(format); f == "json" {
		obj := errorObject(err)
		me := (*mutationError)(nil)
		hasMutationErr := errors.As(err, &me)
		if isMutating(ran) || hasMutationErr {
			obj["applied"] = appliedFalse
			if hasMutationErr {
				obj["applied"] = me.applied
				if me.steps != nil {
					obj["steps"] = me.steps
				}
				if me.batch != nil {
					obj["succeeded"] = me.batch.Succeeded
					obj["failed"] = me.batch.Failed
					obj["notAttempted"] = me.batch.NotAttempted
				}
			}
		}
		if b, mErr := json.Marshal(obj); mErr == nil {
			_, _ = fmt.Fprintln(w, string(b))
			return
		}
	}
	_, _ = fmt.Fprintf(w, "Error: %s\n", escapeControl(displayError(err).Error()))
}

// errorObject is err's JSON form, without `applied`.
func errorObject(err error) map[string]any {
	obj := map[string]any{"error": displayError(err).Error()}
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		obj["status"] = apiErr.StatusCode
		obj["method"] = apiErr.Method
		obj["path"] = redact.Path(apiErr.Path)
		if apiErr.Body != "" {
			obj["body"] = rawJSONOrString(redact.Body(apiErr.Body))
		}
	}
	return obj
}

// writeBatchItemError reports one batch id's failure as it happens: a per-id
// object in JSON mode; in text mode "<noun> <id>: <err>", only when batching,
// since a lone id's error is the one returned.
func writeBatchItemError(cmd *cobra.Command, noun, id string, err error, applied appliedState, many bool) {
	w := cmd.ErrOrStderr()
	if stderrIsJSON() {
		obj := errorObject(err)
		obj["id"] = id
		obj["applied"] = applied
		writeJSONLine(w, obj)
		return
	}
	if many {
		_, _ = fmt.Fprintf(w, "%s\n", escapeControl(fmt.Sprintf("%s %s: %v", noun, id, displayError(err))))
	}
}

// displayError returns the error to print. A *client.PathError never reaches
// the wire — do() refuses the request before sending — so any "API error:"
// (or similar) prefix a call site wrapped it in is a false claim; print the
// PathError's own message instead of the full wrapped chain. A
// *client.RedirectError and *client.RedirectLoopError get the same
// treatment: both are the client's own refusal to follow a 3xx (outright, or
// after chasing a canonicalization chain too far), not a response the
// wrapping "API error:" prefix accurately describes either.
func displayError(err error) error {
	var pathErr *client.PathError
	if errors.As(err, &pathErr) {
		return pathErr
	}
	var redirErr *client.RedirectError
	if errors.As(err, &redirErr) {
		return redirErr
	}
	var redirLoopErr *client.RedirectLoopError
	if errors.As(err, &redirLoopErr) {
		return redirLoopErr
	}
	return err
}

// rawJSONOrString embeds s as structured JSON when it is a JSON object/array, so
// an API error body isn't double-escaped into a string; otherwise returns the
// plain string.
func rawJSONOrString(s string) any {
	t := strings.TrimSpace(s)
	if (strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")) && json.Valid([]byte(t)) {
		return json.RawMessage(t)
	}
	return s
}
