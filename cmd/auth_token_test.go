package cmd

import (
	"strings"
	"testing"
)

// auth token's default output is a raw token, not a JSON object. An explicit
// --fields used to be silently ignored; it must be a usage error before any
// credential or URL work.
func TestAuthTokenRejectsFields(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	r := runCLI(t, nil, nil, "auth", "token", "--fields", "access_token")
	if r.exit != exitUsage || r.err == nil || !strings.Contains(r.err.Error(), "--fields") {
		t.Fatalf("exit = %d err %v; want exit %d naming --fields (stdout %q stderr %q)", r.exit, r.err, exitUsage, r.stdout, r.stderr)
	}
}
