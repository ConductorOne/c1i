package cmd

import (
	"testing"

	"github.com/ConductorOne/c1i/internal/testsigstore"
	"github.com/sigstore/sigstore-go/pkg/root"
)

type fakeSigstore struct {
	authority *testsigstore.Authority
	root      root.TrustedMaterial
	modern    bool
}

func newFakeSigstore(t *testing.T) *fakeSigstore {
	t.Helper()
	authority := testsigstore.New(t)
	return &fakeSigstore{authority: authority, root: authority.Root}
}

func (f *fakeSigstore) sign(t *testing.T, manifest []byte, semver string) ([]byte, []byte, []byte) {
	t.Helper()
	f.authority.Options.Modern = f.modern
	return f.authority.Sign(t, manifest, semver)
}
