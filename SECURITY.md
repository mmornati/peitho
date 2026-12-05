# Security policy

Please report vulnerabilities privately through [GitHub security advisories](https://github.com/mmornati/peitho/security/advisories/new), not in public issues.

Note that a deck is trusted content: Markdown may contain raw HTML and scripts, as in any static site generator. Only build decks you trust.

## Review server

Without `--oidc-issuer`, `peitho serve` has no authentication: anyone who can reach it can publish decks, so keep it on `127.0.0.1` (it refuses other addresses unless you pass `--insecure-no-auth`). With sign-in on (see [docs/auth.md](docs/auth.md)), only allowed accounts get in and each deck is visible to the people it is shared with. A published deck runs its own scripts in reviewers' browsers: give the editor role only to people you trust. When it builds a published deck, the server only reads files from that deck's upload: image and theme paths that leave it are refused. `/d/{id}/raw` is served in a CSP sandbox.
