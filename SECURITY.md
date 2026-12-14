# Security Policy

## Supported versions

Security fixes land on the current release line, which runs Paper 26.3 on Java 25. Older release lines, including the Java 21 / Minecraft 1.21 release, are not updated.

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub:

[Open a security advisory](https://github.com/KevinTCoughlin/mc-dad-server/security/advisories/new)

Do not open a public issue for a security report.

Include the version (`mc-dad-server --version`), the operating system, and steps to reproduce. We will acknowledge the report and work on a fix. A public advisory follows once a release is available.

## Verifying a download

Release binaries and the container image carry a signed SLSA build provenance
attestation ([GitHub artifact attestations](https://docs.github.com/en/actions/security-for-github-actions/using-artifact-attestations/using-artifact-attestations-to-establish-provenance-for-builds),
backed by Sigstore). It shows that the file was built by this repository's
workflows from a given commit. `checksums.txt` only shows that a download is
intact. Releases up to v0.5.6 have no attestations.

With the [GitHub CLI](https://cli.github.com/):

```bash
# A release binary (any of the mc-dad-server-* assets)
gh attestation verify mc-dad-server --repo KevinTCoughlin/mc-dad-server

# Also require the release workflow and a specific tag
gh attestation verify mc-dad-server --repo KevinTCoughlin/mc-dad-server \
  --signer-workflow KevinTCoughlin/mc-dad-server/.github/workflows/release.yml \
  --source-ref refs/tags/v0.5.7

# The container image (a release version, or latest)
gh attestation verify oci://ghcr.io/kevintcoughlin/mc-dad-server:latest \
  --repo KevinTCoughlin/mc-dad-server
```

Each release and the nightly build also attach `provenance.sigstore.json`, the
same attestation as a file, for checking without GitHub's attestation API:

```bash
gh attestation verify mc-dad-server --repo KevinTCoughlin/mc-dad-server \
  --bundle provenance.sigstore.json
```
