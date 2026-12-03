package client

import (
	"errors"
	"testing"
)

func apiErr(status int, body string) error {
	return &APIError{Method: "POST", Path: "/x", StatusCode: status, Body: body}
}

func TestIsStepUpRequired(t *testing.T) {
	details := `{"code":9,"message":"m","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"step_up_required","domain":"stepup"}]}`
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"structured detail", apiErr(412, details), true},
		{"status and reason fallback", apiErr(412, `{"message":"use ApproveWithStepUp: step_up_required"}`), true},
		{"wrong reason", apiErr(412, `{"details":[{"reason":"other","domain":"stepup"}]}`), false},
		{"wrong domain", apiErr(412, `{"details":[{"reason":"step_up_required","domain":"other"}]}`), false},
		{"server failure", apiErr(500, details), false},
		{"wrapped", errors.Join(errors.New("outer"), apiErr(412, details)), true},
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
