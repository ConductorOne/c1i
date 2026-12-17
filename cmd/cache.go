package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// cacheFiles is every completed file c1i keeps in ~/.c1i/cache. Other files
// are pruned on a spec refresh; notifier temporary files are kept only while a
// live writer could still own them. Register a new cache file here.
var cacheFiles = map[string]bool{cacheFileName: true, updateCacheFileName: true}

// pruneCacheDir is best-effort: cleanup must never fail the command. It skips
// subdirectories, a symlinked dir (Lstat sees a link, not a dir) whose target
// may hold files c1i doesn't own, and a relative dir, which would sweep the
// working directory instead.
func pruneCacheDir(dir string) {
	if !filepath.IsAbs(dir) {
		return
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	now := updateNow()
	for _, e := range entries {
		if e.IsDir() || cacheFiles[e.Name()] {
			continue
		}
		if strings.HasPrefix(e.Name(), updateCacheTempPrefix) && tempIsYoung(e, now) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}

// pruneUpdateTemps removes notifier temporary files left by a process that
// exited while the worker was preparing its cache write. It runs only when a
// new check starts, so it does not add per-command directory reads.
func pruneUpdateTemps(dir string) {
	if !filepath.IsAbs(dir) {
		return
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	now := updateNow()
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), updateCacheTempPrefix) {
			continue
		}
		if !tempIsYoung(e, now) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func tempIsYoung(e os.DirEntry, now time.Time) bool {
	info, err := e.Info()
	return err == nil && now.Sub(info.ModTime()) < updateTempGrace
}
