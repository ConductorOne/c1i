package selfupdate

import (
	"context"
	_ "embed"
	"regexp"
	"strings"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/root"
)

var (
	//go:embed testdata/github-actions-checksums.txt
	actionsArtifact []byte
	//go:embed testdata/github-actions-checksums.sigstore.json
	actionsBundle []byte
	//go:embed testdata/github-actions-trusted_root.json
	actionsTrustedRoot []byte
	//go:embed testdata/cosign-v3-manifest.json
	v3Manifest []byte
	//go:embed testdata/cosign-v3-manifest.sigstore.json
	v3Bundle []byte
)

const actionsRepository = "https://github.com/ConductorOne/baton-github-test"
const actionsTag = "v0.0.1-test.wave1.gw3.1"
const actionsWorkflow = "https://github.com/ConductorOne/github-workflows/.github/workflows/release.yaml@e76c0052891e9ba2c06d5c2256c2706b3ffb1440"

func TestRealGitHubActionsNewEncoding(t *testing.T) {
	tr, err := root.NewTrustedRootFromJSON(actionsTrustedRoot)
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{TrustedRoot: func(context.Context) (root.TrustedMaterial, error) { return tr, nil }}
	pattern := "^" + regexp.QuoteMeta(actionsWorkflow) + "$"
	if err := c.VerifyManifest(t.Context(), actionsArtifact, actionsBundle, actionsRepository, actionsTag, pattern); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, repository, tag, workflow string }{
		{"repository", ReleaseSourceRepositoryURI, actionsTag, pattern},
		{"tag", actionsRepository, "v0.0.1-test.other", pattern},
		{"workflow", actionsRepository, actionsTag, ReleaseSANPattern},
		{"production identity", ReleaseSourceRepositoryURI, "v0.7.0", ReleaseSANPattern},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := c.VerifyManifest(t.Context(), actionsArtifact, actionsBundle, tc.repository, tc.tag, tc.workflow)
			if err == nil || !strings.Contains(err.Error(), "certificate identity mismatch") {
				t.Fatalf("error=%v", err)
			}
		})
	}
}

const v3SourceRef = "refs/heads/steve.gontzes/cli1-cosign-v3-fixture"
const v3Workflow = "https://github.com/ConductorOne/baton-github-test/.github/workflows/cli1-cosign-v3-fixture.yaml@" + v3SourceRef

func TestRealCosignV3GitHubActions(t *testing.T) {
	tr, err := root.NewTrustedRootFromJSON(actionsTrustedRoot)
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{TrustedRoot: func(context.Context) (root.TrustedMaterial, error) { return tr, nil }}
	pattern := "^" + regexp.QuoteMeta(v3Workflow) + "$"
	for _, tc := range []struct{ name, repository, tag, workflow string }{
		{"matching fixture identity", actionsRepository, v3SourceRef, pattern},
		{"wrong repository", ReleaseSourceRepositoryURI, v3SourceRef, pattern},
		{"wrong ref", actionsRepository, "v0.7.0", pattern},
		{"wrong workflow", actionsRepository, v3SourceRef, ReleaseSANPattern},
		{"production identity", ReleaseSourceRepositoryURI, "v0.7.0", ReleaseSANPattern},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := c.VerifyManifest(t.Context(), v3Manifest, v3Bundle, tc.repository, tc.tag, tc.workflow)
			if tc.name == "matching fixture identity" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "certificate identity mismatch") {
				t.Fatalf("error=%v", err)
			}
		})
	}
	t.Run("real timestamp-only proof of time", func(t *testing.T) {
		raw := editJSON(t, v3Bundle, func(b map[string]any) {
			entry := b["verificationMaterial"].(map[string]any)["tlogEntries"].([]any)[0].(map[string]any)
			delete(entry, "inclusionPromise")
			// Unsigned integratedTime must not be used, even when out of validity.
			entry["integratedTime"] = "1"
		})
		if err := c.VerifyManifest(t.Context(), v3Manifest, raw, actionsRepository, v3SourceRef, pattern); err != nil {
			t.Fatal(err)
		}
	})
}
