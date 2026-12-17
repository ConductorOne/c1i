package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/redact"
	"github.com/ConductorOne/c1i/internal/tokensource"
	"github.com/spf13/cobra"
)

// This file is the only place that sends a mutating request, runs a mutating
// command's pre-send read or --wait, or writes mutation output
// (TestMutationsWriteOnlyThroughHelper). The contract: stdout is the API's
// response, unwrapped like the family's read and never projected; --dry-run
// prints {"dryRun":true,"requests":[…]}; every error carries `applied`.

const mutatingAnnotation = "c1i/mutating"

// markMutating tags c so writeError reports `applied` for its errors, including
// ones raised before the helper runs.
func markMutating(c *cobra.Command) {
	if c.Annotations == nil {
		c.Annotations = map[string]string{}
	}
	c.Annotations[mutatingAnnotation] = "true"
}

func isMutating(c *cobra.Command) bool {
	return c != nil && c.Annotations[mutatingAnnotation] == "true"
}

const changesStateAnnotation = "c1i/changes-state"

// markChangesState tags a command that changes state outside the mutation
// helpers (credentials, the installed binary), so a closed stdout exits 1.
func markChangesState(c *cobra.Command) {
	if c.Annotations == nil {
		c.Annotations = map[string]string{}
	}
	c.Annotations[changesStateAnnotation] = "true"
}

func changesState(c *cobra.Command) bool {
	return isMutating(c) || (c != nil && c.Annotations[changesStateAnnotation] == "true")
}

const previewFlagAnnotation = "c1i/preview-flag"

// markPreviewFlag names a bool flag that makes c a report that changes nothing
// (upgrade --check), so a closed stdout exits 0 as --dry-run does.
func markPreviewFlag(c *cobra.Command, flag string) {
	if c.Annotations == nil {
		c.Annotations = map[string]string{}
	}
	c.Annotations[previewFlagAnnotation] = flag
}

// previewOnly reports whether the run that ran sent nothing: --dry-run, or
// its preview flag. State commands that cannot preview refuse --dry-run.
func previewOnly(ran *cobra.Command) bool {
	if dryRunActive() {
		return true
	}
	if ran == nil || ran.Annotations[previewFlagAnnotation] == "" {
		return false
	}
	on, _ := ran.Flags().GetBool(ran.Annotations[previewFlagAnnotation])
	return on
}

// unwrapRule is how a response becomes the printed document; the zero value is
// byID("id"). It must match the family's read.
type unwrapRule struct {
	idKey, named string
	raw          bool
}

func byID(key string) unwrapRule  { return unwrapRule{idKey: key} }
func named(key string) unwrapRule { return unwrapRule{named: key} }
func raw() unwrapRule             { return unwrapRule{raw: true} }

func (u unwrapRule) apply(data []byte) []byte {
	switch {
	case u.raw:
		return data
	case u.named != "":
		return unwrapNamedEnvelope(data, u.named)
	case u.idKey != "":
		return unwrapEnvelope(data, u.idKey)
	default:
		return unwrapEnvelope(data, "id")
	}
}

// mutation is one write request.
type mutation struct {
	Method  string     // never GET
	Path    string     // built with client.Path
	Body    any        // untyped nil = no body
	RawBody []byte     // api only; sent verbatim
	Unwrap  unwrapRule // zero = byID("id")
}

// resolvedID is an id a pre-send read looked up on the caller's behalf. It is
// reported on stderr only: "Resolved <Label>: <ID>".
type resolvedID struct {
	Name  string // body key, e.g. "policyStepId"
	Label string // e.g. "policy step"
	ID    string
}

// preRead is a read the helper runs before the send, on a --dry-run too, so a
// preview refuses what a real run refuses. It may modify m; it must not write.
type preRead struct {
	Run func(ctx context.Context, c *client.Client, m *mutation) ([]resolvedID, error)
}

type secretKind int

const (
	secretNone secretKind = iota
	secretSPCredential
	secretAutomationWebhook
	secretConnectorCredential
	secretReportRun
	secretBridgeCredential
	secretDecoy
)

type mutationOpts struct {
	preReads        []preRead
	respond         func(c *client.Client, resp []byte) writeOutcome
	waitEnabled     bool
	printWaitResult bool
	secret          secretKind
	mapErr          func(baseURL string, err error) error
	validate        func(baseURL string, resp []byte) error
	batchVerb       string
	batchNoun       string
}

type mutationOpt func(*mutationOpts)

func withPreRead(p preRead) mutationOpt {
	return func(o *mutationOpts) { o.preReads = append(o.preReads, p) }
}

// writeOutcome is what a command makes of a successful write's response.
type writeOutcome struct {
	// Wait is polled when --wait is on; a zero Poll means nothing to wait for.
	Wait waitOp[[]string]
	// Err is a partial failure of a write that was applied. It is reported
	// after the wait, whether or not --wait was given.
	Err error
}

// withResponse reads the write's raw 2xx response. waitEnabled says whether
// Wait is polled. withWait also sets respond; the last one passed wins.
func withResponse(f func(c *client.Client, resp []byte) writeOutcome, waitEnabled bool) mutationOpt {
	return func(o *mutationOpts) { o.respond, o.waitEnabled = f, waitEnabled }
}

// withWait polls build's op after a successful write when enabled; an op with
// no Poll is skipped.
func withWait(build func(c *client.Client) waitOp[[]string], enabled bool) mutationOpt {
	return withResponse(func(c *client.Client, _ []byte) writeOutcome { return writeOutcome{Wait: build(c)} }, enabled)
}

// withWaitResultOutput makes --wait's final satisfying value (Wait's last Poll
// result) the command's document: printed as pretty JSON in place of the
// write's response, which for these commands is an empty acknowledgement, and
// two documents on stdout would break json.Unmarshal and `jq '.[0]'`. Without
// --wait the response prints as usual; the response is validated either way.
// Opt-in: most --wait ops carry a bare state string, not a document worth
// printing (executionDoneWaitOp's AUTOMATION_EXECUTION_STATE_DONE isn't
// valid JSON), so this only runs for a command that asks for it.
func withWaitResultOutput() mutationOpt {
	return func(o *mutationOpts) { o.printWaitResult = true }
}

// withResponseValidation runs before a successful write is printed, for a 2xx
// whose body shows the change was not confirmed. The applied state is unknown:
// the server may have acted, so callers must re-read before retrying.
func withResponseValidation(f func(baseURL string, resp []byte) error) mutationOpt {
	return func(o *mutationOpts) { o.validate = f }
}

// withErrorMap lets a command reclassify the server's refusal of the send. A
// returned error replaces it as is; the applied state still comes from the
// original.
func withErrorMap(f func(baseURL string, err error) error) mutationOpt {
	return func(o *mutationOpts) { o.mapErr = f }
}

// secretBearing adds the R22 wording to a failed stdout write.
func secretBearing(kind secretKind) mutationOpt {
	return func(o *mutationOpts) { o.secret = kind }
}

// withBatchWording names a batch's text-mode lines: "<noun> <id>: <err>" and
// "<verb> N of M <noun>s; K failed: …".
func withBatchWording(verb, noun string) mutationOpt {
	return func(o *mutationOpts) { o.batchVerb, o.batchNoun = verb, noun }
}

func collectMutationOpts(opts []mutationOpt) mutationOpts {
	o := mutationOpts{batchVerb: "applied", batchNoun: "request"}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// sendMutation runs one write: refuse --fields, resolve the URL, pre-send
// reads, guards, then preview or send, print, and --wait.
func sendMutation(cmd *cobra.Command, m mutation, opts ...mutationOpt) error {
	o := collectMutationOpts(opts)
	if err := refuseMutationFields(cmd); err != nil {
		return notApplied(err)
	}
	baseURL, err := GetBaseURL()
	if err != nil {
		return notApplied(err)
	}
	if err := checkMutationPath(baseURL, m); err != nil {
		return notApplied(err)
	}
	c, err := runPreReads(cmd, baseURL, &m, o)
	if err != nil {
		return notApplied(err)
	}
	req, err := prepareMutation(baseURL, m)
	if err != nil {
		return notApplied(err)
	}
	if dryRunActive() {
		return notApplied(writeMutationPreview(cmd, baseURL, []previewRequest{req}))
	}
	if c == nil {
		if c, err = newMutationClient(cmd, baseURL); err != nil {
			return notApplied(err)
		}
	}
	data, err := c.Request(cmd.Context(), m.Method, m.Path, req.Body, nil)
	if err != nil {
		wrapped := fmt.Errorf("API error: %w", err)
		if o.mapErr != nil {
			if mapped := o.mapErr(baseURL, err); mapped != nil {
				wrapped = mapped
			}
		}
		return &mutationError{err: wrapped, applied: classifyApplied(err)}
	}
	if o.validate != nil {
		if verr := o.validate(baseURL, data); verr != nil {
			return &mutationError{err: verr, applied: appliedUnknown}
		}
	}
	if o.respond == nil {
		return writeMutationResult(cmd, m, data, o.secret, false)
	}
	out := o.respond(c, data)
	// A command printing --wait's result as its document (withWaitResultOutput)
	// suppresses the write's response, an empty acknowledgement there. The
	// response is still checked, so a non-JSON 2xx stays a mutation error.
	if o.printWaitResult && o.waitEnabled && out.Wait.Poll != nil {
		if _, err := mutationResponseDoc(m, data); err != nil {
			return err
		}
	} else if err := writeMutationResult(cmd, m, data, o.secret, false); err != nil {
		return err
	}
	var waitErr error
	var waitResult []string
	if o.waitEnabled && out.Wait.Poll != nil {
		got, werr := runWait(cmd, out.Wait)
		if werr != nil {
			waitErr = fmt.Errorf("%s %s was applied; waiting for %s failed: %w", m.Method, redact.URL(m.Path), out.Wait.Subject, werr)
		} else {
			waitResult = got
		}
	}
	if err := errors.Join(waitErr, out.Err); err != nil {
		return &mutationError{err: err, applied: appliedTrue}
	}
	if o.printWaitResult && len(waitResult) > 0 {
		if err := writeRawObject(cmd, []byte(waitResult[len(waitResult)-1])); err != nil {
			return &mutationError{
				err:     fmt.Errorf("%s %s was applied but writing its status failed: %w", m.Method, redact.URL(m.Path), err),
				applied: appliedTrue,
			}
		}
	}
	return nil
}

// mutationStep is one request of a sequence. Build receives the ids earlier
// steps returned (their Placeholder on a dry run).
type mutationStep struct {
	Build       func(ids []string) mutation
	Placeholder string                            // stand-in for this step's id in a preview; "" for the last step
	ResultID    func(data []byte) (string, error) // nil for the last step
	WrapErr     func(err error, ids []string) error
}

type stepResult struct {
	Method  string       `json:"method"`
	Path    string       `json:"path"`
	Applied appliedState `json:"applied"`
}

// sendMutationSequence sends steps in order and prints only the last
// response. note explains the preview's placeholders on stderr.
func sendMutationSequence(cmd *cobra.Command, steps []mutationStep, note string, opts ...mutationOpt) error {
	o := collectMutationOpts(opts)
	if err := refuseMutationFields(cmd); err != nil {
		return notApplied(err)
	}
	baseURL, err := GetBaseURL()
	if err != nil {
		return notApplied(err)
	}
	// Every step's request is built and checked before step 1 is sent, with
	// placeholder ids; --dry-run previews these same requests.
	probeIDs := make([]string, 0, len(steps))
	reqs := make([]previewRequest, 0, len(steps))
	var placeholders []string
	for _, s := range steps {
		req, err := prepareMutation(baseURL, s.Build(probeIDs))
		if err != nil {
			return notApplied(err)
		}
		reqs = append(reqs, req)
		probeIDs = append(probeIDs, s.Placeholder)
		if s.Placeholder != "" {
			placeholders = append(placeholders, s.Placeholder)
		}
	}
	c, err := runPreReads(cmd, baseURL, nil, o)
	if err != nil {
		return notApplied(err)
	}
	if dryRunActive() {
		if err := writeMutationPreview(cmd, baseURL, reqs); err != nil {
			return notApplied(err)
		}
		if len(placeholders) > 0 && note != "" {
			notice(cmd, noticePlaceholders, note, map[string]any{"placeholders": placeholders})
		}
		return nil
	}
	if c == nil {
		if c, err = newMutationClient(cmd, baseURL); err != nil {
			return notApplied(err)
		}
	}
	ids := make([]string, 0, len(steps))
	var done []stepResult
	fail := func(s mutationStep, err error, applied appliedState) error {
		if s.WrapErr != nil {
			err = s.WrapErr(err, ids)
		}
		for _, d := range done {
			if d.Applied == appliedTrue {
				applied = appliedTrue
			}
		}
		return &mutationError{err: err, applied: applied, steps: done}
	}
	for i, s := range steps {
		m := s.Build(ids)
		req, err := prepareMutation(baseURL, m)
		if err != nil {
			return fail(s, err, appliedFalse)
		}
		data, err := c.Request(cmd.Context(), m.Method, m.Path, req.Body, nil)
		if err != nil {
			a := classifyApplied(err)
			done = append(done, stepResult{m.Method, m.Path, a})
			return fail(s, fmt.Errorf("API error: %w", err), a)
		}
		done = append(done, stepResult{m.Method, m.Path, appliedTrue})
		if i == len(steps)-1 {
			if err := writeMutationResult(cmd, m, data, o.secret, false); err != nil {
				var me *mutationError
				if errors.As(err, &me) {
					me.steps = done
				}
				return err
			}
			return nil
		}
		id, err := s.ResultID(data)
		if err != nil {
			return fail(s, err, appliedTrue)
		}
		ids = append(ids, id)
	}
	return nil
}

// sendMutationBatch sends one mutation per addressed id (label(i)) and prints
// one compact line per applied id. idKey is the per-line id path.
func sendMutationBatch(cmd *cobra.Command, ms []mutation, idKey string, label func(int) string, opts ...mutationOpt) error {
	o := collectMutationOpts(opts)
	_ = idKey // asserted by TestBatchLinesCarryAddressedID
	labels := make([]string, len(ms))
	for i := range ms {
		labels[i] = label(i)
	}
	if err := refuseMutationFields(cmd); err != nil {
		return notApplied(err)
	}
	baseURL, err := GetBaseURL()
	if err != nil {
		return notApplied(err)
	}
	// R17: any failure before the first send reports the offending id and
	// lists every id as not attempted, with that failure's own exit code.
	unsent := func(i int, err error) error {
		writeBatchItemError(cmd, o.batchNoun, labels[i], err, appliedFalse, len(ms) > 1)
		return &mutationError{err: err, applied: appliedFalse, exit: exitCode(err), batch: &batchSummary{NotAttempted: labels}}
	}
	for i := range ms {
		if err = checkMutationPath(baseURL, ms[i]); err != nil {
			return unsent(i, err)
		}
	}
	var c *client.Client
	reqs := make([]previewRequest, len(ms))
	for i := range ms {
		if c, err = runPreReadsWith(cmd, baseURL, &ms[i], o, c); err != nil {
			return unsent(i, err)
		}
		if reqs[i], err = prepareMutation(baseURL, ms[i]); err != nil {
			return unsent(i, err)
		}
	}
	if dryRunActive() {
		return notApplied(writeMutationPreview(cmd, baseURL, reqs))
	}
	if c == nil {
		if c, err = newMutationClient(cmd, baseURL); err != nil {
			return notApplied(err)
		}
	}

	var (
		firstErr  error
		firstCode int
		failed    int
		succeeded int
		anyTrue   bool
		anyUnk    bool
	)
	record := func(i int, err error, a appliedState) {
		failed++
		if firstErr == nil {
			firstErr, firstCode = err, exitCode(err)
		}
		anyTrue = anyTrue || a == appliedTrue
		anyUnk = anyUnk || a == appliedUnknown
		writeBatchItemError(cmd, o.batchNoun, labels[i], err, a, len(ms) > 1)
	}
	summary := func(msg string, code int, notAttempted []string) error {
		a := appliedFalse
		switch {
		case anyTrue || succeeded > 0:
			a = appliedTrue
		case anyUnk:
			a = appliedUnknown
		}
		if notAttempted == nil {
			notAttempted = []string{}
		}
		return &mutationError{
			err:     errors.New(msg),
			applied: a,
			exit:    code,
			batch:   &batchSummary{Succeeded: succeeded, Failed: failed, NotAttempted: notAttempted},
		}
	}
	total := len(ms)
	head := func() string {
		return fmt.Sprintf("%s %d of %d %ss; %d failed", o.batchVerb, succeeded, total, o.batchNoun, failed)
	}
	for i, m := range ms {
		if cmd.Context().Err() != nil {
			return summary(head()+": "+cmd.Context().Err().Error(), exitCode(cmd.Context().Err()), labels[i:])
		}
		data, err := c.Request(cmd.Context(), m.Method, m.Path, reqs[i].Body, nil)
		if err != nil {
			record(i, fmt.Errorf("API error: %w", err), classifyApplied(err))
			if cmd.Context().Err() != nil {
				return summary(head()+": "+firstErr.Error(), firstCode, labels[i+1:])
			}
			continue
		}
		if err := writeMutationResult(cmd, m, data, o.secret, true); err != nil {
			var nj *nonJSONResponseError
			if errors.As(err, &nj) {
				record(i, err, appliedTrue)
				continue
			}
			record(i, err, appliedTrue)
			return summary(head()+"; output failed: "+err.Error(), exitError, labels[i+1:])
		}
		succeeded++
	}
	if failed == 0 {
		return nil
	}
	if total == 1 && !stderrIsJSON() {
		return summary(firstErr.Error(), firstCode, nil)
	}
	return summary(head()+": "+firstErr.Error(), firstCode, nil)
}

func newMutationClient(cmd *cobra.Command, baseURL string) (*client.Client, error) {
	c, err := newClient(cmd, baseURL)
	if err != nil {
		return nil, fmt.Errorf("authentication failed: %w", err)
	}
	return c, nil
}

func runPreReads(cmd *cobra.Command, baseURL string, m *mutation, o mutationOpts) (*client.Client, error) {
	return runPreReadsWith(cmd, baseURL, m, o, nil)
}

// runPreReadsWith runs o's pre-send reads, building a client (reusing c) only
// when there is one.
func runPreReadsWith(cmd *cobra.Command, baseURL string, m *mutation, o mutationOpts, c *client.Client) (*client.Client, error) {
	for _, p := range o.preReads {
		if c == nil {
			var err error
			if c, err = newMutationClient(cmd, baseURL); err != nil {
				return nil, err
			}
		}
		if m == nil {
			m = &mutation{}
		}
		resolved, err := p.Run(cmd.Context(), c, m)
		if err != nil {
			return nil, err
		}
		for _, r := range resolved {
			notice(cmd, noticeResolved, fmt.Sprintf("Resolved %s: %s", r.Label, r.ID),
				map[string]any{"name": r.Name, "id": r.ID})
		}
	}
	return c, nil
}

// refuseMutationFields: mutation output is never projected, so an explicit
// --fields (even "") is a usage error. A valid C1I_FIELDS alone is ignored
// (a malformed one already failed in validateGlobalSettings).
func refuseMutationFields(cmd *cobra.Command) error {
	if f := cmd.Flags().Lookup("fields"); f != nil && f.Changed {
		return &usageError{errors.New("--fields does not apply to this output, which is never projected; drop --fields and extract with jq")}
	}
	return nil
}

// previewRequest is one request as it would be sent.
type previewRequest struct {
	Method string          `json:"method"`
	URL    string          `json:"url"`
	Body   json.RawMessage `json:"body,omitempty"`
}

// prepareMutation marshals m's body once and applies the send-time guards
// (G1 as a usage error, G2 as the client's *PathError).
func prepareMutation(baseURL string, m mutation) (previewRequest, error) {
	body, err := marshalMutationBody(m)
	if err != nil {
		return previewRequest{}, err
	}
	if err := checkMutationPath(baseURL, m); err != nil {
		return previewRequest{}, err
	}
	return previewRequest{Method: m.Method, URL: baseURL + m.Path, Body: body}, nil
}

// checkMutationPath is the send-time path guard alone. Callers run it before
// any pre-read, so a bad id is refused without a request.
func checkMutationPath(baseURL string, m mutation) error {
	return checkMutationRequest(m.Method, baseURL+m.Path)
}

func checkMutationRequest(method, rawURL string) error {
	err := client.CheckRequest(method, rawURL)
	var pe *client.PathError
	if err != nil && !errors.As(err, &pe) {
		redact.ErrorURL(err)
		return &usageError{fmt.Errorf("building %s %s: %w", method, redact.URL(rawURL), err)}
	}
	return err
}

// marshalMutationBody returns the bytes to send, nil for no body. Only an
// untyped-nil Body with no RawBody means no body; a typed-nil map or slice is
// sent as {} or [], and anything else marshaling to null is refused.
func marshalMutationBody(m mutation) ([]byte, error) {
	if m.RawBody != nil {
		return m.RawBody, nil
	}
	if m.Body == nil {
		return nil, nil
	}
	b, err := json.Marshal(m.Body)
	if err != nil {
		return nil, fmt.Errorf("encoding request body: %w", err)
	}
	if string(b) == "null" {
		switch reflect.ValueOf(m.Body).Kind() {
		case reflect.Map:
			return []byte("{}"), nil
		case reflect.Slice:
			return []byte("[]"), nil
		}
		return nil, fmt.Errorf("refusing to send %s %s: the request body encodes to null", m.Method, redact.URL(m.Path))
	}
	return b, nil
}

// previewOutput is the --dry-run document. Upgrade is set only by `upgrade`.
type previewOutput struct {
	DryRun   bool             `json:"dryRun"`
	Requests []previewRequest `json:"requests"`
	Upgrade  *upgradeReport   `json:"upgrade,omitempty"`
}

const noticeNothingSent = "dry run: nothing was sent"

// writeMutationPreview prints the --dry-run document and its stderr notice.
func writeMutationPreview(cmd *cobra.Command, baseURL string, reqs []previewRequest) error {
	_ = baseURL // reqs carry the full URL
	return writePreviewDoc(cmd, previewOutput{DryRun: true, Requests: reqs}, noticeNothingSent)
}

// writePreviewDoc is the one preview writer and the one place a preview masks
// secrets: every URL in doc is masked here, so no caller can skip it.
func writePreviewDoc(cmd *cobra.Command, doc previewOutput, noticeText string) error {
	doc.Requests = redactPreviewBodies(doc.Requests)
	if doc.Upgrade != nil { // asset_url is the one URL; destination is a path, shown as is
		u := *doc.Upgrade
		u.AssetURL = redact.URL(u.AssetURL)
		doc.Upgrade = &u
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // bodies are shown as sent, apart from secrets
	if err := enc.Encode(doc); err != nil {
		return fmt.Errorf("encoding dry-run preview: %w", err)
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, bytes.TrimSpace(buf.Bytes()), "", "  "); err != nil {
		return fmt.Errorf("encoding dry-run preview: %w", err)
	}
	pretty.WriteByte('\n')
	if _, err := cmd.OutOrStdout().Write(pretty.Bytes()); err != nil {
		return wrapOutputErr(err)
	}
	notice(cmd, noticeDryRun, noticeText, nil)
	return nil
}

// redactPreviewBodies masks the requests of a preview (called by
// writePreviewDoc). A body with no secret key keeps its bytes.
func redactPreviewBodies(reqs []previewRequest) []previewRequest {
	out := make([]previewRequest, len(reqs))
	copy(out, reqs)
	for i, r := range out {
		out[i].URL = redact.URL(r.URL)
		if len(r.Body) == 0 {
			continue
		}
		if !json.Valid(r.Body) {
			out[i].Body = json.RawMessage(`"[redacted: not JSON]"`) // cannot be inspected, so not shown
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(r.Body))
		dec.UseNumber()
		var v any
		if dec.Decode(&v) != nil {
			continue
		}
		red := redactSecrets(v)
		if reflect.DeepEqual(v, red) {
			continue
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if enc.Encode(red) == nil {
			out[i].Body = bytes.TrimSpace(buf.Bytes())
		}
	}
	return out
}

// previewProbeIfDryRun previews a probe POST (which is not a mutation, so it
// does not go through sendMutation) instead of sending it, and reports whether
// it did. Secret-valued keys in the body are masked: a probe's body carries
// the credentials under test.
func previewProbeIfDryRun(cmd *cobra.Command, baseURL, path string, body map[string]any) (bool, error) {
	if !dryRunActive() {
		return false, nil
	}
	req, err := prepareMutation(baseURL, mutation{Method: http.MethodPost, Path: path, Body: body})
	if err != nil {
		return true, err
	}
	return true, writeMutationPreview(cmd, baseURL, []previewRequest{req})
}

// maskValue reports whether the value under key k (folded sk) is a credential.
// An object under an auth-arm key or a "credential(s)" key is a container, not
// a payload: it is recursed into so its own credential fields are masked.
func maskValue(k, sk string, v any) bool {
	container := authArmKeys[sk] || sk == "credential" || sk == "credentials"
	if isScalar(v) {
		return authArmKeys[sk] || redact.IsSecretKey(k)
	}
	return redact.IsSecretKey(k) && !container
}

// redactSecrets returns a copy of v with the value of every secret key masked,
// whatever its JSON type; an empty value is left as is.
func redactSecrets(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			sk := redact.FoldKey(k)
			if allow, ok := previewArmFields[sk]; ok && !isScalar(e) {
				out[k] = redactArmPreview(e, allow)
			} else if !emptyJSONValue(e) && maskValue(k, sk, e) {
				out[k] = redact.Placeholder
			} else if strings.Contains(sk, "headers") {
				out[k] = redactHeaders(e)
			} else if str, ok := e.(string); ok {
				out[k] = redact.URLValue(str)
			} else {
				out[k] = redactSecrets(e)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			if str, ok := e.(string); ok {
				out[i] = redact.URLValue(str)
			} else {
				out[i] = redactSecrets(e)
			}
		}
		return out
	}
	return v
}

// previewArmFields are the non-secret create-arm fields a dry-run preview may
// show. The arm key itself is secret-named (it ends in token/credential), and
// --body-file is verbatim, so every other key under it is masked rather than
// printed just because its parent looks like a decoy input. These names are
// secret-shaped, so a non-decoy body that uses one is conservatively reduced
// to the same allow-list rather than printed.
var previewArmFields = map[string]map[string]bool{
	"accesstoken":          {"subjectuserid": true, "expiresin": true},
	"userclientcredential": {"userid": true},
}

// redactArmPreview prints only allow-listed fields under a secret-named create
// arm; every other value is masked, including arrays and nested objects.
func redactArmPreview(v any, allow map[string]bool) any {
	obj, ok := v.(map[string]any)
	if !ok {
		return redact.Placeholder
	}
	out := make(map[string]any, len(obj))
	for k, e := range obj {
		if emptyJSONValue(e) {
			out[k] = e
			continue
		}
		if !allow[redact.FoldKey(k)] {
			out[k] = redact.Placeholder
			continue
		}
		if str, ok := e.(string); ok {
			out[k] = redact.URLValue(str)
		} else {
			out[k] = redact.Placeholder
		}
	}
	return out
}

// authArmKeys are the auth-oneof arm names (authTemplateFlag's api names); a
// string placed directly under one is a credential.
var authArmKeys = func() map[string]bool {
	m := map[string]bool{}
	for _, v := range authTemplateFlag.values {
		m[redact.FoldKey(v.api)] = true
	}
	return m
}()

// redactHeaders masks every non-empty header value, as a {name: value} map or
// a [{name, value}] list: any header can carry a credential (Authorization,
// X-Api-Key, ...). The name fields stay.
func redactHeaders(v any) any {
	switch h := v.(type) {
	case string: // "Authorization: Bearer ..."
		return maskUnlessEmpty(h)
	case map[string]any:
		out := make(map[string]any, len(h))
		for k, e := range h {
			out[k] = maskUnlessEmpty(e)
		}
		return out
	case []any:
		out := make([]any, len(h))
		for i, e := range h {
			m, ok := e.(map[string]any)
			if !ok {
				out[i] = maskUnlessEmpty(e)
				continue
			}
			row := make(map[string]any, len(m))
			for k, f := range m {
				if n := redact.FoldKey(k); n == "name" || n == "key" || n == "headername" {
					row[k] = f
				} else {
					row[k] = maskUnlessEmpty(f)
				}
			}
			out[i] = row
		}
		return out
	}
	return v
}

func maskUnlessEmpty(v any) any {
	if emptyJSONValue(v) {
		return v
	}
	return redact.Placeholder
}

// isScalar reports a JSON value that is neither an object nor an array.
func isScalar(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return false
	}
	return true
}

func emptyJSONValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case map[string]any:
		return len(x) == 0
	case []any:
		return len(x) == 0
	}
	return false
}

// mutationResponseDoc validates a write's 2xx body and unwraps it: the
// document writeMutationResult prints. A non-JSON body is a mutation error
// (applied) because the change may have landed.
func mutationResponseDoc(m mutation, data []byte) ([]byte, error) {
	doc := bytes.TrimSpace(data)
	if len(doc) == 0 {
		doc = []byte("{}")
	}
	if !json.Valid(doc) {
		return nil, &mutationError{
			err: &nonJSONResponseError{fmt.Errorf("%s %s returned 2xx with a non-JSON body; the change may have been applied: %w",
				m.Method, redact.URL(m.Path), jsonSyntaxErr(doc))},
			applied: appliedTrue,
		}
	}
	return m.Unwrap.apply(doc), nil
}

// writeMutationResult prints U(data): pretty for a single target, compact for
// a batch line. Failures here are after the change was applied.
func writeMutationResult(cmd *cobra.Command, m mutation, data []byte, secret secretKind, compact bool) error {
	doc, err := mutationResponseDoc(m, data)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	if compact {
		err = json.Compact(&out, doc)
	} else {
		err = json.Indent(&out, doc, "", "  ")
	}
	if err != nil {
		return &mutationError{err: &nonJSONResponseError{fmt.Errorf("%s %s returned 2xx with a non-JSON body; the change may have been applied: %w", m.Method, redact.URL(m.Path), err)}, applied: appliedTrue}
	}
	out.WriteByte('\n')
	if _, werr := cmd.OutOrStdout().Write(out.Bytes()); werr != nil {
		extra := secretWording(secret, doc)
		if extra != "" {
			extra = "; " + extra
		}
		return &mutationError{
			err:     fmt.Errorf("%s %s succeeded but writing its response failed: %w%s", m.Method, redact.URL(m.Path), werr, extra),
			applied: appliedTrue,
		}
	}
	return nil
}

func jsonSyntaxErr(doc []byte) error {
	var v any
	if err := json.Unmarshal(doc, &v); err != nil {
		return err
	}
	return errors.New("not exactly one JSON value")
}

func secretWording(kind secretKind, doc []byte) string {
	switch kind {
	case secretSPCredential, secretBridgeCredential:
		return "the clientSecret in this response cannot be retrieved again; revoke the credential and create a new one"
	case secretConnectorCredential:
		return "the clientSecret in this response cannot be retrieved again; run \"connectors credentials rotate\" again for a new one"
	case secretDecoy:
		return "the material in this response cannot be retrieved again; run \"decoys rotate\" for fresh material"
	case secretReportRun:
		return "the response's artifactUrl values may be signed URLs and were not delivered; re-read the report with \"reports get\""
	case secretAutomationWebhook:
		var v map[string]any
		if json.Unmarshal(doc, &v) == nil {
			for _, k := range []string{"webhookHmacSecret", "webhookCapabilityUrl"} {
				if s, ok := v[k].(string); ok && s != "" {
					return "the response's webhookHmacSecret/webhookCapabilityUrl were not delivered; re-read the automation before relying on them"
				}
			}
		}
	}
	return ""
}

// classifyApplied maps a failed send to `applied` (R32), then widens false to
// unknown when an earlier retried attempt reached the server (R36).
func classifyApplied(err error) appliedState {
	state := appliedFalse
	prior := false
	var apiErr *client.APIError
	var attempt *client.AttemptError
	hasAttempt := errors.As(err, &attempt)
	if hasAttempt {
		prior = attempt.PriorSent
	}
	// A token-request failure is not the mutation's own outcome: nothing was
	// sent by it, though an earlier retried attempt of the mutation may have been.
	if errors.As(err, new(*tokensource.MintError)) || errors.As(err, new(*tokensource.TokenError)) {
		if prior {
			return appliedUnknown
		}
		return appliedFalse
	}
	switch {
	case errors.As(err, &apiErr):
		prior = prior || apiErr.PriorSent
		if s := apiErr.StatusCode; s == http.StatusRequestTimeout || s == 499 || s >= 500 {
			state = appliedUnknown
		}
	case errors.As(err, new(*client.RedirectError)), errors.As(err, new(*client.RedirectLoopError)):
	case hasAttempt && attempt.Sent:
		state = appliedUnknown
	}
	if state == appliedFalse && prior {
		state = appliedUnknown
	}
	return state
}

func notApplied(err error) error {
	if err == nil {
		return nil
	}
	return &mutationError{err: err, applied: appliedFalse}
}

// sendRuleInsertSequence builds and sends a findings rule family's
// --insert-at sequence: list path's existing rules, shift the contiguous run
// at insertAt, insertAt+1, ... down by one (highest order first, so no two
// rules ever collide mid-move), then create newRule at insertAt. It lives
// here, not in the command file, because the list read decides how many
// steps there are — something sendMutationSequence's caller-built, static
// step list cannot do on its own — and this file is the one place allowed
// to read before a write (TestMutationsWriteOnlyThroughHelper). The list
// read happens even under --dry-run, like any other pre-send read.
func sendRuleInsertSequence(cmd *cobra.Command, path, key, orderField string, insertAt int, newRule map[string]any) error {
	// Refuse --fields and settle the create body's order spelling before the
	// list read, so a usage error never performs I/O and the injected order
	// never adds a second spelling of a field the body already sets.
	if err := refuseMutationFields(cmd); err != nil {
		return notApplied(err)
	}
	if err := setBodyField(newRule, orderField, insertAt); err != nil {
		return notApplied(err)
	}
	baseURL, err := GetBaseURL()
	if err != nil {
		return err
	}
	c, err := newClient(cmd, baseURL)
	if err != nil {
		return fmt.Errorf("authentication failed: %w", err)
	}
	data, err := c.Get(cmd.Context(), path, nil)
	if err != nil {
		return fmt.Errorf("API error listing existing rules for --insert-at: %w", err)
	}
	items, token, err := extractListAndToken(data, "list")
	if err != nil {
		return unreadablePage(fmt.Errorf("failed to parse the rule list: %w", err))
	}
	if token != "" {
		return unreadablePage(fmt.Errorf("rule list returned another page; --insert-at needs the whole family and cannot follow a cursor"))
	}
	type shiftingRule struct {
		id    string
		order int
		body  map[string]any
	}
	var rules []shiftingRule
	for _, raw := range items {
		var item map[string]any
		if err := json.Unmarshal(raw, &item); err != nil {
			return unreadablePage(fmt.Errorf("failed to parse a rule in the list: %w", err))
		}
		order, ok := jsonInt(item[orderField])
		if !ok {
			continue
		}
		id, _ := item["id"].(string)
		if id == "" {
			continue
		}
		delete(item, "createdAt")
		delete(item, "updatedAt")
		rules = append(rules, shiftingRule{id: id, order: order, body: item})
	}
	// Only the contiguous run starting at insertAt has to move. Shifting
	// everything at or after N makes a rule parked at 999 (a common catch-all)
	// block an insert even when there is a free gap at N.
	sort.SliceStable(rules, func(i, j int) bool { return rules[i].order < rules[j].order })
	var shifting []shiftingRule
	expected := insertAt
	for i := 0; i < len(rules); {
		order := rules[i].order
		if order < expected {
			i++
			continue
		}
		if order > expected {
			break // a gap: nothing to move for N
		}
		j := i
		for j < len(rules) && rules[j].order == order {
			j++
		}
		if j-i > 1 {
			return unreadablePage(fmt.Errorf("%d rules share %s %d (e.g. %s); --insert-at cannot shift them apart in one run; free one order with \"update\" first", j-i, orderField, order, rules[i].id))
		}
		if order >= 999 {
			return &usageError{fmt.Errorf("rule %s is already at the server's maximum %s 999; --insert-at cannot shift it to 1000", rules[i].id, orderField)}
		}
		shifting = append(shifting, rules[i:j]...)
		expected = order + 1
		i = j
	}
	sort.Slice(shifting, func(i, j int) bool { return shifting[i].order > shifting[j].order })

	steps := make([]mutationStep, 0, len(shifting)+1)
	for _, r := range shifting {
		from, to := r.order, r.order+1
		r.body[orderField] = to
		steps = append(steps, mutationStep{
			Build: func([]string) mutation {
				return mutation{Method: http.MethodPost, Path: client.Path(path+"/%s/update", r.id), Body: map[string]any{key: r.body}}
			},
			ResultID: func([]byte) (string, error) { return r.id, nil },
			WrapErr: func(err error, moved []string) error {
				return fmt.Errorf("shifting rule %s from %d to %d (to free %d for the new rule): %w%s", r.id, from, to, insertAt, err, movedSuffix(moved))
			},
		})
	}
	steps = append(steps, mutationStep{
		Build: func([]string) mutation {
			return mutation{Method: http.MethodPost, Path: path, Body: map[string]any{key: newRule}}
		},
		WrapErr: func(err error, moved []string) error {
			return fmt.Errorf("creating the rule at %d: %w%s", insertAt, err, movedSuffix(moved))
		},
	})
	return sendMutationSequence(cmd, steps, "")
}

// movedSuffix extends a sendRuleInsertSequence step's error with the rule
// ids already shifted (and not rolled back) before it failed.
func movedSuffix(moved []string) string {
	if len(moved) == 0 {
		return ""
	}
	return fmt.Sprintf("; already shifted (not rolled back): %s", strings.Join(moved, ", "))
}

// jsonInt reads a JSON-decoded field as an int; JSON numbers decode to
// float64 through map[string]any.
func jsonInt(v any) (int, bool) {
	f, ok := v.(float64)
	return int(f), ok
}
