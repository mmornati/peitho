# Security policy

Please report vulnerabilities privately through [GitHub security advisories](https://github.com/mmornati/peitho/security/advisories/new), not in public issues.

Note that a deck is trusted content: Markdown may contain raw HTML and scripts, as in any static site generator. Only build decks you trust.

## Review server

`peitho serve` has no authentication yet (planned for v0.3). Anyone who can reach it can publish decks, and a published deck runs its own scripts in reviewers' browsers. Keep it on `127.0.0.1` or a trusted network, and only let people you trust publish. When it builds a published deck, the server only reads files from that deck's upload: image and theme paths that leave it are refused. `/d/{id}/raw` is served in a CSP sandbox.
