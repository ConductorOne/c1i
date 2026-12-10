package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ConductorOne/c1i/internal/testsigstore"
	"github.com/sigstore/sigstore-go/pkg/root"
)

func testAuthorityClient(a *testsigstore.Authority) *Client {
	return &Client{TrustedRoot: func(context.Context) (root.TrustedMaterial, error) { return a.Root, nil }}
}

func verifyProduction(t *testing.T, c *Client, manifest, raw []byte) error {
	t.Helper()
	return c.VerifyManifest(t.Context(), manifest, raw, ReleaseSourceRepositoryURI, "v0.7.0", ReleaseSANPattern)
}

func editJSON(t *testing.T, raw []byte, edit func(map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	edit(doc)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestBundleIdentityBothEncodings(t *testing.T) {
	cases := []struct {
		name string
		edit func(*testsigstore.Identity)
	}{
		{"repository", func(i *testsigstore.Identity) { i.Repository = "https://github.com/ConductorOne/baton-github-test" }},
		{"tag", func(i *testsigstore.Identity) { i.Ref = "refs/tags/v0.7.1" }},
		{"trigger", func(i *testsigstore.Identity) { i.Trigger = "workflow_dispatch" }},
		{"runner", func(i *testsigstore.Identity) { i.Runner = "self-hosted" }},
		{"workflow repository", func(i *testsigstore.Identity) {
			i.Workflow = "https://github.com/other/repo/.github/workflows/release.yaml@refs/tags/v4"
		}},
		{"workflow branch", func(i *testsigstore.Identity) {
			i.Workflow = "https://github.com/ConductorOne/github-workflows/.github/workflows/release.yaml@refs/heads/v4"
		}},
		{"workflow nonnumeric tag", func(i *testsigstore.Identity) {
			i.Workflow = "https://github.com/ConductorOne/github-workflows/.github/workflows/release.yaml@refs/tags/vfour"
		}},
		{"issuer", func(i *testsigstore.Identity) { i.Issuer = "https://other.invalid" }},
	}
	for _, modern := range []bool{false, true} {
		name := "legacy"
		if modern {
			name = "modern"
		}
		t.Run(name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					a := testsigstore.New(t)
					id := testsigstore.ReleaseIdentity()
					tc.edit(&id)
					a.Options = testsigstore.Options{Modern: modern, Identity: &id}
					_, _, raw := a.Sign(t, realManifest, "v0.7.0")
					calls := 0
					c := &Client{TrustedRoot: func(context.Context) (root.TrustedMaterial, error) { calls++; return nil, errors.New("must not fetch") }}
					err := verifyProduction(t, c, realManifest, raw)
					if err == nil || !strings.Contains(err.Error(), "certificate identity mismatch") {
						t.Fatalf("error = %v", err)
					}
					if calls != 0 {
						t.Fatal("identity failure fetched trust material")
					}
				})
			}
		})
	}
}

func TestBundleCertificateTimesValidlySigned(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	before, inside, after := now.Add(-10*time.Minute), now, now.Add(10*time.Minute)
	for _, modern := range []bool{false, true} {
		name := "legacy"
		if modern {
			name = "modern"
		}
		t.Run(name, func(t *testing.T) {
			cases := []struct {
				name              string
				log, tsa          time.Time
				noSET, v2, accept bool
			}{
				{"integrated inside", inside, time.Time{}, false, false, true},
				{"integrated before", before, time.Time{}, false, false, false},
				{"integrated after", after, time.Time{}, false, false, false},
			}
			if modern {
				cases = append(cases, []struct {
					name              string
					log, tsa          time.Time
					noSET, v2, accept bool
				}{
					{"timestamp only inside", inside, inside, true, true, true},
					{"timestamp only before", inside, before, true, true, false},
					{"timestamp only after", inside, after, true, true, false},
					{"both inside", inside, inside, false, false, true},
					{"integrated inside timestamp before", inside, before, false, false, false},
					{"integrated inside timestamp after", inside, after, false, false, false},
					{"integrated before timestamp inside", before, inside, false, false, false},
					{"integrated after timestamp inside", after, inside, false, false, false},
				}...)
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					a := testsigstore.New(t)
					a.Options = testsigstore.Options{Modern: modern, RekorV2: tc.v2, NoSET: tc.noSET, LogTime: tc.log, TimestampTime: tc.tsa, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Minute)}
					_, _, raw := a.Sign(t, realManifest, "v0.7.0")
					err := verifyProduction(t, testAuthorityClient(a), realManifest, raw)
					if tc.accept {
						if err != nil {
							t.Fatal(err)
						}
						return
					}
					if err == nil || !strings.Contains(err.Error(), "certificate not valid at the signing time") {
						t.Fatalf("expected certificate-time failure, got %v", err)
					}
				})
			}
		})
	}
}

type limitedRoot struct {
	root.TrustedMaterial
	noCA, noCT, noLog, noTSA bool
}

func (r limitedRoot) FulcioCertificateAuthorities() []root.CertificateAuthority {
	if r.noCA {
		return nil
	}
	return r.TrustedMaterial.FulcioCertificateAuthorities()
}
func (r limitedRoot) CTLogs() map[string]*root.TransparencyLog {
	if r.noCT {
		return nil
	}
	return r.TrustedMaterial.CTLogs()
}
func (r limitedRoot) RekorLogs() map[string]*root.TransparencyLog {
	if r.noLog {
		return nil
	}
	return r.TrustedMaterial.RekorLogs()
}
func (r limitedRoot) TimestampingAuthorities() []root.TimestampingAuthority {
	if r.noTSA {
		return nil
	}
	return r.TrustedMaterial.TimestampingAuthorities()
}

func TestBundleTamperingAndTrustBothEncodings(t *testing.T) {
	for _, modern := range []bool{false, true} {
		name := "legacy"
		if modern {
			name = "modern"
		}
		t.Run(name, func(t *testing.T) {
			a := testsigstore.New(t)
			a.Options.Modern = modern
			_, _, raw := a.Sign(t, realManifest, "v0.7.0")
			_, _, other := a.Sign(t, []byte("another manifest"), "v0.7.0")
			cases := []struct {
				name             string
				manifest, bundle []byte
				root             root.TrustedMaterial
				cause            string
			}{
				{name: "manifest changed", manifest: append(append([]byte(nil), realManifest...), ' '), cause: "signature does not match the manifest"},
				{name: "another manifest signature", bundle: other, cause: "signature does not match the manifest"},
				{name: "untrusted log", root: limitedRoot{TrustedMaterial: a.Root, noLog: true}, cause: "no log entry verified"},
				{name: "no CA", root: limitedRoot{TrustedMaterial: a.Root, noCA: true}, cause: "certificate chain or certificate-transparency check failed"},
				{name: "no CT", root: limitedRoot{TrustedMaterial: a.Root, noCT: true}, cause: "certificate chain or certificate-transparency check failed"},
			}
			for _, field := range []string{"SET", "integrated time"} {
				tampered := editJSON(t, raw, func(b map[string]any) {
					if modern {
						e := b["verificationMaterial"].(map[string]any)["tlogEntries"].([]any)[0].(map[string]any)
						if field == "SET" {
							e["inclusionPromise"].(map[string]any)["signedEntryTimestamp"] = "AAAA"
						} else {
							e["integratedTime"] = 1
						}
					} else {
						e := b["rekorBundle"].(map[string]any)
						if field == "SET" {
							e["SignedEntryTimestamp"] = "AAAA"
						} else {
							e["Payload"].(map[string]any)["integratedTime"] = 1
						}
					}
				})
				cases = append(cases, struct {
					name             string
					manifest, bundle []byte
					root             root.TrustedMaterial
					cause            string
				}{name: field, bundle: tampered, cause: "no log entry verified"})
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					tr := tc.root
					if tr == nil {
						tr = a.Root
					}
					c := &Client{TrustedRoot: func(context.Context) (root.TrustedMaterial, error) { return tr, nil }}
					m, b := tc.manifest, tc.bundle
					if m == nil {
						m = realManifest
					}
					if b == nil {
						b = raw
					}
					err := verifyProduction(t, c, m, b)
					if err == nil || !strings.Contains(err.Error(), tc.cause) || !strings.Contains(err.Error(), "reinstall") {
						t.Fatalf("error = %v, want %q and reinstall advice", err, tc.cause)
					}
				})
			}
		})
	}
}

func TestModernBundleRequiredContentAndTime(t *testing.T) {
	for _, tc := range []struct {
		name   string
		opts   testsigstore.Options
		edit   func(map[string]any)
		noTSA  bool
		accept bool
	}{
		{name: "proof alone is not time", opts: testsigstore.Options{Modern: true, NoSET: true}},
		{name: "v2 proof alone is not time", opts: testsigstore.Options{Modern: true, RekorV2: true}},
		{name: "untrusted timestamp", opts: testsigstore.Options{Modern: true, RekorV2: true, TimestampTime: time.Now()}, noTSA: true},
		{name: "untrusted timestamp ignored when SET valid", opts: testsigstore.Options{Modern: true, TimestampTime: time.Now()}, noTSA: true, accept: true},
		{name: "attestation envelope", opts: testsigstore.Options{Modern: true}, edit: func(b map[string]any) {
			delete(b, "messageSignature")
			b["dsseEnvelope"] = map[string]any{"payload": "e30=", "payloadType": "application/vnd.in-toto+json", "signatures": []any{map[string]any{"sig": "AAAA"}}}
		}},
		{name: "public key", opts: testsigstore.Options{Modern: true}, edit: func(b map[string]any) {
			m := b["verificationMaterial"].(map[string]any)
			delete(m, "certificate")
			m["publicKey"] = map[string]any{"hint": "key"}
		}},
		{name: "future media type", opts: testsigstore.Options{Modern: true}, edit: func(b map[string]any) { b["mediaType"] = "application/vnd.dev.sigstore.bundle.v0.4+json" }},
		{name: "unlisted log kind", opts: testsigstore.Options{Modern: true}, edit: func(b map[string]any) {
			b["verificationMaterial"].(map[string]any)["tlogEntries"].([]any)[0].(map[string]any)["kindVersion"].(map[string]any)["kind"] = "rekord"
		}},
		{name: "timestamp edited", opts: testsigstore.Options{Modern: true, RekorV2: true, TimestampTime: time.Now()}, edit: func(b map[string]any) {
			b["verificationMaterial"].(map[string]any)["timestampVerificationData"].(map[string]any)["rfc3161Timestamps"].([]any)[0].(map[string]any)["signedTimestamp"] = "AAAA"
		}},
	} {
		expectedCause := "bundle not readable in either encoding"
		switch tc.name {
		case "proof alone is not time", "v2 proof alone is not time", "untrusted timestamp", "timestamp edited":
			expectedCause = "no proof of signing time verified"
		case "attestation envelope", "public key":
			expectedCause = "expected a message signature and a single certificate"
		case "future media type":
			expectedCause = "unsupported bundle media type"
		case "unlisted log kind":
			expectedCause = "unsupported log-entry kind or version"
		}
		t.Run(tc.name, func(t *testing.T) {
			a := testsigstore.New(t)
			a.Options = tc.opts
			_, _, raw := a.Sign(t, realManifest, "v0.7.0")
			if tc.edit != nil {
				raw = editJSON(t, raw, tc.edit)
			}
			tr := limitedRoot{TrustedMaterial: a.Root, noTSA: tc.noTSA}
			c := &Client{TrustedRoot: func(context.Context) (root.TrustedMaterial, error) { return tr, nil }}
			err := verifyProduction(t, c, realManifest, raw)
			if tc.accept {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), expectedCause) {
				t.Fatalf("error = %v, want %q", err, expectedCause)
			}
		})
	}
}

func TestBundleMalformedDoesNotFallBack(t *testing.T) {
	raw := editJSON(t, realRekorBundle, func(b map[string]any) { b["mediaType"] = "application/vnd.dev.sigstore.bundle.v0.3+json" })
	for _, b := range [][]byte{raw, []byte("not JSON"), []byte("{}"), []byte("null")} {
		err := verifyProduction(t, &Client{}, realManifest, b)
		if err == nil || !strings.Contains(err.Error(), "bundle not readable in either encoding") {
			t.Fatalf("error = %v", err)
		}
	}
}
