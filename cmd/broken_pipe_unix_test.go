//go:build !windows

package cmd

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"

	"github.com/spf13/cobra"
)

func TestSIGPIPEIsIgnored(t *testing.T) {
	if !signal.Ignored(syscall.SIGPIPE) {
		t.Fatal("SIGPIPE is not ignored: a closed stdout would kill c1i with 141")
	}
}

func TestWrapOutputErrMarksOnlyABrokenPipe(t *testing.T) {
	var bpe *brokenPipeError
	if err := wrapOutputErr(syscall.EPIPE); !errors.As(err, &bpe) {
		t.Errorf("wrapOutputErr(EPIPE) = %T %v, want a brokenPipeError", err, err)
	}
	if err := wrapOutputErr(fmt.Errorf("write |1: %w", syscall.EPIPE)); !errors.As(err, &bpe) {
		t.Errorf("wrapOutputErr(wrapped EPIPE) = %T %v, want a brokenPipeError", err, err)
	}
	if err := wrapOutputErr(errStdoutFull); errors.As(err, &bpe) {
		t.Errorf("wrapOutputErr(ENOSPC) = %v, want no brokenPipeError", err)
	}
}

// A closed pipe exits 0 only on a command that changes no state.
func TestBrokenPipeExitDependsOnTheCommand(t *testing.T) {
	err := wrapOutputErr(syscall.EPIPE)
	for _, tc := range []struct {
		cmd  *cobra.Command
		want int
	}{
		{servicePrincipalsListCmd, exitOK},
		{usersGetCmd, exitOK},
		{authLoginCmd, exitError},
		{authRotateCmd, exitError},
		{authLogoutCmd, exitError},
		{upgradeCmd, exitError},
		{mcpGatewayCallCmd, exitError},
		{servicePrincipalsCreateCmd, exitError},
	} {
		if got := runExitCode(tc.cmd, err); got != tc.want {
			t.Errorf("%s: exit = %d, want %d", tc.cmd.CommandPath(), got, tc.want)
		}
	}
}

// A list whose reader closes after the first page exits 0, reports nothing
// and fetches no further page.
func TestListIntoAClosedPipeExitsQuietly(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"list":[{"id":"sp-%d","displayName":"a"}],"nextPageToken":"tok%d"}`, requests, requests+1)
	}))
	defer srv.Close()
	stubListClient(t, srv)
	t.Setenv("C1I_URL", "https://example.invalid")

	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = pr.Close()
	t.Cleanup(func() { _ = pw.Close() })

	r := runCLI(t, nil, pw, "service-principals", "list")
	if r.exit != exitOK || r.stderr != "" {
		t.Errorf("exit = %d stderr = %q (err %v), want 0 and nothing on stderr", r.exit, r.stderr, r.err)
	}
	if !errors.Is(r.err, syscall.EPIPE) {
		t.Errorf("err = %v, want the EPIPE write failure", r.err)
	}
	if requests != 1 {
		t.Errorf("made %d requests, want 1: no page after the failed write", requests)
	}
}

// cobra's completion scripts return the raw EPIPE; Run routes it through
// wrapOutputErr so a closed pipe exits 0 like any other read.
func TestCompletionIntoAClosedPipeExitsQuietly(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		out := &failAfterWriter{err: syscall.EPIPE}
		withCompletionWriter(t, out)
		r := runCLI(t, nil, out, "completion", shell)
		if r.exit != exitOK || r.stderr != "" {
			t.Errorf("completion %s: exit = %d stderr = %q (err %v), want 0 and nothing on stderr", shell, r.exit, r.stderr, r.err)
		}
	}
}

// withCompletionWriter rebuilds the completion command writing to out: cobra
// binds the writer when it creates the command, not when it runs.
func withCompletionWriter(t *testing.T, out io.Writer) {
	t.Helper()
	var prev *cobra.Command
	for _, c := range rootCmd.Commands() {
		if c.Name() == "completion" {
			prev = c
			rootCmd.RemoveCommand(c)
		}
	}
	rootCmd.SetOut(out)
	rootCmd.InitDefaultCompletionCmd()
	rootCmd.SetOut(nil)
	wrapCompletionOutput(rootCmd)
	t.Cleanup(func() {
		for _, c := range rootCmd.Commands() {
			if c.Name() == "completion" {
				rootCmd.RemoveCommand(c)
			}
		}
		if prev != nil {
			rootCmd.AddCommand(prev)
		}
	})
}

// A mutation's --dry-run preview changes nothing, so a closed pipe exits 0,
// as api's does.
func TestDryRunIntoAClosedPipeExitsZero(t *testing.T) {
	t.Setenv("C1I_URL", "https://example.invalid")
	out := &failAfterWriter{err: syscall.EPIPE}
	r := runCLI(t, nil, out, "--dry-run", "service-principals", "create", "--display-name", "a")
	var bpe *brokenPipeError
	if !errors.As(r.err, &bpe) || r.exit != exitOK || r.stderr != "" {
		t.Errorf("exit = %d stderr = %q (err %v), want 0 from a closed pipe", r.exit, r.stderr, r.err)
	}
}

// upgrade --check only reports, so a closed pipe exits 0; a real upgrade
// still exits 1.
func TestUpgradeCheckIntoAClosedPipeExitsZero(t *testing.T) {
	resetCmdFlags(t, upgradeCmd)
	err := wrapOutputErr(syscall.EPIPE)
	if got := runExitCode(upgradeCmd, err); got != exitError {
		t.Errorf("upgrade: exit = %d, want %d", got, exitError)
	}
	if ferr := upgradeCmd.Flags().Set("check", "true"); ferr != nil {
		t.Fatal(ferr)
	}
	if got := runExitCode(upgradeCmd, err); got != exitOK {
		t.Errorf("upgrade --check: exit = %d, want %d", got, exitOK)
	}
}

// upgrade --dry-run replaces nothing, so a closed pipe exits 0.
func TestUpgradeDryRunIntoAClosedPipeExitsZero(t *testing.T) {
	resetCmdFlags(t, upgradeCmd)
	t.Setenv("C1I_DRY_RUN", "true")
	if got := runExitCode(upgradeCmd, wrapOutputErr(syscall.EPIPE)); got != exitOK {
		t.Errorf("upgrade --dry-run: exit = %d, want %d", got, exitOK)
	}
}

// An api write that lands and then hits a closed pipe exits 1 with applied:
// true; a read (GET or a read-only POST) exits 0.
func TestAPIIntoAClosedPipeExitDependsOnTheMethod(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		want    int
		applied bool
	}{
		{"POST", []string{"--path", "/api/v1/things", "--method", "POST", "--body", `{"a":1}`}, exitError, true},
		{"DELETE", []string{"--path", "/api/v1/things/1", "--method", "DELETE"}, exitError, true},
		{"PATCH paginated", []string{"--path", "/api/v1/things/1", "--method", "PATCH", "--body", `{}`, "--paginate"}, exitError, true},
		{"GET", []string{"--path", "/api/v1/things/1"}, exitOK, false},
		{"read-only POST", []string{"--path", "/api/v1/search/things", "--body", `{}`}, exitOK, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests int
			// TLS: the base URL is always coerced to https.
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, `{"list":[{"id":"t1"}]}`)
			}))
			defer srv.Close()
			stubNewAPIClient(t, srv)
			t.Setenv("C1I_URL", srv.URL)

			out := &failAfterWriter{err: syscall.EPIPE}
			args := append([]string{"--error-format", "json", "api"}, tc.args...)
			r := runCLI(t, nil, out, args...)
			if requests != 1 {
				t.Fatalf("made %d requests, want 1 (exit %d, err %v)", requests, r.exit, r.err)
			}
			if r.exit != tc.want {
				t.Errorf("exit = %d (err %v), want %d", r.exit, r.err, tc.want)
			}
			if gotApplied := strings.Contains(r.stderr, `"applied":true`); gotApplied != tc.applied {
				t.Errorf("stderr = %q, want applied: true %v", r.stderr, tc.applied)
			}
			if tc.applied && !strings.Contains(r.stderr, " succeeded but writing its response failed: ") {
				t.Errorf("stderr = %q, want the mutation's write-failure wording", r.stderr)
			}
			if tc.want == exitOK && r.stderr != "" {
				t.Errorf("stderr = %q, want nothing", r.stderr)
			}
		})
	}
}

// register --print-config-template sends nothing, so a closed pipe exits 0,
// and a full disk keeps the "writing output:" prefix.
func TestRegisterConfigTemplateIntoAClosedPipeExitsZero(t *testing.T) {
	t.Setenv("C1I_URL", "https://example.invalid")
	args := []string{"mcp", "servers", "register", "--print-config-template", "--auth", "oauth2"}
	r := runCLI(t, nil, &failAfterWriter{err: syscall.EPIPE}, args...)
	var bpe *brokenPipeError
	if !errors.As(r.err, &bpe) || r.exit != exitOK || strings.Contains(r.stderr, "Error") {
		t.Errorf("exit = %d stderr = %q (err %v), want 0 from a closed pipe", r.exit, r.stderr, r.err)
	}
	r = runCLI(t, nil, &failAfterWriter{err: syscall.ENOSPC}, args...)
	if r.exit != exitError || !strings.Contains(r.stderr, "writing output:") {
		t.Errorf("ENOSPC: exit = %d stderr = %q, want 1 with \"writing output:\"", r.exit, r.stderr)
	}
}

// api's --dry-run sends nothing, so a closed pipe on its preview exits 0.
func TestAPIDryRunIntoAClosedPipeExitsZero(t *testing.T) {
	t.Setenv("C1I_URL", "https://example.invalid")
	out := &failAfterWriter{err: syscall.EPIPE}
	r := runCLI(t, nil, out, "--dry-run", "api", "--path", "/api/v1/things", "--method", "POST", "--body", `{"a":1}`)
	if !errors.Is(r.err, syscall.EPIPE) || r.exit != exitOK || r.stderr != "" {
		t.Errorf("exit = %d stderr = %q (err %v), want 0 from a closed pipe", r.exit, r.stderr, r.err)
	}
}

// A tool call cannot be known to be read-only, so a closed pipe exits 1 with
// applied: "unknown"; a tool that reported isError still exits 7.
func TestGatewayCallIntoAClosedPipe(t *testing.T) {
	for _, tc := range []struct {
		result string
		want   int
	}{
		{`{"isError":true,"content":[{"type":"text","text":"boom"}]}`, exitToolError},
		{`{"isError":false,"content":[]}`, exitError},
	} {
		cmd := &cobra.Command{} // local, so no writer to restore
		cmd.SetOut(&failAfterWriter{err: syscall.EPIPE})
		err := renderCallResult(cmd, "my_tool", []byte(tc.result))
		if !errors.Is(err, syscall.EPIPE) {
			t.Errorf("%s: err = %v, want the EPIPE write failure", tc.result, err)
		}
		if got := runExitCode(mcpGatewayCallCmd, err); got != tc.want {
			t.Errorf("%s: exit = %d (err %v), want %d", tc.result, got, err, tc.want)
		}
		var stderr strings.Builder
		writeError(&stderr, err, "json", mcpGatewayCallCmd)
		if !strings.Contains(stderr.String(), `"applied":"unknown"`) {
			t.Errorf("%s: stderr = %q, want applied: \"unknown\"", tc.result, stderr.String())
		}
	}
}
