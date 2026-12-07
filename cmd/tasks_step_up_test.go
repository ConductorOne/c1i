package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const stepUpStepID = "zz-step-up-1111111111111111"
const stepUpTaskID = "zz-c1i-step-up-task"

type stepUpBehavior int

const (
	stepUpOK stepUpBehavior = iota
	stepUpDeny
	stepUpRedirect
	stepUpOther412
	stepUpRerendered
)

// stepUpRefusal is C1's live answer to a plain approve on a step-up step.
const stepUpRefusal = `{"code":9,"message":"action not permitted: this approval step requires step-up authentication; use ApproveWithStepUp","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"step_up_required","domain":"stepup"}]}`

func newStepUpServer(t *testing.T, behavior stepUpBehavior) (*httptest.Server, *[]string, *[]map[string]any) {
	t.Helper()
	var paths []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"taskView":{"task":{"id":"` + stepUpTaskID + `","numericId":123,"state":"open","policy":{"current":{"id":"` + stepUpStepID + `","approval":{}}}}}}`))
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		paths = append(paths, r.URL.Path)
		bodies = append(bodies, body)
		switch behavior {
		case stepUpDeny:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(stepUpRefusal))
		case stepUpRerendered:
			// An intermediary that drops the details keeps only the message.
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":9,"message":"action not permitted: this approval step requires step-up authentication; use ApproveWithStepUp"}`))
		case stepUpOther412:
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = w.Write([]byte(`{"code":9,"message":"current policy step is not an approval","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"other","domain":"policy"}]}`))
		case stepUpRedirect:
			_, _ = w.Write([]byte(`{"redirectUrl":"https://idp.example/authorize?tx=1"}`))
		default:
			_, _ = w.Write([]byte(`{"taskView":{"task":{"id":"` + stepUpTaskID + `","state":"open"}}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &paths, &bodies
}

func TestApproveGuidesWhenStepUpRequired(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	srv, paths, _ := newStepUpServer(t, stepUpDeny)
	r := runMutationCLI(t, srv, 0, nil, "tasks", "approve", stepUpTaskID)
	if r.exit != exitError {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitError)
	}
	for _, want := range []string{"/task/123", "step-up", "--step-up-transaction-id"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, r.stderr)
		}
	}
	if len(*paths) != 1 || !strings.HasSuffix((*paths)[0], "/action/approve") {
		t.Errorf("paths = %v, want one plain approve", *paths)
	}
}

func TestApproveGuidesOnARerenderedStepUpRefusal(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	srv, _, _ := newStepUpServer(t, stepUpRerendered)
	r := runMutationCLI(t, srv, 0, nil, "tasks", "approve", stepUpTaskID)
	if r.exit != exitError {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitError)
	}
	if !strings.Contains(r.stderr, "--step-up-transaction-id") {
		t.Errorf("stderr = %q, want step-up guidance", r.stderr)
	}
}

func TestApproveWithTransactionUsesStepUpAction(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	srv, paths, bodies := newStepUpServer(t, stepUpOK)
	r := runMutationCLI(t, srv, 0, nil, "tasks", "approve", stepUpTaskID, "--step-up-transaction-id", "txn-1", "--comment", "lgtm")
	if r.exit != 0 || r.err != nil {
		t.Fatalf("exit = %d err %v", r.exit, r.err)
	}
	if len(*paths) != 1 || !strings.HasSuffix((*paths)[0], "/action/approve-with-step-up") {
		t.Fatalf("paths = %v, want approve-with-step-up", *paths)
	}
	body := (*bodies)[0]
	if body["stepUpTransactionId"] != "txn-1" || body["policyStepId"] != stepUpStepID || body["comment"] != "lgtm" {
		t.Errorf("body = %v, want transaction, step and comment", body)
	}
}

func TestApproveWithTransactionStillGuidesOnRefusal(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	srv, _, _ := newStepUpServer(t, stepUpDeny)
	r := runMutationCLI(t, srv, 0, nil, "tasks", "approve", stepUpTaskID, "--step-up-transaction-id", "txn-1")
	if r.exit != exitError {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitError)
	}
	if !strings.Contains(r.stderr, "/task/123") {
		t.Errorf("stderr = %q, want guidance", r.stderr)
	}
}

func TestApproveTreatsARedirectAsPending(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	srv, _, _ := newStepUpServer(t, stepUpRedirect)
	r := runMutationCLI(t, srv, 0, nil, "tasks", "approve", stepUpTaskID, "--step-up-transaction-id", "txn-1", "--policy-step-id", stepUpStepID, "--comment", "please approve")
	if r.exit != exitError {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitError)
	}
	for _, want := range []string{"https://idp.example/authorize?tx=1", "/task/" + stepUpTaskID, "--policy-step-id " + stepUpStepID, "--comment <same comment>"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, r.stderr)
		}
	}
}

func TestApproveNonStepUpRefusalKeepsItsClass(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	srv, _, _ := newStepUpServer(t, stepUpOther412)
	r := runMutationCLI(t, srv, 0, nil, "tasks", "approve", stepUpTaskID)
	if r.exit != exitUsage {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitUsage)
	}
	if strings.Contains(r.stderr, "--step-up-transaction-id") {
		t.Errorf("stderr = %q, want no step-up guidance", r.stderr)
	}
}

func TestApproveStepUpDryRunPreviewsTheStepUpAction(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	r := runCLI(t, nil, nil, "tasks", "approve", stepUpTaskID, "--policy-step-id", stepUpStepID, "--step-up-transaction-id", "txn-1", "--dry-run")
	if r.exit != 0 || r.err != nil {
		t.Fatalf("dry run: exit %d err %v", r.exit, r.err)
	}
	if !strings.Contains(r.stdout, "approve-with-step-up") || !strings.Contains(r.stdout, "txn-1") {
		t.Errorf("preview = %q, want the step-up action and transaction", r.stdout)
	}
}

func TestApproveRejectsBlankTransactionID(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	srv, paths, _ := newStepUpServer(t, stepUpOK)
	r := runMutationCLI(t, srv, 0, nil, "tasks", "approve", stepUpTaskID, "--step-up-transaction-id", "")
	if r.exit != exitUsage {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitUsage)
	}
	if len(*paths) != 0 {
		t.Errorf("a request was sent: %v", *paths)
	}
}

func TestApproveGuidanceKeepsExplicitStepAndComment(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	srv, _, _ := newStepUpServer(t, stepUpDeny)
	r := runMutationCLI(t, srv, 0, nil, "tasks", "approve", stepUpTaskID,
		"--policy-step-id", stepUpStepID, "--comment", "please approve")
	if r.exit != exitError {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitError)
	}
	for _, want := range []string{"/task/" + stepUpTaskID, "--policy-step-id " + stepUpStepID, "--comment <same comment>"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, r.stderr)
		}
	}
}

func TestPlainApproveTreatsARedirectAsPending(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	srv, _, _ := newStepUpServer(t, stepUpRedirect)
	r := runMutationCLI(t, srv, 0, nil, "tasks", "approve", stepUpTaskID)
	if r.exit != exitError {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitError)
	}
	if !strings.Contains(r.stderr, "https://idp.example/authorize?tx=1") {
		t.Errorf("stderr = %q, want the redirect URL", r.stderr)
	}
}

// A server-sourced numericId reaches the printed URL: it must stay one
// escaped path segment and print no control characters.
func TestApproveEscapesAHostileTaskURL(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"taskView":{"task":{"id":"` + stepUpTaskID + `","numericId":"../x?y#\u001b[2J","state":"open","policy":{"current":{"id":"` + stepUpStepID + `","approval":{}}}}}}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(stepUpRefusal))
	}))
	t.Cleanup(srv.Close)
	r := runMutationCLI(t, srv, 0, nil, "tasks", "approve", stepUpTaskID)
	if r.exit != exitError {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitError)
	}
	if strings.ContainsRune(r.stderr, 0x1b) {
		t.Errorf("stderr = %q, prints a raw control character", r.stderr)
	}
	if !strings.Contains(r.stderr, "/task/..%2Fx%3Fy%23%1B%5B2J") {
		t.Errorf("stderr = %q, want the id as one escaped path segment", r.stderr)
	}
}

func TestTaskWebURLEscapesTheSegment(t *testing.T) {
	tests := []struct{ body, id, want string }{
		{`{}`, "a/b c", "https://t.example/task/a%2Fb%20c"},
		{`{}`, "..", "https://t.example/task/%2E%2E"},
		{`{"taskView":{"task":{"numericId":"."}}}`, "x", "https://t.example/task/%2E"},
	}
	for _, tt := range tests {
		if got := taskWebURL("https://t.example", []byte(tt.body), tt.id); got != tt.want {
			t.Errorf("taskWebURL(%s, %q) = %q, want %q", tt.body, tt.id, got, tt.want)
		}
	}
}

// A legacy numeric id is accepted by the task GET but not by the
// approve-with-step-up route. The guidance must name the canonical id.
func TestApproveGuidesWithCanonicalIDForNumericTask(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	srv, _, _ := newStepUpServer(t, stepUpDeny)
	r := runMutationCLI(t, srv, 0, nil, "tasks", "approve", "123")
	if r.exit != exitError {
		t.Fatalf("exit = %d (%v), want %d", r.exit, r.err, exitError)
	}
	if strings.Contains(r.stderr, "c1i tasks approve 123 ") {
		t.Errorf("stderr = %q, still guides with the numeric id", r.stderr)
	}
	if !strings.Contains(r.stderr, "c1i tasks approve "+stepUpTaskID+" ") {
		t.Errorf("stderr = %q, want the canonical id in the retry", r.stderr)
	}
}

// An explicit --policy-step-id skips the step lookup, so a numeric id needs a
// separate read to canonicalize the retry path.
func TestApproveWithTransactionCanonicalizesNumericID(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	srv, paths, _ := newStepUpServer(t, stepUpOK)
	r := runMutationCLI(t, srv, 0, nil, "tasks", "approve", "123", "--policy-step-id", stepUpStepID, "--step-up-transaction-id", "txn-1")
	if r.exit != 0 || r.err != nil {
		t.Fatalf("exit = %d err %v", r.exit, r.err)
	}
	if len(*paths) != 1 || !strings.HasSuffix((*paths)[0], "/tasks/"+stepUpTaskID+"/action/approve-with-step-up") {
		t.Errorf("paths = %v, want the canonical task id", *paths)
	}
}

// A numeric id with an explicit step must still preview without credentials:
// canonicalization is a live-call concern, not a preview one.
func TestApproveNumericDryRunNeedsNoCredentials(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	r := runCLI(t, nil, nil, "tasks", "approve", "123", "--policy-step-id", stepUpStepID, "--step-up-transaction-id", "txn-1", "--dry-run")
	if r.exit != 0 || r.err != nil {
		t.Fatalf("dry run: exit %d err %v", r.exit, r.err)
	}
	if !strings.Contains(r.stdout, "/tasks/123/action/approve-with-step-up") {
		t.Errorf("preview = %q, want the typed numeric path", r.stdout)
	}
	if strings.Contains(r.stderr, "authentication failed") {
		t.Errorf("stderr = %q, want no credential requirement", r.stderr)
	}
}
