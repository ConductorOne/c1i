// Package testsigstore supplies disposable signing services for tests only.
package testsigstore

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/url"
	"testing"
	"time"

	"github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
	"github.com/digitorus/timestamp"
	commonpb "github.com/sigstore/protobuf-specs/gen/pb-go/common/v1"
	tilespb "github.com/sigstore/rekor-tiles/v2/pkg/generated/protobuf"
	rekornote "github.com/sigstore/rekor-tiles/v2/pkg/note"
	"github.com/sigstore/rekor/pkg/util"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore/pkg/signature"
	"golang.org/x/mod/sumdb/note"
	"google.golang.org/protobuf/encoding/protojson"
)

type Identity struct {
	Workflow, Issuer, Repository, Ref, Trigger, Runner string
}

type Options struct {
	Modern, RekorV2, NoSET                      bool
	LogTime, TimestampTime, NotBefore, NotAfter time.Time
	Identity                                    *Identity
}

func ReleaseIdentity() Identity {
	return Identity{
		Workflow:   "https://github.com/ConductorOne/github-workflows/.github/workflows/release.yaml@refs/tags/v4",
		Issuer:     "https://token.actions.githubusercontent.com",
		Repository: "https://github.com/ConductorOne/c1i",
		Ref:        "refs/tags/v0.7.0", Trigger: "push", Runner: "github-hosted",
	}
}

// Authority is a throwaway Fulcio CA, CT log and Rekor log, so a test can
// sign any manifest the way c1i's release workflow does and verify it for real.
type Authority struct {
	ca                   *x509.Certificate
	caKey, ctKey, rkrKey *ecdsa.PrivateKey
	Root                 root.TrustedMaterial
	Options              Options
	tsa                  *x509.Certificate
	tsaKey               *ecdsa.PrivateKey
}

func New(t *testing.T) *Authority {
	t.Helper()
	f := &Authority{caKey: newKey(t), ctKey: newKey(t), rkrKey: newKey(t)}
	now := time.Now().UTC().Truncate(time.Second)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "fake fulcio"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	f.ca = createCert(t, tmpl, tmpl, &f.caKey.PublicKey, f.caKey)

	logs := func(key *ecdsa.PrivateKey) map[string]*root.TransparencyLog {
		id := logID(t, key)
		return map[string]*root.TransparencyLog{hex.EncodeToString(id): {
			BaseURL: "https://log.invalid", ID: id, ValidityPeriodStart: now.Add(-time.Hour),
			HashFunc: crypto.SHA256, PublicKey: key.Public(), SignatureHashFunc: crypto.SHA256,
		}}
	}
	f.tsaKey = newKey(t)
	tsaTemplate := &x509.Certificate{SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "test TSA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageTimeStamping}}
	eku, err := asn1.Marshal([]asn1.ObjectIdentifier{{1, 3, 6, 1, 5, 5, 7, 3, 8}})
	if err != nil {
		t.Fatal(err)
	}
	tsaTemplate.ExtraExtensions = []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 37}, Critical: true, Value: eku}}
	f.tsa = createCert(t, tsaTemplate, f.ca, &f.tsaKey.PublicKey, f.caKey)
	tr, err := root.NewTrustedRoot(root.TrustedRootMediaType01,
		[]root.CertificateAuthority{&root.FulcioCertificateAuthority{Root: f.ca, ValidityPeriodStart: now.Add(-time.Hour)}},
		logs(f.ctKey), []root.TimestampingAuthority{&root.SigstoreTimestampingAuthority{Root: f.ca, Leaf: f.tsa, ValidityPeriodStart: now.Add(-time.Hour)}}, logs(f.rkrKey))
	if err != nil {
		t.Fatal(err)
	}
	f.Root = tr
	return f
}

// sign returns dist's signature material for manifest: the base64 signature,
// the base64 PEM certificate (identity for semver), and the Rekor bundle.
func (f *Authority) Sign(t *testing.T, manifest []byte, semver string) (sigB64, certB64, bundle []byte) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	if f.Options.LogTime.IsZero() {
		f.Options.LogTime = now
	}
	leafKey := newKey(t)
	cert := f.leaf(t, leafKey, "refs/tags/"+semver)
	digest := sha256.Sum256(manifest)
	sig, err := ecdsa.SignASN1(rand.Reader, leafKey, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sigB64 = []byte(base64.StdEncoding.EncodeToString(sig))
	certB64 = []byte(base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})))

	body, _ := json.Marshal(map[string]any{
		"apiVersion": "0.0.1",
		"kind":       "hashedrekord",
		"spec": map[string]any{
			"data":      map[string]any{"hash": map[string]any{"algorithm": "sha256", "value": hex.EncodeToString(digest[:])}},
			"signature": map[string]any{"content": string(sigB64), "publicKey": map[string]any{"content": string(certB64)}},
		},
	})
	// Field order is the canonical (sorted) JSON the SET signs.
	payload := struct {
		Body           string `json:"body"`
		IntegratedTime int64  `json:"integratedTime"`
		LogID          string `json:"logID"`
		LogIndex       int64  `json:"logIndex"`
	}{base64.StdEncoding.EncodeToString(body), f.Options.LogTime.Unix(), hex.EncodeToString(logID(t, f.rkrKey)), 0}
	canonical, _ := json.Marshal(payload)
	set := signDigest(t, f.rkrKey, canonical)
	bundle, _ = json.Marshal(map[string]any{
		"base64Signature": string(sigB64),
		"cert":            string(certB64),
		"rekorBundle":     map[string]any{"SignedEntryTimestamp": base64.StdEncoding.EncodeToString(set), "Payload": payload},
	})
	if f.Options.Modern {
		bundle = f.modern(t, manifest, sig, cert, body, set)
	}
	return sigB64, certB64, bundle
}

func (f *Authority) modern(t *testing.T, manifest, sig []byte, cert *x509.Certificate, body, set []byte) []byte {
	t.Helper()
	digest := sha256.Sum256(manifest)
	version := "0.0.1"
	if f.Options.RekorV2 {
		version = "0.0.2"
		entry := &tilespb.Entry{
			ApiVersion: version, Kind: "hashedrekord",
			Spec: &tilespb.Spec{Spec: &tilespb.Spec_HashedRekordV002{HashedRekordV002: &tilespb.HashedRekordLogEntryV002{
				Data: &commonpb.HashOutput{Algorithm: commonpb.HashAlgorithm_SHA2_256, Digest: digest[:]},
				Signature: &tilespb.Signature{Content: sig, Verifier: &tilespb.Verifier{
					KeyDetails: commonpb.PublicKeyDetails_PKIX_ECDSA_P256_SHA_256,
					Verifier:   &tilespb.Verifier_X509Certificate{X509Certificate: &commonpb.X509Certificate{RawBytes: cert.Raw}},
				}},
			}}},
		}
		var err error
		body, err = protojson.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		body, err = jsoncanonicalizer.Transform(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	hash := sha256.Sum256(append([]byte{0}, body...))
	sv, err := signature.LoadECDSASignerVerifier(f.rkrKey, crypto.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	var checkpoint []byte
	if f.Options.RekorV2 {
		ns, err := rekornote.NewNoteSigner(t.Context(), "log.invalid", sv)
		if err != nil {
			t.Fatal(err)
		}
		checkpoint, err = note.Sign(&note.Note{Text: "log.invalid\n1\n" + base64.StdEncoding.EncodeToString(hash[:]) + "\n"}, ns)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		checkpoint, err = util.CreateAndSignCheckpoint(t.Context(), "log.invalid", 0, 1, hash[:], sv)
		if err != nil {
			t.Fatal(err)
		}
	}
	entry := map[string]any{
		"logIndex": "0", "logId": map[string]any{"keyId": logID(t, f.rkrKey)},
		"kindVersion":       map[string]any{"kind": "hashedrekord", "version": version},
		"canonicalizedBody": body,
		"inclusionProof": map[string]any{"logIndex": "0", "treeSize": "1", "rootHash": hash[:], "hashes": []string{},
			"checkpoint": map[string]any{"envelope": string(checkpoint)}},
	}
	if !f.Options.NoSET && !f.Options.RekorV2 {
		entry["integratedTime"] = f.Options.LogTime.Unix()
		entry["inclusionPromise"] = map[string]any{"signedEntryTimestamp": set}
	}
	material := map[string]any{"certificate": map[string]any{"rawBytes": cert.Raw}, "tlogEntries": []any{entry}}
	if !f.Options.TimestampTime.IsZero() {
		request, err := timestamp.CreateRequest(bytes.NewReader(sig), &timestamp.RequestOptions{Hash: crypto.SHA256})
		if err != nil {
			t.Fatal(err)
		}
		req, err := timestamp.ParseRequest(request)
		if err != nil {
			t.Fatal(err)
		}
		ts := timestamp.Timestamp{HashAlgorithm: req.HashAlgorithm, HashedMessage: req.HashedMessage,
			Time: f.Options.TimestampTime, Policy: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 2}, AddTSACertificate: true}
		response, err := ts.CreateResponseWithOpts(f.tsa, f.tsaKey, crypto.SHA256)
		if err != nil {
			t.Fatal(err)
		}
		material["timestampVerificationData"] = map[string]any{"rfc3161Timestamps": []any{map[string]any{"signedTimestamp": response}}}
	}
	raw, err := json.Marshal(map[string]any{
		"mediaType":            "application/vnd.dev.sigstore.bundle.v0.3+json",
		"messageSignature":     map[string]any{"messageDigest": map[string]any{"algorithm": "SHA2_256", "digest": digest[:]}, "signature": sig},
		"verificationMaterial": material,
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// leaf issues a release-workflow certificate with an embedded SCT.
func (f *Authority) leaf(t *testing.T, key *ecdsa.PrivateKey, ref string) *x509.Certificate {
	t.Helper()
	san, _ := url.Parse("https://github.com/ConductorOne/github-workflows/.github/workflows/release.yaml@refs/tags/v4")
	ext := func(n int, v string) pkix.Extension {
		der, err := asn1.MarshalWithParams(v, "utf8")
		if err != nil {
			t.Fatal(err)
		}
		return pkix.Extension{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, n}, Value: der}
	}
	now := time.Now().UTC().Truncate(time.Second)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.Add(10 * time.Minute),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
		URIs:         []*url.URL{san},
		ExtraExtensions: []pkix.Extension{
			ext(8, "https://token.actions.githubusercontent.com"), ext(12, "https://github.com/ConductorOne/c1i"),
			ext(14, ref), ext(20, "push"), ext(11, "github-hosted"),
		},
	}
	if !f.Options.NotBefore.IsZero() {
		tmpl.NotBefore = f.Options.NotBefore
	}
	if !f.Options.NotAfter.IsZero() {
		tmpl.NotAfter = f.Options.NotAfter
	}
	if f.Options.Identity != nil {
		for i := range tmpl.ExtraExtensions {
			switch tmpl.ExtraExtensions[i].Id[len(tmpl.ExtraExtensions[i].Id)-1] {
			case 8:
				tmpl.ExtraExtensions[i] = ext(8, f.Options.Identity.Issuer)
			case 12:
				tmpl.ExtraExtensions[i] = ext(12, f.Options.Identity.Repository)
			case 14:
				tmpl.ExtraExtensions[i] = ext(14, f.Options.Identity.Ref)
			case 20:
				tmpl.ExtraExtensions[i] = ext(20, f.Options.Identity.Trigger)
			case 11:
				tmpl.ExtraExtensions[i] = ext(11, f.Options.Identity.Runner)
			}
		}
		u, err := url.Parse(f.Options.Identity.Workflow)
		if err != nil {
			t.Fatal(err)
		}
		tmpl.URIs = []*url.URL{u}
	}
	pre := createCert(t, tmpl, f.ca, &key.PublicKey, f.caKey)

	// RFC 6962 SCT over the precertificate entry.
	ts := uint64(now.UnixMilli()) // #nosec G115 -- a current time is positive
	issuerHash := sha256.Sum256(f.ca.RawSubjectPublicKeyInfo)
	var in []byte
	in = append(in, 0, 0) // v1, certificate_timestamp
	in = binary.BigEndian.AppendUint64(in, ts)
	in = append(in, 0, 1) // precert_entry
	in = append(in, issuerHash[:]...)
	tbs := pre.RawTBSCertificate
	in = append(in, byte((len(tbs)>>16)&0xff), byte((len(tbs)>>8)&0xff), byte(len(tbs)&0xff))
	in = append(in, tbs...)
	in = append(in, 0, 0) // no extensions
	sctSig := signDigest(t, f.ctKey, in)

	var sct []byte
	sct = append(sct, 0) // v1
	sct = append(sct, logID(t, f.ctKey)...)
	sct = binary.BigEndian.AppendUint64(sct, ts)
	sct = append(sct, 0, 0, 4, 3)                                 // no extensions; sha256, ecdsa
	sct = binary.BigEndian.AppendUint16(sct, uint16(len(sctSig))) // #nosec G115 -- an ECDSA signature is short
	sct = append(sct, sctSig...)
	list := binary.BigEndian.AppendUint16(nil, uint16(len(sct)+2)) // #nosec G115 -- the SCT contains one bounded P256 signature
	list = binary.BigEndian.AppendUint16(list, uint16(len(sct)))   // #nosec G115 -- the SCT contains one bounded P256 signature
	list = append(list, sct...)
	listDER, err := asn1.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	tmpl.ExtraExtensions = append(tmpl.ExtraExtensions, pkix.Extension{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 4, 2}, Value: listDER})
	return createCert(t, tmpl, f.ca, &key.PublicKey, f.caKey)
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func createCert(t *testing.T, tmpl, parent *x509.Certificate, pub *ecdsa.PublicKey, signer *ecdsa.PrivateKey) *x509.Certificate {
	t.Helper()
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func logID(t *testing.T, key *ecdsa.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	id := sha256.Sum256(der)
	return id[:]
}

func signDigest(t *testing.T, key *ecdsa.PrivateKey, msg []byte) []byte {
	t.Helper()
	d := sha256.Sum256(msg)
	sig, err := ecdsa.SignASN1(rand.Reader, key, d[:])
	if err != nil {
		t.Fatal(err)
	}
	return sig
}
