package selfupdate

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ConductorOne/c1i/internal/testsigstore"
	bundlepb "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	"github.com/sigstore/sigstore-go/pkg/root"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestModernBundleProtoFieldNames(t *testing.T) {
	a := testsigstore.New(t)
	a.Options.Modern = true
	_, _, raw := a.Sign(t, realManifest, "v0.7.0")
	var pb bundlepb.Bundle
	if err := protojson.Unmarshal(raw, &pb); err != nil {
		t.Fatal(err)
	}
	raw, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(&pb)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyProduction(t, testAuthorityClient(a), realManifest, raw); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyInclusionPromiseIsNotSigningTime(t *testing.T) {
	for _, timestamp := range []bool{false, true} {
		name := "without timestamp"
		if timestamp {
			name = "with timestamp"
		}
		t.Run(name, func(t *testing.T) {
			a := testsigstore.New(t)
			a.Options = testsigstore.Options{Modern: true, NoSET: true}
			if timestamp {
				a.Options.TimestampTime = time.Now()
			}
			_, _, raw := a.Sign(t, realManifest, "v0.7.0")
			raw = editJSON(t, raw, func(b map[string]any) {
				entry := b["verificationMaterial"].(map[string]any)["tlogEntries"].([]any)[0].(map[string]any)
				entry["inclusionPromise"] = map[string]any{"signedEntryTimestamp": ""}
				entry["integratedTime"] = "1"
			})
			err := verifyProduction(t, testAuthorityClient(a), realManifest, raw)
			if timestamp {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "no proof of signing time verified") {
				t.Fatalf("error=%v", err)
			}
		})
	}
}

func TestLogEntryBodyMatchesDeclaredKindAndVersion(t *testing.T) {
	for _, modern := range []bool{false, true} {
		name := "legacy"
		if modern {
			name = "modern"
		}
		t.Run(name, func(t *testing.T) {
			for _, field := range []string{"kind", "apiVersion", "declaration"} {
				if !modern && field == "declaration" {
					continue
				}
				t.Run(field, func(t *testing.T) {
					a := testsigstore.New(t)
					a.Options.Modern = modern
					_, _, raw := a.Sign(t, realManifest, "v0.7.0")
					raw = editJSON(t, raw, func(b map[string]any) {
						var entry map[string]any
						key := "body"
						if modern {
							entry = b["verificationMaterial"].(map[string]any)["tlogEntries"].([]any)[0].(map[string]any)
							key = "canonicalizedBody"
						} else {
							entry = b["rekorBundle"].(map[string]any)["Payload"].(map[string]any)
						}
						if field == "declaration" {
							entry["kindVersion"].(map[string]any)["version"] = "0.0.2"
							return
						}
						decoded, err := base64.StdEncoding.DecodeString(entry[key].(string))
						if err != nil {
							t.Fatal(err)
						}
						var body map[string]any
						if err := json.Unmarshal(decoded, &body); err != nil {
							t.Fatal(err)
						}
						if field == "kind" {
							body[field] = "rekord"
						} else {
							body[field] = "0.0.2"
						}
						decoded, err = json.Marshal(body)
						if err != nil {
							t.Fatal(err)
						}
						entry[key] = base64.StdEncoding.EncodeToString(decoded)
					})
					err := verifyProduction(t, &Client{}, realManifest, raw)
					if err == nil || !strings.Contains(err.Error(), "log entry body kind/version does not match its declaration") {
						t.Fatalf("error=%v", err)
					}
				})
			}
		})
	}
}

func TestTrustRootValidationIsNotDownloadFailure(t *testing.T) {
	c := &Client{TrustedRoot: func(context.Context) (root.TrustedMaterial, error) { return nil, errors.New("invalid signed metadata") }}
	err := verifyProduction(t, c, realManifest, realRekorBundle)
	var download *TrustRootError
	if err == nil || errors.As(err, &download) || !strings.Contains(err.Error(), "metadata validation failed") || !strings.Contains(err.Error(), "reinstall") {
		t.Fatalf("error=%v", err)
	}
}

func TestVerificationCancellationHasNoRecoveryAdvice(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	c := &Client{TrustedRoot: func(context.Context) (root.TrustedMaterial, error) { cancel(); return nil, ctx.Err() }}
	err := c.VerifyManifest(ctx, realManifest, realRekorBundle, ReleaseSourceRepositoryURI, "v0.7.0", ReleaseSANPattern)
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "reinstall") || strings.Contains(err.Error(), "try again") {
		t.Fatalf("error=%v", err)
	}
}
