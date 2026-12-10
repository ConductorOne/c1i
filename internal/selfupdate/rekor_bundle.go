package selfupdate

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"

	bundlepb "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	commonpb "github.com/sigstore/protobuf-specs/gen/pb-go/common/v1"
	rekorpb "github.com/sigstore/protobuf-specs/gen/pb-go/rekor/v1"
	"github.com/sigstore/sigstore-go/pkg/bundle"
)

// legacyRekorBundle is the older cosign encoding of a manifest bundle.
type legacyRekorBundle struct {
	Base64Signature string `json:"base64Signature"`
	Cert            string `json:"cert"`
	RekorBundle     struct {
		SignedEntryTimestamp string `json:"SignedEntryTimestamp"`
		Payload              struct {
			Body           string `json:"body"`
			IntegratedTime int64  `json:"integratedTime"`
			LogIndex       int64  `json:"logIndex"`
			LogID          string `json:"logID"`
		} `json:"Payload"`
	} `json:"rekorBundle"`
}

func readLegacyBundle(manifest, rawBundle []byte) (*bundle.Bundle, error) {
	var legacy legacyRekorBundle
	if err := json.Unmarshal(rawBundle, &legacy); err != nil {
		return nil, fmt.Errorf("parsing Rekor bundle: %w", err)
	}

	bundleSignature, err := base64.StdEncoding.DecodeString(legacy.Base64Signature)
	if err != nil {
		return nil, fmt.Errorf("decoding Rekor bundle signature: %w", err)
	}
	bundleCertificate, err := decodeCertificate([]byte(legacy.Cert))
	if err != nil {
		return nil, fmt.Errorf("rekor bundle: %w", err)
	}
	body, err := base64.StdEncoding.DecodeString(legacy.RekorBundle.Payload.Body)
	if err != nil {
		return nil, fmt.Errorf("decoding Rekor bundle entry: %w", err)
	}
	if err := validateLogEntryBody(body, "hashedrekord", "0.0.1"); err != nil {
		return nil, err
	}
	logID, err := hex.DecodeString(legacy.RekorBundle.Payload.LogID)
	if err != nil {
		return nil, fmt.Errorf("decoding Rekor log ID: %w", err)
	}
	set, err := base64.StdEncoding.DecodeString(legacy.RekorBundle.SignedEntryTimestamp)
	if err != nil {
		return nil, fmt.Errorf("decoding Rekor signed entry timestamp: %w", err)
	}

	digest := sha256.Sum256(manifest)
	entity, err := bundle.NewBundle(&bundlepb.Bundle{
		MediaType: "application/vnd.dev.sigstore.bundle+json;version=0.1",
		Content: &bundlepb.Bundle_MessageSignature{MessageSignature: &commonpb.MessageSignature{
			MessageDigest: &commonpb.HashOutput{Algorithm: commonpb.HashAlgorithm_SHA2_256, Digest: digest[:]},
			Signature:     bundleSignature,
		}},
		VerificationMaterial: &bundlepb.VerificationMaterial{
			Content: &bundlepb.VerificationMaterial_Certificate{Certificate: &commonpb.X509Certificate{RawBytes: bundleCertificate.Raw}},
			TlogEntries: []*rekorpb.TransparencyLogEntry{{
				LogIndex:       legacy.RekorBundle.Payload.LogIndex,
				LogId:          &commonpb.LogId{KeyId: logID},
				KindVersion:    &rekorpb.KindVersion{Kind: "hashedrekord", Version: "0.0.1"},
				IntegratedTime: legacy.RekorBundle.Payload.IntegratedTime,
				InclusionPromise: &rekorpb.InclusionPromise{
					SignedEntryTimestamp: set,
				},
				CanonicalizedBody: body,
			}},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("building Rekor bundle: %w", err)
	}
	return entity, nil
}
