package transport

import (
	"runtime/debug"
	"testing"
)

func TestVersionFromBuildInfo(t *testing.T) {
	previous := buildVersion
	t.Cleanup(func() { buildVersion = previous })
	buildVersion = "v0.12.0"
	if got := versionFromBuildInfo(); got != "v0.12.0" {
		t.Fatalf("stamped version=%q", got)
	}
	buildVersion = ""
	want := "dev"
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		want = info.Main.Version
	}
	if got := versionFromBuildInfo(); got != want {
		t.Fatalf("unstamped version=%q, want %q", got, want)
	}
}
