package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/spf13/cobra"
)

// policyStepMode says whether an action's request needs a policy step id.
type policyStepMode int

const (
	stepUnused   policyStepMode = iota // the endpoint takes no policyStepId
	stepOptional                       // send it when it can be resolved, omit otherwise
	stepRequired                       // the server rejects the call without it
)

// taskAction describes one POST /api/v1/tasks/{id}/action/{verb} command.
// These fields are all the commands differ by, so they share one RunE.
type taskAction struct {
	verb string // the path segment, e.g. "restart"
	step policyStepMode
	// extraBody adds fields beyond comment/policyStepId, and may reject bad
	// flag combinations. Runs before any client is built, so it exits 2.
	extraBody func(cmd *cobra.Command, body map[string]any) error
	// preReads adds pre-send reads beyond the step lookup, e.g. checking that
	// a flag names a real user. Runs before the send, on a dry run too unless
	// the returned preRead says otherwise.
	preReads func(cmd *cobra.Command) []preRead
	// stepCheck rejects a current step the verb must not act on. It runs after
	// the lookup and before the send; an explicit --policy-step-id bypasses it.
	stepCheck func(taskID string, taskData []byte) error
}

// runTaskAction is the shared RunE. Flags are validated before a client is
// built, so a usage error exits 2 rather than failing on credentials. The
// response's .state is the task before the action, not the outcome.
func (a taskAction) runTaskAction(cmd *cobra.Command, args []string) error {
	var comment string
	if cmd.Flags().Lookup("comment") != nil {
		comment, _ = cmd.Flags().GetString("comment")
	}

	body := map[string]any{}
	if a.extraBody != nil {
		if err := a.extraBody(cmd, body); err != nil {
			return err
		}
	}

	taskID := args[0]
	if comment != "" {
		body["comment"] = comment
	}
	// A verified step-up transaction turns the plain approve into the
	// step-up action; the flag exists only on approve.
	verb := a.verb
	stepUpTxn := ""
	if f := cmd.Flags().Lookup("step-up-transaction-id"); f != nil {
		if tx, _ := cmd.Flags().GetString("step-up-transaction-id"); tx != "" {
			stepUpTxn = tx
			body["stepUpTransactionId"] = tx
			verb = "approve-with-step-up"
		}
	}
	m := mutation{Method: http.MethodPost, Path: client.Path("/api/v1/tasks/%s/action/%s", taskID, verb), Body: body}
	var taskData []byte
	var resolvedStepID string
	var opts []mutationOpt
	explicitStep := ""
	if a.step != stepUnused {
		// An explicit step needs no lookup, so a preview needs no credentials.
		if explicit, _ := cmd.Flags().GetString("policy-step-id"); explicit != "" {
			explicitStep = explicit
			body["policyStepId"] = explicit
			resolvedStepID = explicit
		} else {
			opts = append(opts, withPreRead(a.stepLookup(taskID, verb, &taskData, &resolvedStepID)))
		}
	}
	// The action routes require the canonical API id, while the task GET (and
	// the guidance users follow) accepts a legacy numeric id. Canonicalize a
	// numeric id before a retry that would otherwise skip the step lookup.
	if stepUpTxn != "" && explicitStep != "" && isNumericTaskID(taskID) && !dryRunActive() {
		opts = append(opts, withPreRead(a.canonicalTaskPreRead(taskID, verb, &taskData)))
	}
	if a.preReads != nil {
		for _, p := range a.preReads(cmd) {
			opts = append(opts, withPreRead(p))
		}
	}
	if a.verb == "approve" {
		// A 200 with a redirect means C1 wants the user at the provider: the
		// approval is not confirmed, on either the plain or the retry path.
		opts = append(opts, withResponseValidation(func(baseURL string, resp []byte) error {
			var r struct {
				RedirectURL string `json:"redirectUrl"`
			}
			if json.Unmarshal(resp, &r) == nil && r.RedirectURL != "" {
				return &stepUpRequiredError{
					taskID: taskGuidanceID(taskID, taskData), taskURL: taskWebURL(baseURL, taskData, taskID),
					redirectURL: r.RedirectURL, policyStepID: resolvedStepID, comment: comment,
					err: fmt.Errorf("C1 returned a step-up redirect; the approval was not confirmed"),
				}
			}
			return nil
		}))
		opts = append(opts, withErrorMap(func(baseURL string, err error) error {
			if !client.IsStepUpRequired(err) {
				return nil
			}
			return &stepUpRequiredError{
				taskID: taskGuidanceID(taskID, taskData), taskURL: taskWebURL(baseURL, taskData, taskID),
				policyStepID: resolvedStepID, comment: comment, err: err,
			}
		}))
	}
	return sendMutation(cmd, m, opts...)
}

// taskGuidanceID is the id a retry command should use: the canonical id the
// task lookup returned, or the id the caller typed when no lookup ran.
func taskGuidanceID(typed string, data []byte) string {
	if id := taskViewID(data); id != "" {
		return id
	}
	return typed
}

// isNumericTaskID reports a legacy numeric task id. The action routes accept
// only the canonical API id; GET /api/v1/tasks accepts both.
func isNumericTaskID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// canonicalTaskPreRead resolves a numeric id to the canonical API id without
// touching the policy step, so an explicit --policy-step-id retry keeps its
// step.
func (a taskAction) canonicalTaskPreRead(taskID, verb string, capture *[]byte) preRead {
	return preRead{Run: func(ctx context.Context, c *client.Client, m *mutation) ([]resolvedID, error) {
		data, err := c.Get(ctx, client.Path("/api/v1/tasks/%s", taskID), nil)
		if err != nil {
			return nil, fmt.Errorf("resolving the task id for the step-up action: %w", err)
		}
		if capture != nil {
			*capture = data
		}
		if id := taskViewID(data); id != "" {
			m.Path = client.Path("/api/v1/tasks/%s/action/%s", id, verb)
		}
		return nil, nil
	}}
}

// stepLookup resolves the current policy step before the send, on a dry run
// too, and reports it on stderr.
func (a taskAction) stepLookup(taskID, verb string, capture *[]byte, capturedStep *string) preRead {
	return preRead{Run: func(ctx context.Context, c *client.Client, m *mutation) ([]resolvedID, error) {
		stepID, data, err := fetchCurrentPolicyStep(ctx, c, taskID, a.step == stepRequired)
		if err != nil {
			return nil, err
		}
		if capture != nil {
			*capture = data
		}
		// The GET takes a numeric id too; the action route takes only the
		// canonical one.
		if id := taskViewID(data); id != "" {
			m.Path = client.Path("/api/v1/tasks/%s/action/%s", id, verb)
		}
		if stepID == "" {
			return nil, nil
		}
		if a.stepCheck != nil {
			if err := a.stepCheck(taskID, data); err != nil {
				return nil, err
			}
		}
		m.Body.(map[string]any)["policyStepId"] = stepID
		if capturedStep != nil {
			*capturedStep = stepID
		}
		return []resolvedID{{Name: "policyStepId", Label: "policy step", ID: stepID}}, nil
	}}
}
