package cmd

import (
	"os"
	"path/filepath"
	"strings"
)

// cacheFiles is every completed file c1i keeps in ~/.c1i/cache. Other files
// are pruned on a spec refresh, except in-flight notifier temporary files,
// which their writer removes. Register a new cache file here.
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
	for _, e := range entries {
		if e.IsDir() || cacheFiles[e.Name()] || strings.HasPrefix(e.Name(), updateCacheTempPrefix) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}
