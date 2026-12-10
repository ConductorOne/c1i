package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ConductorOne/c1i/internal/selfupdate"
	"github.com/ConductorOne/c1i/internal/transport"
	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"
	"golang.org/x/term"
)

const (
	updateCacheFileName   = "update.json"
	updateCacheTempPrefix = ".update-"
	updateCheckInterval   = 24 * time.Hour
	updateCheckTimeout    = 3 * time.Second
)

type updateCache struct {
	CheckedAt  time.Time `json:"checked_at"`
	Stable     string    `json:"stable"`
	Yanked     bool      `json:"yanked"`
	NotifiedAt time.Time `json:"notified_at"`
}

type updateNotifier struct {
	writing sync.Mutex
	path    string
	current string
	cached  updateCache
	result  <-chan updateCache
	done    chan struct{}
	cancel  context.CancelFunc
}

var (
	updateIsTerminal  = term.IsTerminal
	updateNow         = time.Now
	updateDetect      = selfupdate.Detect
	updateWithTimeout = context.WithTimeout
	newUpdateClient   = func() *selfupdate.Client {
		return &selfupdate.Client{HTTP: transport.New(nil,
			transport.WithTimeout(updateCheckTimeout), transport.WithMaxRetries(0),
			transport.WithMaxResponseBytes(selfupdate.MaxMetadataBytes))}
	}
)

func startUpdateNotifier(ctx context.Context, args []string) *updateNotifier {
	if !updateIsTerminal(int(os.Stdout.Fd())) || !updateIsTerminal(int(os.Stderr.Fd())) || !isReleaseVersion(Version) {
		return nil
	}
	for _, name := range []string{"CI", "C1I_NO_UPDATE_NOTIFIER", "NO_UPDATE_NOTIFIER"} {
		if _, set := os.LookupEnv(name); set {
			return nil
		}
	}
	command, _, err := rootCmd.Find(args)
	if err != nil || command.CommandPath() == rootCmd.CommandPath()+" upgrade" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return nil
	}
	path := filepath.Join(home, cacheDirName, "cache", updateCacheFileName)
	n := &updateNotifier{path: path, current: Version, cached: readUpdateCache(path)}
	if age := updateNow().Sub(n.cached.CheckedAt); age >= 0 && age <= updateCheckInterval {
		return n
	}
	ctx, n.cancel = updateWithTimeout(ctx, updateCheckTimeout)
	results := make(chan updateCache, 1)
	n.result = results
	n.done = make(chan struct{})
	factory, cached, now := newUpdateClient, n.cached, updateNow
	go func() {
		defer close(n.done)
		if !prepareUpdateCache(path) || ctx.Err() != nil {
			return
		}
		client := factory()
		idx, err := client.Index(ctx)
		if err != nil || ctx.Err() != nil {
			return
		}
		n.writing.Lock()
		defer n.writing.Unlock()
		if ctx.Err() != nil {
			return
		}
		cached.CheckedAt = now()
		cached.Stable = idx.Channels["stable"]
		cached.Yanked = idx.Semvers[cached.Stable].Yanked
		if writeUpdateCache(path, cached) {
			results <- cached
		}
	}()
	return n
}

func (n *updateNotifier) finish(cmd *cobra.Command, success bool) {
	if n == nil {
		return
	}
	if n.cancel != nil {
		n.cancel()
	}
	// Never join the worker: a short command uses the previous result.
	if !n.writing.TryLock() {
		return
	}
	defer n.writing.Unlock()
	select {
	case n.cached = <-n.result:
	default:
	}
	noticeAge := updateNow().Sub(n.cached.NotifiedAt)
	if !success || cmd.CommandPath() == rootCmd.CommandPath()+" upgrade" || n.cached.Yanked || !newerRelease(n.cached.Stable, n.current) || (noticeAge >= 0 && noticeAge < updateCheckInterval) {
		return
	}
	tag := "v" + strings.TrimPrefix(strings.TrimSpace(n.cached.Stable), "v")
	if !semver.IsValid(tag) {
		return
	}
	execPath, err := upgradeExecutable()
	if err != nil {
		return
	}
	method, hint := updateDetect(execPath, runtime.GOOS)
	instruction := method.Command()
	if method == selfupdate.Standalone {
		instruction = "c1i upgrade"
	}
	if instruction != "" {
		instruction = "Run: " + instruction
	} else {
		instruction = hint
	}
	if method == selfupdate.Docker {
		instruction = hint
	}
	n.cached.NotifiedAt = updateNow()
	if !writeUpdateCache(n.path, n.cached) {
		return
	}
	notice(cmd, noticeInfo, fmt.Sprintf("Update available: c1i %s → %s\nhttps://github.com/ConductorOne/c1i/releases/tag/%s\n%s",
		n.current, n.cached.Stable, tag, instruction), nil)
}

func readUpdateCache(path string) updateCache {
	// Bound corrupt cache files just as we bound the index response.
	f, err := os.Open(path) // #nosec G304 -- fixed filename under the user's cache directory
	if err != nil {
		return updateCache{}
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	var cached updateCache
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &cached) != nil {
		return updateCache{}
	}
	return cached
}

func writeUpdateCache(path string, cached updateCache) bool {
	data, err := json.Marshal(cached)
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return false
	}
	f, err := os.CreateTemp(filepath.Dir(path), updateCacheTempPrefix+"*")
	if err != nil {
		return false
	}
	name := f.Name()
	defer func() { _ = os.Remove(name) }()
	_, err = f.Write(data)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return false
	}
	return os.Rename(name, path) == nil
}

func prepareUpdateCache(path string) bool {
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return false
	}
	f, err := os.CreateTemp(filepath.Dir(path), updateCacheTempPrefix+"*")
	if err != nil {
		return false
	}
	name := f.Name()
	defer func() { _ = os.Remove(name) }()
	return f.Close() == nil
}
