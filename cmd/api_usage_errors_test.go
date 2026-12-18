package cmd

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// TestAPIGuardsExitUsage is a table test covering every bad flag/argument
// combination in `c1i api` that must classify as exitUsage (2), not the
// generic exitError (1) they returned before each guard was wrapped in
// &usageError{}. This repo documents 2 as "bad flags or arguments" and tells
// agents to branch on exit codes rather than parse stderr text, so a usage
// mistake landing on the generic code silently breaks that contract.
//
// Each case asserts via exitCode(err), never by string-matching the error
// text — the guard's message text is intentionally unchanged by this fix, so
// asserting on exit code (the thing the fix actually touches) is what proves
// the fix rather than the message.
func TestAPIGuardsExitUsage(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{
			name: "limit without paginate",
			args: []string{"api", "--path", "/api/v1/apps", "--limit", "5"},
		},
		{
			name: "list-key without paginate",
			args: []string{"api", "--path", "/api/v1/apps", "--list-key", "list"},
		},
		{
			name: "body and body-file mutually exclusive",
			args: []string{"api", "--path", "/api/v1/apps", "--body", `{}`, "--body-file", "/nonexistent"},
		},
		{
			name: "unsupported method",
			args: []string{"api", "--path", "/api/v1/apps", "--method", "TRACE"},
		},
		{
			name: "GET does not take a body",
			args: []string{"api", "--path", "/api/v1/apps", "--method", "GET", "--body", `{}`},
		},
		{
			name: "DELETE does not take a body without the opt-in",
			args: []string{"api", "--path", "/api/v1/apps", "--method", "DELETE", "--body", `{}`},
		},
		{
			name: "control character in --path",
			args: []string{"api", "--path", "/api/v1/apps/\x1b"},
		},
		{
			name: "invalid --query key=value",
			args: []string{"api", "--path", "/api/v1/apps", "--query", "no-equals-sign"},
		},
		{
			name: "invalid --header key=value",
			args: []string{"api", "--path", "/api/v1/apps", "--header", "no-equals-sign"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetCmdFlags(t, apiCmd)
			t.Setenv("C1I_URL", "https://example.invalid")

			var out bytes.Buffer
			restoreCmdWriters(t)
			apiCmd.SetOut(&out)
			apiCmd.SetErr(&out)
			rootCmd.SetArgs(tc.args)

			err := executeRoot()
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if got, want := exitCode(err), exitUsage; got != want {
				t.Errorf("exitCode(%v) = %d, want %d (exitUsage)", err, got, want)
			}
		})
	}
}

// TestAPIInvalidJSONBodyExitsUsage covers the three "invalid JSON body"
// fmt.Errorf sites in cmd/api.go (the --dry-run preview path, the live
// POST/PUT/PATCH path, and the --allow-delete-body DELETE path) found after
// the rest of this sweep landed: a malformed --body/--body-file is exactly
// the caller-fixable class TestAPIGuardsExitUsage already covers, so these
// three must classify as exitUsage too, not exitError.
func TestAPIInvalidJSONBodyExitsUsage(t *testing.T) {
	t.Run("dry-run preview", func(t *testing.T) {
		resetCmdFlags(t, apiCmd)
		t.Setenv("C1I_URL", "https://example.invalid")

		clearViperOverrides(t, "dry_run")
		viper.Set("dry_run", true)

		var out bytes.Buffer
		restoreCmdWriters(t)
		apiCmd.SetOut(&out)
		apiCmd.SetErr(&out)
		rootCmd.SetArgs([]string{"api", "--path", "/api/v1/apps", "--method", "POST", "--body", "not json"})

		err := executeRoot()
		if err == nil {
			t.Fatal("expected an error, got nil")
		}
		if got, want := exitCode(err), exitUsage; got != want {
			t.Errorf("exitCode(%v) = %d, want %d (exitUsage)", err, got, want)
		}
	})

	t.Run("live POST", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("unexpected request: %s %s -- malformed body should never reach the wire", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		resetCmdFlags(t, apiCmd)
		t.Setenv("C1I_URL", "https://example.invalid")
		stubNewAPIClient(t, srv)

		var out bytes.Buffer
		restoreCmdWriters(t)
		apiCmd.SetOut(&out)
		apiCmd.SetErr(&out)
		rootCmd.SetArgs([]string{"api", "--path", "/api/v1/apps", "--method", "POST", "--body", "not json"})

		err := executeRoot()
		if err == nil {
			t.Fatal("expected an error, got nil")
		}
		if got, want := exitCode(err), exitUsage; got != want {
			t.Errorf("exitCode(%v) = %d, want %d (exitUsage)", err, got, want)
		}
	})

	t.Run("live DELETE with --allow-delete-body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("unexpected request: %s %s -- malformed body should never reach the wire", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		resetCmdFlags(t, apiCmd)
		t.Setenv("C1I_URL", "https://example.invalid")
		stubNewAPIClient(t, srv)

		var out bytes.Buffer
		restoreCmdWriters(t)
		apiCmd.SetOut(&out)
		apiCmd.SetErr(&out)
		rootCmd.SetArgs([]string{"api", "--path", "/api/v1/apps", "--method", "DELETE", "--allow-delete-body", "--body", "not json"})

		err := executeRoot()
		if err == nil {
			t.Fatal("expected an error, got nil")
		}
		if got, want := exitCode(err), exitUsage; got != want {
			t.Errorf("exitCode(%v) = %d, want %d (exitUsage)", err, got, want)
		}
	})
}

// TestAPIPositionalErrors pins all the error cases for positional METHOD/PATH
// parsing: each case must exit 2 (usage error) and produce a message that
// names the problem. notWant entries pin what the error must NOT say (the main
// guard against misclassifying the first arg).
func TestAPIPositionalErrors(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		wantErr string // substring that must appear in the error
		notWant string // substring that must NOT appear (empty = no check)
	}{
		{
			name:    "method without path",
			args:    []string{"api", "GET"},
			wantErr: "requires a PATH argument",
		},
		{
			name:    "unsupported method positional HEAD",
			args:    []string{"api", "HEAD", "/api/v1/apps"},
			wantErr: "does not support method",
		},
		{
			name:    "unsupported method alone HEAD",
			args:    []string{"api", "HEAD"},
			wantErr: "does not support method",
		},
		{
			name:    "two supported methods",
			args:    []string{"api", "GET", "POST"},
			wantErr: "two methods",
		},
		{
			name:    "supported method then unsupported method",
			args:    []string{"api", "GET", "HEAD"},
			wantErr: "two methods",
		},
		{
			name:    "path not starting with slash",
			args:    []string{"api", "GET", "api/v1/apps"},
			wantErr: "must start with '/'",
			notWant: `METHOD "api/v1`,
		},
		{
			name:    "slashless positional path redacts its query credential",
			args:    []string{"api", "GET", "api/v1/x?token=s3cret"},
			wantErr: "must start with '/'",
			notWant: "s3cret",
		},
		{
			name:    "lone slashless path redacts its query credential",
			args:    []string{"api", "api/v1/x?token=s3cret"},
			wantErr: "unexpected argument",
			notWant: "s3cret",
		},
		{
			name:    "extra argument after positional path",
			args:    []string{"api", "/api/v1/apps", "extra"},
			wantErr: "after PATH",
			notWant: `METHOD "/api`,
		},
		{
			name:    "body-like argument after positional path is not echoed",
			args:    []string{"api", "/api/v1/search/users", `{"secret":"s3cret"}`},
			wantErr: "after PATH",
			notWant: "s3cret",
		},
		{
			name:    "body in the PATH slot after a method is not echoed",
			args:    []string{"api", "POST", `{"password":"s3cret"}`},
			wantErr: "looks like a request body",
			notWant: "s3cret",
		},
		{
			name:    "lone body positional is not echoed",
			args:    []string{"api", ` [{"password":"s3cret"}]`},
			wantErr: "looks like a request body",
			notWant: "s3cret",
		},
		{
			name:    "invisible-prefixed body positional is not echoed",
			args:    []string{"api", "\ufeff{\"password\":\"s3cret\"}"},
			wantErr: "looks like a request body",
			notWant: "s3cret",
		},
		{
			name:    "invisible-prefixed body in the PATH slot is not echoed",
			args:    []string{"api", "POST", "\u200b{\"password\":\"s3cret\"}"},
			wantErr: "looks like a request body",
			notWant: "s3cret",
		},
		{
			name:    "body before a path is not echoed",
			args:    []string{"api", `{"password":"s3cret"}`, "/api/v1/x"},
			wantErr: "looks like a request body",
			notWant: "s3cret",
		},
		{
			name:    "method after path is named, not called a body",
			args:    []string{"api", "/api/v1/apps/x?token=s3cret", "delete"},
			wantErr: "METHOD goes before PATH: c1i api DELETE /api/v1/apps/x",
			notWant: "s3cret",
		},
		{
			name:    "unsupported method after path",
			args:    []string{"api", "/api/v1/apps", "HEAD"},
			wantErr: "does not support method",
		},
		{
			name:    "three positionals get c1i's message, not cobra's",
			args:    []string{"api", "GET", "/api/v1/apps", "extra"},
			wantErr: "at most two positional arguments (METHOD PATH); got 3",
			notWant: "accepts at most",
		},
		{
			name:    "control character in positional path names PATH",
			args:    []string{"api", "/api/v1/x\x01"},
			wantErr: "invalid PATH: path has control character",
			notWant: "--path",
		},
		{
			name:    "positional GET with a body names METHOD",
			args:    []string{"api", "GET", "/api/v1/x", "--body", "{}"},
			wantErr: "METHOD GET does not take a request body",
			notWant: "--method",
		},
		{
			name:    "positional DELETE with a body names METHOD",
			args:    []string{"api", "DELETE", "/api/v1/x", "--body", "{}"},
			wantErr: "METHOD DELETE does not take a request body",
			notWant: "--method DELETE",
		},
		{
			name:    "positional method with neither PATH nor --path",
			args:    []string{"api", "POST", "--body", "{}"},
			wantErr: "requires a PATH argument or --path",
		},
		{
			name:    "unknown positional argument",
			args:    []string{"api", "notamethod"},
			wantErr: "unexpected argument",
		},
		{
			name:    "unicode lookalike method is not a method",
			args:    []string{"api", "po\u017ft", "/api/v1/apps"},
			wantErr: "unexpected argument",
			notWant: "--method",
		},
		{
			name:    "no path at all",
			args:    []string{"api"},
			wantErr: "PATH is required",
		},
		{
			name:    "positional path conflicts with --path flag",
			args:    []string{"api", "/api/v1/apps", "--path", "/api/v1/users"},
			wantErr: "mutually exclusive",
		},
		{
			name:    "positional method conflicts with --method flag",
			args:    []string{"api", "GET", "/api/v1/apps", "--method", "POST"},
			wantErr: "mutually exclusive",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetCmdFlags(t, apiCmd)
			t.Setenv("C1I_URL", "https://example.invalid")

			var out bytes.Buffer
			restoreCmdWriters(t)
			apiCmd.SetOut(&out)
			apiCmd.SetErr(&out)
			rootCmd.SetArgs(tc.args)

			err := executeRoot()
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if got, want := exitCode(err), exitUsage; got != want {
				t.Errorf("exitCode(%v) = %d, want %d (exitUsage)", err, got, want)
			}
			if tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err.Error(), tc.wantErr)
			}
			if tc.notWant != "" && strings.Contains(err.Error(), tc.notWant) {
				t.Errorf("error = %q, must NOT contain %q", err.Error(), tc.notWant)
			}
		})
	}
}

// TestAPIPositionalSuccess proves that positional METHOD and PATH actually
// reach the wire with the correct method and path. It uses stubNewAPIClient so
// no OAuth credentials are needed.
func TestAPIPositionalSuccess(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantMethod string
		wantPath   string
	}{
		{
			name:       "path only defaults to GET",
			args:       []string{"api", "/api/v1/apps"},
			wantMethod: "GET",
			wantPath:   "/api/v1/apps",
		},
		{
			name:       "explicit POST method and path",
			args:       []string{"api", "POST", "/api/v1/search/users", "--body", `{"pageSize":5}`},
			wantMethod: "POST",
			wantPath:   "/api/v1/search/users",
		},
		{
			name:       "lowercase method is normalized",
			args:       []string{"api", "delete", "/api/v1/apps/x"},
			wantMethod: "DELETE",
			wantPath:   "/api/v1/apps/x",
		},
		{
			name:       "path positional with --method flag",
			args:       []string{"api", "/api/v1/apps/x", "--method", "DELETE"},
			wantMethod: "DELETE",
			wantPath:   "/api/v1/apps/x",
		},
		{
			name:       "method positional with --path flag",
			args:       []string{"api", "POST", "--path", "/api/v1/search/users", "--body", "{}"},
			wantMethod: "POST",
			wantPath:   "/api/v1/search/users",
		},
		{
			name:       "path positional with --body defaults to POST",
			args:       []string{"api", "/api/v1/search/users", "--body", `{"pageSize":5}`},
			wantMethod: "POST",
			wantPath:   "/api/v1/search/users",
		},
		{
			name:       "path positional with --body-file defaults to POST",
			args:       []string{"api", "/api/v1/search/users", "--body-file", "BODYFILE"},
			wantMethod: "POST",
			wantPath:   "/api/v1/search/users",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotMethod, gotPath string
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod = r.Method
				gotPath = r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":true}`))
			}))
			defer srv.Close()

			resetCmdFlags(t, apiCmd)
			stubNewAPIClient(t, srv)
			t.Setenv("C1I_URL", srv.URL)

			var out bytes.Buffer
			restoreCmdWriters(t)
			apiCmd.SetOut(&out)
			apiCmd.SetErr(&out)
			args := append([]string(nil), tc.args...)
			for i, a := range args {
				if a == "BODYFILE" {
					args[i] = writeTempJSON(t, "body.json", `{"pageSize":5}`)
				}
			}
			rootCmd.SetArgs(args)

			if err := executeRoot(); err != nil {
				b, _ := io.ReadAll(&out)
				t.Fatalf("unexpected error: %v (output: %s)", err, b)
			}
			if gotMethod != tc.wantMethod {
				t.Errorf("server saw method %q, want %q", gotMethod, tc.wantMethod)
			}
			if gotPath != tc.wantPath {
				t.Errorf("server saw path %q, want %q", gotPath, tc.wantPath)
			}
		})
	}
}

// TestAPIPositionalDryRunSendsNothing pins that a positional mutating METHOD
// previews under --dry-run exactly as --method does, without sending.
func TestAPIPositionalDryRunSendsNothing(t *testing.T) {
	called := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	resetCmdFlags(t, apiCmd)
	stubNewAPIClient(t, srv)
	t.Setenv("C1I_URL", "https://example.invalid")
	clearViperOverrides(t, "dry_run")
	viper.Set("dry_run", true)

	var out bytes.Buffer
	restoreCmdWriters(t)
	apiCmd.SetOut(&out)
	apiCmd.SetErr(&out)
	rootCmd.SetArgs([]string{"api", "DELETE", "/api/v1/apps/x"})

	if err := executeRoot(); err != nil {
		t.Fatalf("executeRoot: %v", err)
	}
	if called {
		t.Fatal("--dry-run sent a request to the server; it must not")
	}
	if got := out.String(); !strings.Contains(got, "DELETE") || !strings.Contains(got, "/api/v1/apps/x") {
		t.Errorf("dry-run preview = %q, want it to name method and path", got)
	}
}
