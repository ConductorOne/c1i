package cmd

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// defaultCredentialExpiry bounds a browser-login credential by default. A
// credential with no expiry is what this change exists to stop creating
// silently; --no-expiry remains available for offline installs.
const (
	defaultCredentialExpiry = "720h"
	// maxCredentialLifetime bounds a credential so a typo cannot request an
	// effectively permanent one; the server may impose a tighter limit.
	maxCredentialLifetime = 100 * 365 * 24 * time.Hour
)

// credentialExpiry returns the protobuf-duration string to send as a personal
// client's `expires`, or "" for no expiry.
func credentialExpiry(cmd *cobra.Command) (string, error) {
	if cmd.Flags().Lookup("expires") == nil {
		return "", nil
	}
	explicit := flagGiven(cmd, "expires")
	noExpiry := false
	if cmd.Flags().Lookup("no-expiry") != nil {
		noExpiry, _ = cmd.Flags().GetBool("no-expiry")
	}
	if noExpiry {
		if explicit {
			return "", &usageError{fmt.Errorf("--expires and --no-expiry are mutually exclusive")}
		}
		return "", nil
	}
	raw, _ := cmd.Flags().GetString("expires")
	d, err := parseCredentialLifetime(raw)
	if err != nil {
		return "", &usageError{fmt.Errorf("--expires: %w", err)}
	}
	if d == 0 {
		return "", nil
	}
	if d < time.Minute {
		return "", &usageError{fmt.Errorf("--expires must be at least a minute")}
	}
	return formatProtoDuration(d), nil
}

// parseCredentialLifetime accepts a Go duration (720h), a day count (30d), or
// none/never for no expiry.
func parseCredentialLifetime(raw string) (time.Duration, error) {
	s := strings.TrimSpace(strings.ToLower(raw))
	switch s {
	case "none", "never", "no":
		return 0, nil
	case "":
		return 0, fmt.Errorf("expiry is required")
	}
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.ParseFloat(days, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 {
			return 0, fmt.Errorf("invalid lifetime %q", raw)
		}
		d := time.Duration(n * float64(24*time.Hour))
		if d <= 0 || d > maxCredentialLifetime {
			return 0, fmt.Errorf("lifetime %q is out of range", raw)
		}
		return d, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid lifetime %q (use a duration like 720h, days like 30d, or none)", raw)
	}
	if d <= 0 {
		return 0, fmt.Errorf("lifetime must be positive; use none for no expiry")
	}
	if d > maxCredentialLifetime {
		return 0, fmt.Errorf("lifetime %q is out of range", raw)
	}
	return d, nil
}
