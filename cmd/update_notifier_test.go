package cmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ConductorOne/c1i/internal/selfupdate"
	"github.com/ConductorOne/c1i/internal/transport"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type updateRoundTrip func(*http.Request) (*http.Response, error)

func (f updateRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func setupUpdateNotifier(t *testing.T) (*bytes.Buffer, *bytes.Buffer, string) {
	t.Helper()
	restoreCmdWriters(t)
	out, stderr := new(bytes.Buffer), new(bytes.Buffer)
	rootCmd.SetOut(out)
	rootCmd.SetErr(stderr)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, name := range []string{"CI", "C1I_NO_UPDATE_NOTIFIER", "NO_UPDATE_NOTIFIER"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	oldVersion, oldTerminal, oldNow, oldDetect, oldClient, oldExecutable := Version, updateIsTerminal, updateNow, updateDetect, newUpdateClient, upgradeExecutable
	oldTimeout := updateWithTimeout
	t.Cleanup(func() {
		Version, updateIsTerminal, updateNow, updateDetect, newUpdateClient, upgradeExecutable = oldVersion, oldTerminal, oldNow, oldDetect, oldClient, oldExecutable
		updateWithTimeout = oldTimeout
	})
	Version = "v1.0.0"
	updateIsTerminal = func(int) bool { return true }
	updateNow = func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) }
	updateDetect = func(string, string) (selfupdate.Method, string) { return selfupdate.Standalone, "" }
	upgradeExecutable = func() (string, error) { return "/test/c1i", nil }
	newUpdateClient = func() *selfupdate.Client { t.Error("unexpected release request"); return nil }
	clearViperOverrides(t, "error_format")
	viper.Set("error_format", "text")
	return out, stderr, filepath.Join(home, cacheDirName, "cache", updateCacheFileName)
}

func cacheUpdate(t *testing.T, path string, cached updateCache) {
	t.Helper()
	if !writeUpdateCache(path, cached) {
		t.Fatal("write update cache")
	}
}

func completeUpdate(t *testing.T, n *updateNotifier) {
	t.Helper()
	if n == nil || n.result == nil {
		t.Fatal("no background check started")
	}
	select {
	case cached := <-n.result:
		<-n.done
		n.cached, n.result = cached, nil
	case <-time.After(5 * time.Second):
		t.Fatal("background check did not finish")
	}
}

func updateIndexClient(t *testing.T, body string, seen chan<- *http.Request) *selfupdate.Client {
	t.Helper()
	return &selfupdate.Client{HTTP: transport.New(updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		if seen != nil {
			seen <- r.Clone(context.Background())
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}), transport.WithMaxRetries(0), transport.WithTimeout(updateCheckTimeout))}
}

func TestUpdateNotifierCachedInstallMethods(t *testing.T) {
	for _, method := range []selfupdate.Method{selfupdate.Standalone, selfupdate.Homebrew, selfupdate.GoInstall, selfupdate.Docker, selfupdate.SystemInstall, selfupdate.Windows} {
		t.Run(method.String(), func(t *testing.T) {
			out, stderr, path := setupUpdateNotifier(t)
			hint := "existing platform hint"
			if method == selfupdate.Docker {
				hint = "you are running the container image; re-pull it: " + method.Command()
			}
			updateDetect = func(string, string) (selfupdate.Method, string) { return method, hint }
			cacheUpdate(t, path, updateCache{CheckedAt: updateNow(), Stable: "v1.1.0"})
			n := startUpdateNotifier(context.Background(), []string{"version"})
			n.finish(rootCmd, true)
			instruction := method.Command()
			if method == selfupdate.Standalone {
				instruction = "c1i upgrade"
			}
			if instruction == "" || method == selfupdate.Docker {
				instruction = hint
			}
			for _, want := range []string{"v1.0.0", "v1.1.0", "https://github.com/ConductorOne/c1i/releases/tag/v1.1.0", instruction} {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("notice %q missing %q", stderr.String(), want)
				}
			}
			if out.Len() != 0 {
				t.Errorf("notice wrote stdout: %q", out.String())
			}
			if !readUpdateCache(path).NotifiedAt.Equal(updateNow()) {
				t.Error("notice time not persisted")
			}
		})
	}
}

func TestUpdateNotifierConditions(t *testing.T) {
	for _, condition := range []string{"stdout", "stderr", "CI", "C1I_NO_UPDATE_NOTIFIER", "NO_UPDATE_NOTIFIER", "dev", "pseudo", "upgrade", "update", "upgrade-flag", "no-home", "relative-home", "unwritable-cache"} {
		t.Run(condition, func(t *testing.T) {
			out, stderr, path := setupUpdateNotifier(t)
			args := []string{"version"}
			switch condition {
			case "stdout":
				updateIsTerminal = func(fd int) bool { return fd != int(os.Stdout.Fd()) }
			case "stderr":
				updateIsTerminal = func(fd int) bool { return fd != int(os.Stderr.Fd()) }
			case "CI", "C1I_NO_UPDATE_NOTIFIER", "NO_UPDATE_NOTIFIER":
				t.Setenv(condition, "")
			case "dev":
				Version = "dev"
			case "pseudo":
				Version = "v1.0.1-0.20261210120000-abcdef123456"
			case "upgrade", "update":
				args = []string{condition, "--check"}
			case "upgrade-flag":
				args = []string{"--error-format", "json", "upgrade", "--check"}
			case "no-home":
				t.Setenv("HOME", "")
				t.Setenv("USERPROFILE", "")
			case "relative-home":
				t.Setenv("HOME", "relative")
				t.Setenv("USERPROFILE", "relative")
			case "unwritable-cache":
				if err := os.WriteFile(filepath.Dir(filepath.Dir(path)), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			n := startUpdateNotifier(context.Background(), args)
			if condition == "unwritable-cache" {
				if n == nil {
					t.Fatal("background preparation was not started")
				}
				select {
				case <-n.done:
				case <-time.After(10 * time.Second):
					t.Fatal("cache preparation did not finish")
				}
				n.finish(rootCmd, true)
			} else if n != nil {
				n.finish(rootCmd, true)
				t.Error("notifier active despite suppression")
			}
			if out.Len() != 0 || stderr.Len() != 0 {
				t.Errorf("unexpected output: %q %q", out, stderr)
			}
		})
	}
}

func TestUpdateNotifierNoNotice(t *testing.T) {
	for _, condition := range []string{"equal", "older", "yanked", "invalid", "failed", "recent"} {
		t.Run(condition, func(t *testing.T) {
			_, stderr, path := setupUpdateNotifier(t)
			cached := updateCache{CheckedAt: updateNow(), Stable: "v1.1.0"}
			switch condition {
			case "equal":
				cached.Stable = Version
			case "older":
				cached.Stable = "v0.9.0"
			case "yanked":
				cached.Yanked = true
			case "invalid":
				cached.Stable = "not a version\n"
			case "recent":
				cached.NotifiedAt = updateNow().Add(-time.Hour)
			}
			cacheUpdate(t, path, cached)
			n := startUpdateNotifier(context.Background(), []string{"version"})
			n.finish(rootCmd, condition != "failed")
			if stderr.Len() != 0 {
				t.Errorf("unexpected notice: %q", stderr)
			}
		})
	}
}

func TestUpdateNotifierFreshAndDaily(t *testing.T) {
	_, stderr, path := setupUpdateNotifier(t)
	var requests atomic.Int32
	newUpdateClient = func() *selfupdate.Client {
		requests.Add(1)
		return updateIndexClient(t, `{"channels":{"stable":"v1.1.0","latest":"v9.0.0","preview":"v10.0.0"},"semvers":{}}`, nil)
	}
	for run := range 3 {
		if run == 2 {
			now := updateNow().Add(updateCheckInterval + time.Nanosecond)
			updateNow = func() time.Time { return now }
		}
		n := startUpdateNotifier(context.Background(), []string{"version"})
		if run != 1 {
			completeUpdate(t, n)
		}
		n.finish(rootCmd, true)
		if run == 1 && requests.Load() != 1 {
			t.Error("second run made another request")
		}
	}
	if requests.Load() != 2 || strings.Count(stderr.String(), "Update available") != 2 {
		t.Errorf("requests=%d, notices=%q", requests.Load(), stderr)
	}
	if strings.Contains(stderr.String(), "v9.0.0") || strings.Contains(stderr.String(), "v10.0.0") {
		t.Error("used a non-stable channel")
	}
	if got := readUpdateCache(path); got.Stable != "v1.1.0" || !got.CheckedAt.Equal(updateNow()) {
		t.Errorf("cache = %+v", got)
	}
}

func TestUpdateNotifierCacheCoexists(t *testing.T) {
	_, _, path := setupUpdateNotifier(t)
	cached := updateCache{CheckedAt: updateNow(), Stable: "v1.1.0", NotifiedAt: updateNow()}
	cacheUpdate(t, path, cached)
	apiPath := filepath.Join(filepath.Dir(path), cacheFileName)
	writeOpenAPICache(apiPath, []byte("paths: {}"))
	if got := readUpdateCache(path); got != cached {
		t.Errorf("API cache pruned notifier: %+v", got)
	}
	cacheUpdate(t, path, cached)
	pruneCacheDir(filepath.Dir(path))
	if _, err := os.Stat(apiPath); err != nil {
		t.Errorf("notifier pruned API cache: %v", err)
	}
	if !cacheFiles[cacheFileName] || !cacheFiles[updateCacheFileName] {
		t.Fatal("both caches must be registered")
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 2 {
		t.Errorf("cache contains temporary files: %v %v", entries, err)
	}
}

func TestUpdateNotifierMalformedCache(t *testing.T) {
	for _, body := range []string{"not json", "null", `{"checked_at":"wrong"}`, strings.Repeat("x", 4097)} {
		t.Run(body[:min(len(body), 20)], func(t *testing.T) {
			_, _, path := setupUpdateNotifier(t)
			cacheUpdate(t, path, updateCache{})
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			newUpdateClient = func() *selfupdate.Client { return updateIndexClient(t, `{"channels":{"stable":"v1.1.0"}}`, nil) }
			n := startUpdateNotifier(context.Background(), []string{"version"})
			completeUpdate(t, n)
			n.finish(rootCmd, true)
			if readUpdateCache(path).Stable != "v1.1.0" {
				t.Error("malformed cache did not refresh")
			}
		})
	}
}

func TestUpdateNotifierRunPreservesOutputAndExit(t *testing.T) {
	out, stderr, path := setupUpdateNotifier(t)
	oldRoot, oldArgs := rootCmd, os.Args
	t.Cleanup(func() { rootCmd, os.Args = oldRoot, oldArgs })
	for _, success := range []bool{true, false} {
		for _, enabled := range []bool{false, true} {
			out.Reset()
			stderr.Reset()
			cacheUpdate(t, path, updateCache{CheckedAt: updateNow(), Stable: "v1.1.0"})
			rootCmd = &cobra.Command{Use: "c1i", SilenceErrors: true, SilenceUsage: true}
			rootCmd.SetOut(out)
			rootCmd.SetErr(stderr)
			rootCmd.AddCommand(&cobra.Command{Use: "read", RunE: func(cmd *cobra.Command, _ []string) error {
				_, _ = io.WriteString(cmd.OutOrStdout(), "{\"id\":\"example\"}\n")
				notice(cmd, noticeInfo, "command finished", nil)
				if !success {
					return errors.New("command failed")
				}
				return nil
			}})
			rootCmd.SetArgs([]string{"read"})
			os.Args = []string{"c1i", "read"}
			updateIsTerminal = func(int) bool { return enabled }
			wantExit := exitOK
			if !success {
				wantExit = exitError
			}
			if code := Run(); code != wantExit {
				t.Errorf("exit=%d, want %d", code, wantExit)
			}
			if out.String() != "{\"id\":\"example\"}\n" {
				t.Errorf("stdout changed: %q", out)
			}
			shown := strings.Contains(stderr.String(), "Update available")
			if shown != (success && enabled) {
				t.Errorf("notice shown=%v success=%v enabled=%v: %q", shown, success, enabled, stderr)
			}
			if shown && !strings.HasSuffix(stderr.String(), "Run: c1i upgrade\n") {
				t.Errorf("notice was not last: %q", stderr)
			}
			rootCmd.SetOut(nil)
			rootCmd.SetErr(nil)
		}
	}
}

func TestUpdateNotifierDoesNotWaitAndCancels(t *testing.T) {
	out, stderr, _ := setupUpdateNotifier(t)
	updateWithTimeout = func(parent context.Context, _ time.Duration) (context.Context, context.CancelFunc) {
		return context.WithCancel(parent)
	}
	started := make(chan context.Context, 1)
	release, returned := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	newUpdateClient = func() *selfupdate.Client {
		return &selfupdate.Client{HTTP: transport.New(updateRoundTrip(func(r *http.Request) (*http.Response, error) {
			started <- r.Context()
			// Deliberately ignore cancellation: Run must not join this worker.
			<-release
			close(returned)
			return nil, r.Context().Err()
		}), transport.WithMaxRetries(0))}
	}
	oldRoot, oldArgs := rootCmd, os.Args
	t.Cleanup(func() { rootCmd, os.Args = oldRoot, oldArgs })
	var requestContext context.Context
	rootCmd = &cobra.Command{Use: "c1i", RunE: func(cmd *cobra.Command, _ []string) error {
		requestContext = <-started
		_, err := io.WriteString(cmd.OutOrStdout(), "ok\n")
		return err
	}}
	rootCmd.SetOut(out)
	rootCmd.SetErr(stderr)
	rootCmd.SetArgs([]string{})
	os.Args = []string{"c1i"}
	t.Cleanup(func() { rootCmd.SetOut(nil); rootCmd.SetErr(nil) })
	finished := make(chan int, 1)
	go func() { finished <- Run() }()
	select {
	case code := <-finished:
		if code != exitOK {
			t.Errorf("exit = %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run joined the blocked index worker")
	}
	if requestContext.Err() != context.Canceled {
		t.Errorf("request context: %v", requestContext.Err())
	}
	if out.String() != "ok\n" || stderr.Len() != 0 {
		t.Errorf("output=%q stderr=%q", out, stderr)
	}
	close(release)
	<-returned
}

func TestUpdateNotifierThreeSecondBound(t *testing.T) {
	_, _, _ = setupUpdateNotifier(t)
	original := updateWithTimeout
	var timeout time.Duration
	var deadline time.Time
	updateWithTimeout = func(parent context.Context, duration time.Duration) (context.Context, context.CancelFunc) {
		timeout = duration
		ctx, cancel := original(parent, duration)
		deadline, _ = ctx.Deadline()
		return ctx, cancel
	}
	seen := make(chan time.Time, 1)
	expired := make(chan error, 1)
	newUpdateClient = func() *selfupdate.Client {
		return &selfupdate.Client{HTTP: transport.New(updateRoundTrip(func(r *http.Request) (*http.Response, error) {
			d, _ := r.Context().Deadline()
			seen <- d
			<-r.Context().Done()
			expired <- r.Context().Err()
			return nil, r.Context().Err()
		}), transport.WithMaxRetries(0))}
	}
	n := startUpdateNotifier(context.Background(), []string{"version"})
	t.Cleanup(func() {
		n.finish(rootCmd, false)
		<-n.done
	})
	if timeout != 3*time.Second {
		t.Errorf("configured timeout = %v", timeout)
	}
	select {
	case actual := <-seen:
		if !actual.Equal(deadline) {
			t.Errorf("request deadline %v differs from notifier deadline %v", actual, deadline)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("index request did not start")
	}
	select {
	case err := <-expired:
		if err != context.DeadlineExceeded {
			t.Errorf("request ended with %v, want its deadline", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("request did not expire at its three-second deadline")
	}
}

func TestUpdateNotifierIndexRequestMatchesUpgrade(t *testing.T) {
	factory := newUpdateClient
	_, _, _ = setupUpdateNotifier(t)
	requests := make(chan *http.Request, 2)
	oldTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	http.DefaultTransport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		requests <- r.Clone(context.Background())
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"channels":{"stable":"v1.1.0"}}`))}, nil
	})
	newUpdateClient = factory
	n := startUpdateNotifier(context.Background(), []string{"version"})
	completeUpdate(t, n)
	n.finish(rootCmd, true)
	if _, err := newUpgradeClient().Index(context.Background()); err != nil {
		t.Fatal(err)
	}
	notifier, upgrade := <-requests, <-requests
	if notifier.Method != http.MethodGet || notifier.URL.String() != selfupdate.DefaultBaseURL+"/index.json" {
		t.Errorf("wrong request: %s %s", notifier.Method, notifier.URL)
	}
	if notifier.Method != upgrade.Method || notifier.URL.String() != upgrade.URL.String() || notifier.Header.Get("User-Agent") != upgrade.Header.Get("User-Agent") {
		t.Error("request differs from upgrade's index request")
	}
	for name := range notifier.Header {
		if name != "User-Agent" {
			t.Errorf("unexpected header %s", name)
		}
	}
}

func TestUpdateNotifierNoRetriesAndSilentErrors(t *testing.T) {
	factory := newUpdateClient
	_, stderr, path := setupUpdateNotifier(t)
	oldTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	for _, body := range []string{"unavailable", "not json"} {
		var attempts int
		http.DefaultTransport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
			attempts++
			status := http.StatusServiceUnavailable
			if body == "not json" {
				status = http.StatusOK
			}
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		if _, err := factory().Index(context.Background()); err == nil {
			t.Error("expected an index error")
		}
		if attempts != 1 {
			t.Errorf("made %d attempts", attempts)
		}
	}
	// A failed refresh must not discard a previously available update.
	cached := updateCache{CheckedAt: updateNow().Add(-48 * time.Hour), Stable: "v1.1.0"}
	cacheUpdate(t, path, cached)
	n := &updateNotifier{path: path, current: Version, cached: cached}
	n.finish(rootCmd, true)
	if !strings.Contains(stderr.String(), "v1.1.0") {
		t.Errorf("lost stale result: %q", stderr)
	}
}

func TestUpdateNotifierUpgradeIgnoresCache(t *testing.T) {
	for _, command := range []string{"upgrade", "update"} {
		t.Run(command, func(t *testing.T) {
			out, stderr, path := setupUpdateNotifier(t)
			resetCmds(t, upgradeCmd)
			resetCmdFlags(t, rootCmd)
			cacheUpdate(t, path, updateCache{})
			const broken = "not a valid cache"
			if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
				t.Fatal(err)
			}
			oldClient, oldArgs := newUpgradeClient, os.Args
			t.Cleanup(func() { newUpgradeClient, os.Args = oldClient, oldArgs; rootCmd.SetArgs(nil) })
			newUpgradeClient = func() *selfupdate.Client {
				return updateIndexClient(t, `{"channels":{"stable":"v1.1.0"}}`, nil)
			}
			rootCmd.SetArgs([]string{command, "--check"})
			os.Args = []string{"c1i", command, "--check"}
			if code := Run(); code != exitOK {
				t.Fatalf("upgrade exit %d", code)
			}
			if !strings.Contains(out.String(), `"latest": "v1.1.0"`) || stderr.Len() != 0 {
				t.Errorf("output=%q stderr=%q", out, stderr)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != broken {
				t.Errorf("upgrade touched cache: %q %v", data, err)
			}
		})
	}
}

func TestUpdateNotifierTerminalProbe(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if updateIsTerminal(int(f.Fd())) {
		t.Error("/dev/null is not a terminal")
	}
}

func TestUpdateNotifierAbortedCheckIsThrottled(t *testing.T) {
	_, stderr, path := setupUpdateNotifier(t)
	cacheUpdate(t, path, updateCache{CheckedAt: updateNow().Add(-48 * time.Hour), Stable: "v0.9.0"})
	started := make(chan struct{}, 1)
	block := make(chan struct{})
	newUpdateClient = func() *selfupdate.Client {
		return &selfupdate.Client{HTTP: transport.New(updateRoundTrip(func(r *http.Request) (*http.Response, error) {
			started <- struct{}{}
			<-block
			return nil, r.Context().Err()
		}), transport.WithMaxRetries(0), transport.WithTimeout(updateCheckTimeout))}
	}
	n := startUpdateNotifier(context.Background(), []string{"version"})
	if n == nil {
		t.Fatal("notifier was not started")
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("index request did not start")
	}
	n.finish(rootCmd, true)
	close(block)
	select {
	case <-n.done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop")
	}
	if readUpdateCache(path).AttemptedAt.IsZero() {
		t.Fatal("aborted check did not record an attempt")
	}
	newUpdateClient = func() *selfupdate.Client {
		t.Error("short command retried the index after an aborted check")
		return nil
	}
	n2 := startUpdateNotifier(context.Background(), []string{"version"})
	if n2 == nil || n2.result != nil {
		t.Fatal("second short command started another index check")
	}
	n2.finish(rootCmd, true)
	if stderr.Len() != 0 {
		t.Errorf("unexpected notice: %q", stderr)
	}
}

func TestUpdateNotifierFailedRefreshPreservesCache(t *testing.T) {
	_, stderr, path := setupUpdateNotifier(t)
	cacheUpdate(t, path, updateCache{CheckedAt: updateNow().Add(-48 * time.Hour), Stable: "v1.1.0", NotifiedAt: updateNow().Add(-48 * time.Hour)})
	newUpdateClient = func() *selfupdate.Client {
		return &selfupdate.Client{HTTP: transport.New(updateRoundTrip(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("offline")
		}), transport.WithMaxRetries(0), transport.WithTimeout(updateCheckTimeout))}
	}
	n := startUpdateNotifier(context.Background(), []string{"version"})
	select {
	case <-n.done:
	case <-time.After(2 * time.Second):
		t.Fatal("failed refresh did not finish")
	}
	if got := readUpdateCache(path); got.Stable != "v1.1.0" {
		t.Fatalf("failed refresh discarded cached release: %+v", got)
	}
	n.finish(rootCmd, true)
	if !strings.Contains(stderr.String(), "Update available") {
		t.Fatalf("cached release was not announced after a failed refresh: %q", stderr)
	}
}

func TestUpdateNotifierSuppressesNoticeWhenCacheWriteFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs enforced POSIX directory permissions")
	}
	out, stderr, path := setupUpdateNotifier(t)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	n := &updateNotifier{path: path, current: Version, cached: updateCache{CheckedAt: updateNow().Add(-48 * time.Hour), Stable: "v1.1.0", NotifiedAt: updateNow().Add(-48 * time.Hour)}}
	n.finish(rootCmd, true)
	if out.Len() != 0 || stderr.Len() != 0 {
		t.Errorf("notice shown despite cache write failure: out=%q stderr=%q", out, stderr)
	}
}

func TestUpdateNotifierFinishDoesNotWaitForWriter(t *testing.T) {
	_, stderr, _ := setupUpdateNotifier(t)
	n := &updateNotifier{current: Version, cached: updateCache{Stable: "v1.1.0"}}
	n.writing.Lock()
	done := make(chan struct{})
	go func() {
		n.finish(rootCmd, true)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("finish waited for the worker lock")
	}
	n.writing.Unlock()
	if stderr.Len() != 0 {
		t.Errorf("unexpected notice: %q", stderr)
	}
}

func TestUpdateNotifierAttemptPreservesNewerCache(t *testing.T) {
	_, _, path := setupUpdateNotifier(t)
	stale := updateCache{CheckedAt: updateNow().Add(-48 * time.Hour), Stable: "v0.9.0"}
	fresh := updateCache{CheckedAt: updateNow().Add(-time.Hour), Stable: "v1.1.0", NotifiedAt: updateNow().Add(-time.Hour)}
	if !writeUpdateCache(path, fresh) {
		t.Fatal("write fresh cache")
	}
	got := markUpdateAttempt(path, updateNow(), stale)
	if got.Stable != fresh.Stable || !got.CheckedAt.Equal(fresh.CheckedAt) || !got.NotifiedAt.Equal(fresh.NotifiedAt) {
		t.Fatalf("attempt write reverted newer cache: got %+v", got)
	}
	if got.AttemptedAt.IsZero() {
		t.Fatal("attempt was not recorded")
	}
	if read := readUpdateCache(path); read != got {
		t.Fatalf("persisted cache = %+v, want %+v", read, got)
	}
}
