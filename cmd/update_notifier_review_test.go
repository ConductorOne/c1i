package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ConductorOne/c1i/internal/selfupdate"
	"github.com/ConductorOne/c1i/internal/transport"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func TestUpdateNotifierFreshCacheIsNotRewritten(t *testing.T) {
	_, stderr, path := setupUpdateNotifier(t)
	cached := updateCache{CheckedAt: updateNow(), Stable: "v1.1.0", NotifiedAt: updateNow()}
	cacheUpdate(t, path, cached)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		n := startUpdateNotifier(context.Background(), []string{"version"})
		n.finish(rootCmd, true)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || !bytes.Equal(data, actual) {
		t.Error("fresh cache was rewritten without a check or notice")
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected notice: %q", stderr)
	}
}

func TestUpdateNotifierIndexYanked(t *testing.T) {
	for _, yanked := range []bool{false, true} {
		t.Run(fmt.Sprintf("yanked=%t", yanked), func(t *testing.T) {
			_, stderr, path := setupUpdateNotifier(t)
			index := selfupdate.Index{Channels: map[string]string{"stable": "v1.1.0"}, Semvers: map[string]selfupdate.SemverEntry{"v1.1.0": {Yanked: yanked}}}
			body, err := json.Marshal(index)
			if err != nil {
				t.Fatal(err)
			}
			newUpdateClient = func() *selfupdate.Client { return updateIndexClient(t, string(body), nil) }
			n := startUpdateNotifier(context.Background(), []string{"version"})
			completeUpdate(t, n)
			n.finish(rootCmd, true)
			if got := readUpdateCache(path); got.Yanked != yanked || got.Stable != "v1.1.0" {
				t.Errorf("cached index = %+v", got)
			}
			if shown := strings.Contains(stderr.String(), "Update available"); shown == yanked {
				t.Errorf("notice shown=%t, yanked=%t", shown, yanked)
			}
		})
	}
}

func TestUpdateNotifierFutureTimestampsAreStale(t *testing.T) {
	for _, checkFuture := range []bool{false, true} {
		t.Run(fmt.Sprintf("checkFuture=%t", checkFuture), func(t *testing.T) {
			_, stderr, path := setupUpdateNotifier(t)
			cached := updateCache{CheckedAt: updateNow(), Stable: "v1.1.0", NotifiedAt: updateNow().Add(time.Hour)}
			if checkFuture {
				cached.CheckedAt = updateNow().Add(time.Hour)
				newUpdateClient = func() *selfupdate.Client { return updateIndexClient(t, `{"channels":{"stable":"v1.1.0"}}`, nil) }
			}
			cacheUpdate(t, path, cached)
			n := startUpdateNotifier(context.Background(), []string{"version"})
			if checkFuture {
				completeUpdate(t, n)
			}
			n.finish(rootCmd, true)
			if !strings.Contains(stderr.String(), "Update available") {
				t.Errorf("future timestamp suppressed notice: %q", stderr)
			}
			if got := readUpdateCache(path); !got.CheckedAt.Equal(updateNow()) || !got.NotifiedAt.Equal(updateNow()) {
				t.Errorf("future timestamp not repaired: %+v", got)
			}
		})
	}
}

func TestUpdateNotifierReleaseNotesTag(t *testing.T) {
	for _, version := range []string{"v1.1.0", "1.1.0", "v1.1.0-../../?other", "v1.1.0-\ntext"} {
		t.Run(version, func(t *testing.T) {
			_, stderr, path := setupUpdateNotifier(t)
			cacheUpdate(t, path, updateCache{CheckedAt: updateNow(), Stable: version})
			n := startUpdateNotifier(context.Background(), []string{"version"})
			n.finish(rootCmd, true)
			if version == "v1.1.0" || version == "1.1.0" {
				if !strings.Contains(stderr.String(), "https://github.com/ConductorOne/c1i/releases/tag/v1.1.0\n") {
					t.Errorf("wrong release-notes URL: %q", stderr)
				}
			} else if stderr.Len() != 0 {
				t.Errorf("invalid tag produced notice: %q", stderr)
			}
		})
	}
}

func TestUpdateNotifierPrunePreservesInFlightWrite(t *testing.T) {
	_, _, path := setupUpdateNotifier(t)
	if !prepareUpdateCache(path) {
		t.Fatal("prepare cache directory")
	}
	f, err := os.CreateTemp(filepath.Dir(path), updateCacheTempPrefix+"*")
	if err != nil {
		t.Fatal(err)
	}
	name := f.Name()
	t.Cleanup(func() { _ = os.Remove(name) })
	if _, err := f.WriteString(`{"stable":"v1.1.0"}`); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, updateNow(), updateNow()); err != nil {
		t.Fatal(err)
	}
	writeOpenAPICache(filepath.Join(filepath.Dir(path), cacheFileName), []byte("paths: {}"))
	if err := os.Rename(name, path); err != nil {
		t.Fatalf("API cache pruned in-flight notifier write: %v", err)
	}
	if readUpdateCache(path).Stable != "v1.1.0" {
		t.Fatal("in-flight notifier data was lost")
	}
}

func TestUpdateNotifierOnlyExcludesRootUpgrade(t *testing.T) {
	_, stderr, path := setupUpdateNotifier(t)
	oldRoot := rootCmd
	t.Cleanup(func() { rootCmd = oldRoot })
	rootCmd = &cobra.Command{Use: "c1i"}
	group := &cobra.Command{Use: "example"}
	nested := &cobra.Command{Use: "upgrade"}
	group.AddCommand(nested)
	rootCmd.AddCommand(group)
	rootCmd.SetErr(stderr)
	t.Cleanup(func() { rootCmd.SetErr(nil) })
	cacheUpdate(t, path, updateCache{CheckedAt: updateNow(), Stable: "v1.1.0"})
	n := startUpdateNotifier(context.Background(), []string{"example", "upgrade"})
	n.finish(nested, true)
	if !strings.Contains(stderr.String(), "Update available") {
		t.Fatal("an unrelated nested upgrade command was excluded")
	}
}

func TestUpdateNotifierHelpVersionAndJSON(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"help"}, {"--version"}, {"--error-format", "json", "--help"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			_, stderr, path := setupUpdateNotifier(t)
			resetCmdFlags(t, rootCmd)
			for _, c := range rootCmd.Commands() {
				if c.Name() == "help" {
					rootCmd.RemoveCommand(c)
				}
			}
			// A prior Run() stamps Args and installs a synthetic RunE, which makes
			// Find(["help"]) lenient. Reset both so this case sees a fresh root.
			rootCmd.Args = nil
			rootCmd.RunE = nil
			oldArgs := os.Args
			t.Cleanup(func() { os.Args = oldArgs; rootCmd.SetArgs(nil) })
			rootCmd.SetArgs(args)
			os.Args = append([]string{"c1i"}, args...)
			if slices.Contains(args, "json") {
				clearViperOverrides(t, "error_format")
				viper.Set("error_format", "json")
			}
			cacheUpdate(t, path, updateCache{CheckedAt: updateNow(), Stable: "v1.1.0"})
			if code := Run(); code != exitOK {
				t.Fatalf("exit %d", code)
			}
			if !strings.Contains(stderr.String(), "Update available") {
				t.Fatalf("notice absent: %q", stderr)
			}
			if slices.Contains(args, "json") {
				var line map[string]any
				if err := json.Unmarshal(stderr.Bytes(), &line); err != nil {
					t.Fatalf("notice is not one JSON line: %v", err)
				}
				if line["kind"] != noticeInfo {
					t.Errorf("notice kind = %v", line["kind"])
				}
			}
		})
	}
}

func TestUpdateNotifierCancelsStalledIndexHost(t *testing.T) {
	out, stderr, _ := setupUpdateNotifier(t)
	started := make(chan context.Context, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		started <- r.Context()
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	newUpdateClient = func() *selfupdate.Client {
		return &selfupdate.Client{BaseURL: server.URL, HTTP: transport.New(server.Client().Transport,
			transport.WithMaxRetries(0), transport.WithTimeout(updateCheckTimeout))}
	}
	n := startUpdateNotifier(context.Background(), []string{"version"})
	t.Cleanup(func() { n.finish(rootCmd, false); <-n.done })
	var request context.Context
	select {
	case request = <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("stalled host did not receive index request")
	}
	n.finish(rootCmd, true)
	select {
	case <-request.Done():
	case <-time.After(500 * time.Millisecond):
		t.Fatal("command completion did not cancel stalled host request")
	}
	if out.Len() != 0 || stderr.Len() != 0 {
		t.Errorf("output=%q stderr=%q", out, stderr)
	}
}
