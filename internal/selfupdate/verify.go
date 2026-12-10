package selfupdate

import (
	"bytes"
	"context"
	"crypto"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ConductorOne/c1i/internal/transport"
	bundlepb "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/sigstore/sigstore-go/pkg/verify"
	"github.com/sigstore/sigstore/pkg/signature"
	"github.com/theupdateframework/go-tuf/v2/metadata"
	tuffetcher "github.com/theupdateframework/go-tuf/v2/metadata/fetcher"
	"google.golang.org/protobuf/encoding/protojson"
)

// The manifest is signed keylessly (Fulcio) by the shared release workflow
// running in c1i's repository. A wrong or absent pin makes the check worthless.
const (
	// Any major tag of the workflow, so its next major doesn't strand installed clients.
	ReleaseSANPattern          = `^https://github\.com/ConductorOne/github-workflows/\.github/workflows/release\.yaml@refs/tags/v[0-9]+$`
	releaseOIDCIssuer          = "https://token.actions.githubusercontent.com"
	ReleaseSourceRepositoryURI = "https://github.com/ConductorOne/c1i"
)

// releaseIdentity keeps issuer, trigger and runner fixed even for the test harness.
func releaseIdentity(repository, tag, workflowPattern string) (verify.CertificateIdentity, error) {
	if repository == "" || tag == "" || workflowPattern == "" {
		return verify.CertificateIdentity{}, errors.New("expected repository, tag and workflow pattern are required")
	}
	san, err := verify.NewSANMatcher("", workflowPattern)
	if err != nil {
		return verify.CertificateIdentity{}, err
	}
	issuer, err := verify.NewIssuerMatcher(releaseOIDCIssuer, "")
	if err != nil {
		return verify.CertificateIdentity{}, err
	}
	sourceRef := tag
	if !strings.HasPrefix(sourceRef, "refs/") {
		sourceRef = "refs/tags/v" + strings.TrimPrefix(tag, "v")
	}
	return verify.NewCertificateIdentity(san, issuer, certificate.Extensions{
		SourceRepositoryURI: repository,
		SourceRepositoryRef: sourceRef,
		BuildTrigger:        "push",
		RunnerEnvironment:   "github-hosted",
	})
}

// VerifyManifest verifies either bundle encoding over the exact downloaded bytes.
// Production callers supply the release constants; only tests vary the identity.
func (c *Client) VerifyManifest(ctx context.Context, manifestBytes, rawBundle []byte, repository, tag, workflowPattern string) error {
	if err := c.verifyManifest(ctx, manifestBytes, rawBundle, repository, tag, workflowPattern); err != nil {
		var download *TrustRootError
		if errors.As(err, &download) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("manifest signature verification failed: %w; this copy cannot verify the release; reinstall: download the current build from https://dist.conductorone.com/ConductorOne/c1i or use the install method in the README's Installation section", err)
	}
	return nil
}

// TrustRootError distinguishes an unavailable download from untrusted material.
type TrustRootError struct{ Err error }

func (e *TrustRootError) Error() string { return fmt.Sprintf("trust root unavailable: %v", e.Err) }
func (e *TrustRootError) Unwrap() error { return e.Err }

func (c *Client) verifyManifest(ctx context.Context, manifestBytes, rawBundle []byte, repository, tag, workflowPattern string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entity, err := readManifestBundle(manifestBytes, rawBundle)
	if err != nil {
		return fmt.Errorf("bundle not readable in either encoding: %w", err)
	}
	content, err := entity.VerificationContent()
	if err != nil {
		return fmt.Errorf("bundle not readable in either encoding: %w", err)
	}
	leaf := content.Certificate()
	if leaf == nil || entity.GetMessageSignature() == nil {
		return errors.New("bundle not readable in either encoding: expected a message signature and a single certificate")
	}

	// Reject bad identity and signature before fetching any trust material.
	id, err := releaseIdentity(repository, tag, workflowPattern)
	if err != nil {
		return fmt.Errorf("certificate identity mismatch: %w", err)
	}
	summary, err := certificate.SummarizeCertificate(leaf)
	if err != nil {
		return fmt.Errorf("certificate identity mismatch: %w", err)
	}
	if err := id.Verify(summary); err != nil {
		return fmt.Errorf("certificate identity mismatch: %w", err)
	}
	sig := entity.GetMessageSignature()
	digest := sha256.Sum256(manifestBytes)
	if sig.GetMessageDigest().GetAlgorithm().String() != "SHA2_256" || !bytes.Equal(sig.GetMessageDigest().GetDigest(), digest[:]) {
		return errors.New("signature does not match the manifest: SHA-256 digest differs")
	}
	sv, err := signature.LoadVerifier(leaf.PublicKey, crypto.SHA256)
	if err != nil {
		return fmt.Errorf("signature does not match the manifest: %w", err)
	}
	if err := sv.VerifySignature(bytes.NewReader(sig.GetSignature()), bytes.NewReader(manifestBytes)); err != nil {
		return fmt.Errorf("signature does not match the manifest: %w", err)
	}

	trustedRoot, err := c.trustedRoot(ctx)
	if err != nil {
		var download *TrustRootError
		if errors.As(err, &download) {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("trust root unavailable: metadata validation failed: %w", err)
	}
	v, err := verify.NewVerifier(trustedRoot, verify.WithTransparencyLog(1),
		verify.WithObserverTimestamps(1), verify.WithSignedCertificateTimestamps(1))
	if err != nil {
		return fmt.Errorf("certificate chain or certificate-transparency check failed: %w", err)
	}
	// Stage APIs give stable cause categories without matching library prose.
	checked := &timeCheckingBundle{Bundle: entity}
	logTimes, err := v.VerifyTransparencyLogInclusion(checked)
	if err != nil {
		if checked.invalidTime {
			return fmt.Errorf("certificate not valid at the signing time: %w", err)
		}
		return fmt.Errorf("no log entry verified: %w", err)
	}
	times, err := v.VerifyObserverTimestamps(entity, logTimes)
	if err != nil {
		return fmt.Errorf("no proof of signing time verified: %w", err)
	}
	for _, ts := range times {
		if ts.Timestamp.Before(leaf.NotBefore) || ts.Timestamp.After(leaf.NotAfter) {
			return errors.New("certificate not valid at the signing time")
		}
	}
	if _, err := v.Verify(entity, verify.NewPolicy(verify.WithArtifactDigest("sha256", digest[:]), verify.WithCertificateIdentity(id))); err != nil {
		return fmt.Errorf("certificate chain or certificate-transparency check failed: %w", err)
	}
	return nil
}

// Record the library's validity decision without changing its result.
type timeCheckingBundle struct {
	*bundle.Bundle
	invalidTime bool
}

func (b *timeCheckingBundle) VerificationContent() (verify.VerificationContent, error) {
	content, err := b.Bundle.VerificationContent()
	if err != nil {
		return nil, err
	}
	return timeCheckingContent{VerificationContent: content, invalidTime: &b.invalidTime}, nil
}

type timeCheckingContent struct {
	verify.VerificationContent
	invalidTime *bool
}

func (c timeCheckingContent) ValidAtTime(t time.Time, material root.TrustedMaterial) bool {
	valid := c.VerificationContent.ValidAtTime(t, material)
	if !valid {
		*c.invalidTime = true
	}
	return valid
}

// Encoding is selected once from content, never by trying a second verifier.
func readManifestBundle(manifest, raw []byte) (*bundle.Bundle, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	_, camelCase := fields["mediaType"]
	_, snakeCase := fields["media_type"]
	if !camelCase && !snakeCase {
		for _, key := range []string{"base64Signature", "cert", "rekorBundle"} {
			if _, ok := fields[key]; !ok {
				return nil, fmt.Errorf("missing %s", key)
			}
		}
		return readLegacyBundle(manifest, raw)
	}
	var entity bundlepb.Bundle
	if err := protojson.Unmarshal(raw, &entity); err != nil {
		return nil, err
	}
	if entity.MediaType != "application/vnd.dev.sigstore.bundle.v0.3+json" {
		return nil, errors.New("unsupported bundle media type")
	}
	if entity.GetMessageSignature() == nil || entity.GetVerificationMaterial().GetCertificate() == nil {
		return nil, errors.New("expected a message signature and a single certificate")
	}
	for _, entry := range entity.GetVerificationMaterial().GetTlogEntries() {
		kind := entry.GetKindVersion()
		if kind.GetKind() != "hashedrekord" || (kind.GetVersion() != "0.0.1" && kind.GetVersion() != "0.0.2") {
			return nil, errors.New("unsupported log-entry kind or version")
		}
		if err := validateLogEntryBody(entry.GetCanonicalizedBody(), kind.GetKind(), kind.GetVersion()); err != nil {
			return nil, err
		}
		if entry.GetInclusionProof() == nil || entry.GetInclusionProof().GetCheckpoint().GetEnvelope() == "" {
			return nil, errors.New("log entry requires an inclusion proof and signed checkpoint")
		}
		// An inclusion proof does not authenticate integratedTime.
		if len(entry.GetInclusionPromise().GetSignedEntryTimestamp()) == 0 || kind.GetVersion() == "0.0.2" {
			entry.InclusionPromise = nil
			entry.IntegratedTime = 0
		}
	}
	return bundle.NewBundle(&entity)
}

func validateLogEntryBody(raw []byte, kind, version string) error {
	var body struct {
		Kind         string `json:"kind"`
		Version      string `json:"apiVersion"`
		ProtoVersion string `json:"api_version"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return fmt.Errorf("parsing log entry body: %w", err)
	}
	if body.ProtoVersion != "" {
		if body.Version != "" {
			return errors.New("ambiguous log entry body version")
		}
		body.Version = body.ProtoVersion
	}
	if body.Kind != kind || body.Version != version {
		return errors.New("log entry body kind/version does not match its declaration")
	}
	return nil
}

func decodeCertificate(certBase64 []byte) (*x509.Certificate, error) {
	certPEM, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(certBase64)))
	if err != nil {
		return nil, fmt.Errorf("decoding certificate: %w", err)
	}
	block, _ := pem.Decode(certPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("certificate is not PEM-encoded")
	}
	return x509.ParseCertificate(block.Bytes)
}

func (c *Client) trustedRoot(ctx context.Context) (root.TrustedMaterial, error) {
	if c.TrustedRoot != nil {
		return c.TrustedRoot(ctx)
	}
	opts := tuf.DefaultOptions().WithContext(ctx).WithFetcher(tufFetcher{ctx: ctx, doer: c.HTTP})
	return root.FetchTrustedRootWithOptions(opts)
}

// tufFetcher routes TUF downloads through the shared transport, so they get
// the redirect guard, --debug and --max-retries.
type tufFetcher struct {
	ctx  context.Context
	doer Doer
}

var _ tuffetcher.Fetcher = tufFetcher{}

type tufHTTPError struct {
	*metadata.ErrDownloadHTTP
	response *transport.APIError
}

func (e *tufHTTPError) Unwrap() []error { return []error{e.ErrDownloadHTTP, e.response} }

func (f tufFetcher) DownloadFile(url string, maxLength int64, _ time.Duration) ([]byte, error) {
	req, err := http.NewRequestWithContext(f.ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := f.doer.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, &TrustRootError{Err: err}
	}
	// go-tuf stops probing for newer roots on this typed 404.
	if resp.StatusCode != http.StatusOK {
		return nil, &TrustRootError{Err: &tufHTTPError{
			ErrDownloadHTTP: &metadata.ErrDownloadHTTP{StatusCode: resp.StatusCode, URL: url},
			response:        &transport.APIError{Method: http.MethodGet, Path: req.URL.String(), StatusCode: resp.StatusCode, Body: string(resp.Body)},
		}}
	}
	if int64(len(resp.Body)) > maxLength {
		return nil, &metadata.ErrDownloadLengthMismatch{Msg: fmt.Sprintf("%s exceeds %d bytes", url, maxLength)}
	}
	return resp.Body, nil
}
