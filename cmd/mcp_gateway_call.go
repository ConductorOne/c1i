package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ConductorOne/c1i/internal/redact"
	"github.com/spf13/cobra"
)

var mcpGatewayCallCmd = &cobra.Command{
	Use:   "call <tool-name>",
	Short: "Invoke a tool through the MCP gateway (pretty JSON result)",
	Long: `Invoke a tool exposed by the gateway and print its raw MCP result (the
content array and isError flag). Pass arguments as a JSON object via --args.

A result with isError: true (or a malformed isError value other than null)
is printed in full to stdout and exits 7. When it has a text content block, stderr also carries a
short summary of the first one, so scripts that capture stdout and stderr
separately still see the tool's failure.

Find tool names and their input schemas with "c1i mcp gateway list-tools --full".
Tool invocations are always live; this command rejects --dry-run because it
cannot safely preview or suppress a tool's side effects, and --fields because
the raw MCP result is never projected (extract with jq).

  c1i mcp gateway call my_tool --args '{"id":"abc"}'`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := refuseMutationFields(cmd); err != nil {
			return err
		}
		if dryRunActive() {
			return &usageError{fmt.Errorf("--dry-run is unsupported for mcp gateway call: it cannot preview or suppress an MCP tool invocation")}
		}

		var raw json.RawMessage
		if argsJSON, _ := cmd.Flags().GetString("args"); argsJSON != "" {
			// MCP tool arguments must be a JSON object. json.Valid would also
			// accept an array/string/number/null, which the gateway would then
			// reject with a confusing server-side error — enforce object-ness
			// client-side as a usage error.
			var obj map[string]any
			if err := json.Unmarshal([]byte(argsJSON), &obj); err != nil {
				return &usageError{fmt.Errorf("--args must be a JSON object: %w", err)}
			}
			if obj == nil {
				// json.Unmarshal of `null` into a map succeeds and leaves it nil.
				return &usageError{fmt.Errorf("--args must be a JSON object, not null")}
			}
			raw = json.RawMessage(argsJSON)
		}

		gc, err := newGatewayClient(cmd)
		if err != nil {
			return err
		}
		result, err := gc.CallTool(cmd.Context(), args[0], raw)
		if err != nil {
			return fmt.Errorf("tools/call failed: %w", classifyGatewayError(err))
		}
		return renderCallResult(cmd, args[0], result)
	},
}

// renderCallResult prints a successful tools/call result and reports whether
// the tool itself failed. It is split out from RunE so a test can drive it
// directly against a real CallTool result without needing a full CLI
// invocation (which would additionally require authenticating through
// newGatewayClient).
//
// The full result is always printed first, exactly as before this isError
// check existed — an in-band consumer (e.g. an LLM host reading the error
// text out of the content array) must see it unchanged regardless of
// isError. Only after that do we look at isError to decide the process exit
// code, by returning a *toolExecutionError (-> exit 7) rather than nil.
func renderCallResult(cmd *cobra.Command, toolName string, result json.RawMessage) error {
	// The tool's verdict holds even when stdout is gone, so exit 7 wins.
	werr := writeRawObject(cmd, result)
	if werr != nil {
		// The tool ran; whether it changed anything is unknown.
		werr = &mutationError{err: fmt.Errorf("tool %q ran but %w", toolName, werr), applied: appliedUnknown}
	}
	var toolErr error
	switch classifyIsError(result) {
	case isErrorTrue:
		toolErr = newToolExecutionError(toolName, "reported an error (isError: true)", result)
	case isErrorMalformed:
		toolErr = newToolExecutionError(toolName, "returned a non-boolean isError value; MCP defines isError as a boolean, so this is a non-conformant server response — treating it as an error", result)
	}
	return errors.Join(werr, toolErr)
}

// newToolExecutionError builds the exit-7 diagnostic. When the result carries
// a text content block, its summary is appended so a script capturing stderr
// separately sees the tool's own error; otherwise the message points at the
// full result already printed to stdout.
func newToolExecutionError(toolName, detail string, result json.RawMessage) error {
	if summary := toolErrorSummary(result); summary != "" {
		return &toolExecutionError{fmt.Errorf("tool %q %s: %s", toolName, detail, summary)}
	}
	return &toolExecutionError{fmt.Errorf("tool %q %s; see the result printed above for details", toolName, detail)}
}

const toolErrorSummaryMax = 200

// toolErrorSummary returns the first non-empty text content block as a
// one-line, best-effort redacted summary capped at toolErrorSummaryMax runes
// plus an ellipsis when truncated.
// The full result is still printed to stdout; this is only the stderr
// diagnostic.
func toolErrorSummary(result json.RawMessage) string {
	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(result, &parsed); err != nil {
		return ""
	}
	for _, c := range parsed.Content {
		if c.Type != "text" {
			continue
		}
		text := strings.Join(strings.Fields(redact.Text(c.Text)), " ")
		if text == "" {
			continue
		}
		return truncateRunes(text, toolErrorSummaryMax)
	}
	return ""
}

// truncateRunes caps s at n runes (plus an ellipsis when truncated) without
// splitting a UTF-8 sequence, so an error summary stays valid text even when
// the tool uses non-ASCII content.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// isErrorVerdict is the result of inspecting an MCP tools/call result's
// isError field.
type isErrorVerdict int

const (
	isErrorOK        isErrorVerdict = iota // absent, null, or false: the tool call succeeded
	isErrorTrue                            // isError: true: the tool itself reported a failure
	isErrorMalformed                       // isError present but not a JSON boolean literal (non-conformant server)
)

// classifyIsError inspects an MCP tools/call result's isError field, per the
// MCP spec's CallToolResult ("isError?: boolean" —
// https://modelcontextprotocol.io/specification/2025-06-18/server/tools) —
// and reports which of three outcomes applies:
//
//   - absent, null, or the literal false -> isErrorOK (success)
//   - the literal true -> isErrorTrue (the tool itself failed; the JSON-RPC
//     call and any transport underneath it still succeeded — that's a
//     separate error class, see toolExecutionError)
//   - present but not a JSON boolean literal at all (a string, number,
//     object, or array) -> isErrorMalformed
//
// The isErrorMalformed case is a deliberate tradeoff, not an oversight: MCP
// defines isError as a boolean, so any server sending a non-boolean value is
// already non-conformant, and json.Unmarshal into a bool field fails on that
// type mismatch. Rather than let that decode failure fail open (as it used
// to — silently returning false, which reintroduced the exact "tool failure
// read as success" bug exit code 7 exists to catch), any non-boolean value is
// now treated as an error. This means a spec-violating falsy value like
// isError: 0 is reported as an error too; that tradeoff was accepted
// deliberately in favor of never failing open on a malformed server.
//
// A result that isn't a JSON object at all (or has no isError key at all —
// which json.Unmarshal treats as a top-level decode success that simply
// leaves probe.IsError untouched) is treated as isErrorOK rather than
// failing closed, matching decodeMessage's tolerance for unexpected shapes
// elsewhere in this package.
func classifyIsError(result json.RawMessage) isErrorVerdict {
	var probe struct {
		IsError json.RawMessage `json:"isError"`
	}
	if err := json.Unmarshal(result, &probe); err != nil {
		// Not a JSON object at all (array, string, number, null, or invalid/
		// empty JSON): treated as success, not failing closed.
		return isErrorOK
	}
	switch strings.TrimSpace(string(probe.IsError)) {
	case "", "null", "false":
		return isErrorOK
	case "true":
		return isErrorTrue
	default:
		return isErrorMalformed
	}
}

func init() {
	mcpGatewayCallCmd.Flags().String("args", "", "Tool arguments as a JSON object (e.g. '{\"id\":\"abc\"}')")
	allowEmpty(mcpGatewayCallCmd, emptyIsOmitted, "args")
	// A tool call cannot be known to be read-only.
	markChangesState(mcpGatewayCallCmd)
	mcpGatewayCmd.AddCommand(mcpGatewayCallCmd)
}
