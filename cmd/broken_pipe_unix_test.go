//go:build !windows

package cmd

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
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

// The closed-pipe rule is per command: a mutation's --dry-run preview still
// exits 1.
func TestDryRunIntoAClosedPipeExitsOne(t *testing.T) {
	t.Setenv("C1I_URL", "https://example.invalid")
	out := &failAfterWriter{err: syscall.EPIPE}
	r := runCLI(t, nil, out, "--dry-run", "service-principals", "create", "--display-name", "a")
	var bpe *brokenPipeError
	if !errors.As(r.err, &bpe) || r.exit != exitError {
		t.Errorf("exit = %d (err %v), want %d from a closed pipe", r.exit, r.err, exitError)
	}
}
