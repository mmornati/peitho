# Security policy

## Supported versions

Security fixes go to the latest 1.x release. Upgrade within 1.x is safe: see [Stability](https://mmornati.github.io/peitho/docs/#stability).

## Reporting

Please report vulnerabilities privately through [GitHub security advisories](https://github.com/mmornati/peitho/security/advisories/new), not in public issues.

Note that a deck is trusted content: Markdown may contain raw HTML and scripts, as in any static site generator. Only build decks you trust.

## Review server

Without `--oidc-issuer` or `--saml-metadata`, `peitho serve` has no authentication: anyone who can reach it can publish decks, so keep it on `127.0.0.1` (it refuses other addresses unless you pass `--insecure-no-auth`). With sign-in on (see [docs/auth.md](docs/auth.md)), only allowed accounts get in and each deck is visible to the people it is shared with. A published deck runs its own scripts in reviewers' browsers, inside a sandboxed frame with an opaque origin and no network access (unless `--deck-network`): they cannot use the reader's session. Still give the editor role only to people you trust (it cannot be given to *everyone signed in*). With sign-in on a public address, the server requires `PEITHO_SESSION_KEY` and an allowed list of domains or emails. When it builds a published deck, the server only reads files from that deck's upload: image and theme paths that leave it are refused. `/d/{id}/raw` is served in a CSP sandbox. With `PEITHO_MASTER_KEY`, decks, comments and edits are encrypted at rest with one key per deck, deleted with the deck. Confidential decks are for named people only and are downloaded by their editors only. Admins manage decks without reading them, except through a one-hour emergency access that is logged and told to the owner. Browser sessions are kept on the server (12 hours by default) and an admin can revoke every session and token of a person. Every sign-in, deck opened, downloaded, published or shared, and every admin action goes to an audit log (`--audit-log`). Email digests are sent only over TLS (STARTTLS or SMTPS), except to an SMTP server on the loopback address; JSON webhook payloads are signed (HMAC, required with sign-in) so receivers can check where they come from. MCP clients can be given read-only or per-deck access, limited to a list of applications (`--mcp-clients`), and a reused refresh token revokes the whole sign-in of its client. Agents are told that text from reviewers is data, not instructions.

## Verifying a release

Release archives come with an SPDX SBOM each, and `checksums.txt` is signed with [Sigstore](https://www.sigstore.dev/) (keyless, by the release workflow of this repository):

```sh
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github.com/mmornati/peitho/.github/workflows/release.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt
```

Archives and the container image also have [build provenance](https://docs.github.com/actions/security-for-github-actions/using-artifact-attestations) attestations, and the image is signed with cosign:

```sh
gh attestation verify peitho_*_linux_amd64.tar.gz --repo mmornati/peitho
gh attestation verify oci://ghcr.io/mmornati/peitho:latest --repo mmornati/peitho
cosign verify ghcr.io/mmornati/peitho:latest \
  --certificate-identity-regexp '^https://github.com/mmornati/peitho/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The workflows pin every GitHub Action to a commit SHA (Dependabot keeps them up to date).
