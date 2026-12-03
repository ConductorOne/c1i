package client

import (
	"errors"
	"testing"
)

func apiErr(status int, body string) error {
	return &APIError{Method: "POST", Path: "/x", StatusCode: status, Body: body}
}

func TestIsStepUpRequired(t *testing.T) {
	// C1's live answer to a plain approve on a step-up step.
	details := `{"code":9,"message":"action not permitted: this approval step requires step-up authentication; use ApproveWithStepUp","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"step_up_required","domain":"stepup"}]}`
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"structured detail", apiErr(400, details), true},
		{"400 re-rendered without details", apiErr(400, `{"code":9,"message":"action not permitted: this approval step requires step-up authentication; use ApproveWithStepUp"}`), true},
		{"400 reason only", apiErr(400, `{"message":"step_up_required"}`), true},
		{"412 fallback", apiErr(412, `{"message":"use ApproveWithStepUp: step_up_required"}`), true},
		{"412 message fallback", apiErr(412, `requires step-up authentication`), true},
		{"400 other without details", apiErr(400, `{"code":9,"message":"task is closed"}`), false},
		{"400 step-up request validation", apiErr(400, `{"code":3,"message":"invalid ApproveWithStepUpRequest.StepUpTransactionId: value does not match regex pattern"}`), false},
		{"409 with the message", apiErr(409, `{"message":"use ApproveWithStepUp"}`), false},
		{"wrong reason", apiErr(400, `{"message":"use ApproveWithStepUp","details":[{"reason":"other","domain":"stepup"}]}`), false},
		{"wrong domain", apiErr(400, `{"details":[{"reason":"step_up_required","domain":"other"}]}`), false},
		{"server failure", apiErr(500, details), false},
		{"wrapped", errors.Join(errors.New("outer"), apiErr(400, details)), true},
		{"plain error", errors.New("step_up_required"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsStepUpRequired(tt.err); got != tt.want {
				t.Errorf("IsStepUpRequired = %v, want %v", got, tt.want)
			}
		})
	}
}
