package client

import (
	"encoding/json"
	"errors"
	"strings"
)

// IsStepUpRequired reports whether err is C1's refusal of a plain approval
// because the policy step requires step-up authentication. C1 answers HTTP 400
// (gRPC code 9, FailedPrecondition) with a google.rpc.ErrorInfo detail:
//
//	{"code":9,"message":"action not permitted: this approval step requires step-up authentication; use ApproveWithStepUp","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"step_up_required","domain":"stepup"}]}
//
// The structured detail is authoritative. The text fallback covers an
// intermediary that re-renders the body without details, as a 400 or a 412.
func IsStepUpRequired(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.StatusCode < 400 || apiErr.StatusCode >= 500 {
		return false
	}
	if matched, structured := stepUpErrorInfo(apiErr.Body); structured {
		return matched
	}
	if apiErr.StatusCode != 400 && apiErr.StatusCode != 412 {
		return false
	}
	for _, marker := range []string{"step_up_required", "requires step-up authentication"} {
		if strings.Contains(apiErr.Body, marker) {
			return true
		}
	}
	return false
}

// stepUpErrorInfo reports whether the body carries a google.rpc.ErrorInfo list
// and, if it does, whether one entry is the step-up refusal. A body with a
// detail list is authoritative: the reason fallback must not override a
// different domain/reason.
func stepUpErrorInfo(body string) (matched, structured bool) {
	var envelope struct {
		Details []struct {
			Reason string `json:"reason"`
			Domain string `json:"domain"`
		} `json:"details"`
	}
	if err := json.Unmarshal([]byte(body), &envelope); err != nil || len(envelope.Details) == 0 {
		return false, false
	}
	for _, d := range envelope.Details {
		if d.Domain == "stepup" && d.Reason == "step_up_required" {
			return true, true
		}
	}
	return false, true
}
