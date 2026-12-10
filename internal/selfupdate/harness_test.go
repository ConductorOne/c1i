package selfupdate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/ConductorOne/c1i/internal/transport"
)

var harnessVariables = []string{"C1ITEST_VERIFY_MANIFEST", "C1ITEST_VERIFY_BUNDLE", "C1ITEST_VERIFY_REPOSITORY", "C1ITEST_VERIFY_TAG", "C1ITEST_VERIFY_WORKFLOW_PATTERN"}

func harnessInputs() ([]string, error) {
	values := make([]string, len(harnessVariables))
	anySet := false
	for i, name := range harnessVariables {
		values[i] = os.Getenv(name)
		anySet = anySet || values[i] != ""
	}
	if !anySet {
		return nil, nil
	}
	for i, name := range harnessVariables {
		if values[i] == "" {
			return nil, fmt.Errorf("%s is required", name)
		}
	}
	return values, nil
}

func verifyHarness(ctx context.Context, c *Client, values []string) error {
	manifest, err := os.ReadFile(values[0])
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(values[1])
	if err != nil {
		return err
	}
	return c.VerifyManifest(ctx, manifest, raw, values[2], values[3], values[4])
}

// Run from the released tag, with its go.mod/go.sum, before producer promotion.
func TestVerifyManifestBundleHarness(t *testing.T) {
	values, err := harnessInputs()
	if err != nil {
		t.Fatal(err)
	}
	if values == nil {
		t.Skip("set all C1ITEST_VERIFY_* harness variables to verify a real bundle")
	}
	c := &Client{HTTP: transport.New(nil, transport.WithMaxResponseBytes(MaxMetadataBytes))}
	if err := verifyHarness(t.Context(), c, values); err != nil {
		t.Fatal(err)
	}
}

func TestBundleHarnessInputsAndIdentity(t *testing.T) {
	for _, name := range harnessVariables {
		t.Setenv(name, "")
	}
	if values, err := harnessInputs(); values != nil || err != nil {
		t.Fatalf("unset harness = %v, %v", values, err)
	}
	t.Setenv(harnessVariables[0], "manifest")
	if _, err := harnessInputs(); err == nil {
		t.Fatal("accepted partial harness configuration")
	}
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "manifest.json")
	bundlePath := filepath.Join(dir, "bundle.json")
	if err := os.WriteFile(manifestPath, realManifest, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundlePath, realRekorBundle, 0o600); err != nil {
		t.Fatal(err)
	}
	values := []string{manifestPath, bundlePath, ReleaseSourceRepositoryURI, "v0.7.0", ReleaseSANPattern}
	for i, name := range harnessVariables {
		t.Setenv(name, values[i])
	}
	actual, err := harnessInputs()
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyHarness(t.Context(), offlineClient(t, nil), actual); err != nil {
		t.Fatal(err)
	}
	for i, wrong := range map[int]string{2: "https://github.com/ConductorOne/baton-github-test", 3: "v0.7.1", 4: "^" + regexp.QuoteMeta("https://other.invalid/workflow") + "$"} {
		mismatch := append([]string(nil), actual...)
		mismatch[i] = wrong
		if err := verifyHarness(t.Context(), offlineClient(t, nil), mismatch); err == nil {
			t.Fatalf("accepted mismatching %s", harnessVariables[i])
		}
	}
}
