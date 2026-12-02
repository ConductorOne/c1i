package cmd

import (
	"errors"
	"testing"

	"github.com/spf13/cobra"
)

func expiryTestCmd(t *testing.T) *cobra.Command {
	t.Helper()
	c := &cobra.Command{Use: "test"}
	c.Flags().String("expires", "720h", "")
	c.Flags().Bool("no-expiry", false, "")
	return c
}

func TestCredentialExpiry(t *testing.T) {
	tests := []struct {
		name    string
		set     string
		noExp   bool
		want    string
		wantErr bool
	}{
		{name: "default is 30 days", want: "2592000s"},
		{name: "days", set: "30d", want: "2592000s"},
		{name: "hours", set: "12h", want: "43200s"},
		{name: "none", set: "none", want: ""},
		{name: "never", set: "never", want: ""},
		{name: "no-expiry flag", noExp: true, want: ""},
		{name: "both", set: "30d", noExp: true, wantErr: true},
		{name: "invalid", set: "soon", wantErr: true},
		{name: "negative", set: "-1h", wantErr: true},
		{name: "too short", set: "30s", wantErr: true},
		{name: "zero", set: "0", wantErr: true},
		{name: "zero seconds", set: "0s", wantErr: true},
		{name: "nan days", set: "nand", wantErr: true},
		{name: "overflow days", set: "1e15d", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := expiryTestCmd(t)
			if tt.set != "" {
				if err := c.Flags().Set("expires", tt.set); err != nil {
					t.Fatal(err)
				}
			}
			if tt.noExp {
				if err := c.Flags().Set("no-expiry", "true"); err != nil {
					t.Fatal(err)
				}
			}
			got, err := credentialExpiry(c)
			if tt.wantErr {
				var usage *usageError
				if !errors.As(err, &usage) {
					t.Fatalf("error = %v, want a usage error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("expiry = %q, want %q", got, tt.want)
			}
		})
	}
}
