# Manifest-signature fixtures

## Older encoding

`manifest.json` and its original signature, certificate and bundle are from the
c1i v0.7.0 release. `trusted_root.json` is its stored public Sigstore trust-root
snapshot. The positive verifier test reads only the manifest and bundle; the
detached fixtures remain for certificate and tampering tests.

## Real GitHub Actions new encoding

The `github-actions-checksums.*` files are the exact checksums file and its
keyless signature bundle downloaded from this release directory:

https://dist.conductorone.com/releases/ConductorOne/baton-github-test/v0.0.1-test.wave1.gw3.1/

- Artifact: `baton-github-test_0.0.1-test.wave1.gw3.1_checksums.txt`.
- Bundle: the artifact name followed by `.sigstore.json`.
- Signer: cosign v2.6.6, with the new-bundle-format flag.
- Run: https://github.com/ConductorOne/baton-github-test/actions/runs/48553120303
  (the signature was published; the overall release run later failed).
- Workflow commit: `e76c0052891e9ba2c06d5c2256c2706b3ffb1440`.
- Bundle media type: `application/vnd.dev.sigstore.bundle.v0.3+json`.
- Log-entry kind: `hashedrekord` `0.0.1`, with inclusion proof and signed entry
  timestamp. Its integrated time is its only proof of signing time; there is no
  timestamp-authority timestamp.
- `github-actions-trusted_root.json`: public Sigstore root target fetched on
  2026-12-10, from consistent snapshot 166, targets metadata version 14, target
  SHA-256 `6494e21ea73fa7ee769f85f57d5a3e6a08725eae1e38c755fc3517c9e6bc0b66`.

The fixture verifies under its own expected repository, tag and workflow. It is
also rejected under c1i's production identity. It is real new-encoding evidence,
not the older fixture re-encoded. The separate fixture below proves cosign v3.

## Real cosign v3, keyless in GitHub Actions

`cosign-v3-manifest.json` and `cosign-v3-manifest.sigstore.json` are the exact
bytes uploaded by this signing-only run:

https://github.com/ConductorOne/baton-github-test/actions/runs/48572718525

- Signer: cosign v3.1.6, commit `252f10a80ba871152a12e5ee324ad1e02c85d079`,
  built with Go 1.27.3 for linux/amd64.
- Workflow source commit: `0e5efc158714d223c4d603f9e530d775766c5921`.
- Source ref: `refs/heads/steve.gontzes/cli1-cosign-v3-fixture`.
- Media type: `application/vnd.dev.sigstore.bundle.v0.3+json`.
- Log-entry kind: `hashedrekord` `0.0.1`, with inclusion proof, signed checkpoint
  and signed entry timestamp.
- Proofs of time: authenticated integrated time **and** one RFC 3161 timestamp.
- Trust root: the same `github-actions-trusted_root.json` snapshot above.

The isolated push-triggered workflow installed cosign with a pinned installer
that verifies its download. It had only `contents: read` and `id-token: write`,
and uploaded a test artifact: no release, registry publish or tag operation.
The temporary workflow was removed after retention; its source commit remains.
The first attempt used an older installer that expected detached cosign release
signatures and failed before signing; the successful run used the bundle-aware
installer.

The verifier accepts the fixture with its explicit test identity and rejects it
with the production identity. A derivative test removes the signed entry
timestamp and supplies an out-of-validity **unsigned** integrated time: the
unchanged inclusion proof and real RFC 3161 timestamp still verify. This proves
timestamp-authority time independently, but is not a real Rekor v2 fixture.

## Synthetic proof-of-time cases

`internal/testsigstore` generates disposable CA, CT-log, Rekor and timestamp-
authority keys. It signs both encodings, inclusion proofs and checkpoints, signed
entry timestamps, and RFC 3161 timestamps. The certificate-time tests vary only
the cryptographically authenticated signing times, including mixed valid and
out-of-validity times. These are fixture proofs, not evidence of the current
public signing configuration. No real timestamp-only Rekor v2 bundle has been
retained here.
