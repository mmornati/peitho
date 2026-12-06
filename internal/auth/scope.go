package auth

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/mmornati/peitho/internal/access"
)

// OAuth scopes of MCP clients:
//
//	decks         read and write every deck the person can (the default, as in 1.0)
//	decks:read    read only: the person's role is capped at viewer
//	decks:write   read and write
//	deck:<id>     only this deck (can be repeated); no new decks
//
// Unknown scopes are ignored. A request without decks, decks:read or
// decks:write gets read and write, so that clients that send no scope keep
// working.
const (
	ScopeDecks = "decks"
	ScopeRead  = "decks:read"
	ScopeWrite = "decks:write"
	scopeDeck  = "deck:"
)

// maxScopedDecks bounds the deck:<id> scopes of one token.
const maxScopedDecks = 50

// parseScope turns a scope string into a limit; nil means no limit.
func parseScope(s string) *access.Scope {
	read, write := false, false
	var decks []int
	for _, f := range strings.Fields(s) {
		switch {
		case f == ScopeDecks || f == ScopeWrite:
			write = true
		case f == ScopeRead:
			read = true
		case strings.HasPrefix(f, scopeDeck):
			if id, err := strconv.Atoi(f[len(scopeDeck):]); err == nil && id >= 0 && !slices.Contains(decks, id) && len(decks) < maxScopedDecks {
				decks = append(decks, id)
			}
		}
	}
	sc := &access.Scope{ReadOnly: read && !write, Decks: decks}
	if !sc.ReadOnly && len(sc.Decks) == 0 {
		return nil
	}
	return sc
}

// scopeString is the canonical form of a limit.
func scopeString(sc *access.Scope) string {
	if sc == nil {
		return ScopeDecks
	}
	parts := []string{ScopeRead}
	if !sc.ReadOnly {
		parts = append(parts, ScopeWrite)
	}
	for _, id := range sc.Decks {
		parts = append(parts, scopeDeck+strconv.Itoa(id))
	}
	return strings.Join(parts, " ")
}

// narrowScope applies the choices made on the consent page to what the
// client asked for: the person can only take rights away.
func narrowScope(requested *access.Scope, form url.Values) *access.Scope {
	sc := &access.Scope{}
	if requested != nil {
		sc.ReadOnly = requested.ReadOnly
		sc.Decks = slices.Clone(requested.Decks)
	}
	if form.Get("access") == "read" {
		sc.ReadOnly = true
	}
	if chosen := parseScope(deckScopes(form.Get("decks"))); chosen != nil && len(chosen.Decks) > 0 {
		if len(sc.Decks) == 0 {
			sc.Decks = chosen.Decks
		} else {
			sc.Decks = slices.DeleteFunc(sc.Decks, func(id int) bool { return !slices.Contains(chosen.Decks, id) })
			if len(sc.Decks) == 0 {
				sc.Decks = []int{0} // nothing in common: no deck at all
			}
		}
	}
	if !sc.ReadOnly && len(sc.Decks) == 0 {
		return nil
	}
	return sc
}

// deckScopes turns "12, 14 15" (as typed on the consent page) into
// "deck:12 deck:14 deck:15".
func deckScopes(list string) string {
	var out []string
	for _, f := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		out = append(out, scopeDeck+strings.TrimPrefix(f, "#"))
	}
	return strings.Join(out, " ")
}

// deckList is the reverse of deckScopes, to fill the consent page.
func deckList(sc *access.Scope) string {
	if sc == nil {
		return ""
	}
	var out []string
	for _, id := range sc.Decks {
		out = append(out, strconv.Itoa(id))
	}
	return strings.Join(out, ", ")
}

// clientAllowed tells whether a redirect URI is one of the MCP clients
// allowed by --mcp-clients (every client when the list is empty).
func clientAllowed(allowed []string, redirect string) bool {
	if len(allowed) == 0 {
		return true
	}
	u, err := url.Parse(redirect)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, a := range allowed {
		a = strings.ToLower(strings.TrimSpace(a))
		switch {
		case a == "":
		case strings.HasSuffix(a, ":"):
			if u.Scheme+":" == a {
				return true
			}
		case a == "localhost":
			if u.Scheme == "http" && isLoopback(host) {
				return true
			}
		default:
			if u.Scheme == "https" && (host == a || strings.HasSuffix(host, "."+a)) {
				return true
			}
		}
	}
	return false
}

// redirectTarget names where a redirect URI leads, for the consent page.
func redirectTarget(redirect string) string {
	u, err := url.Parse(redirect)
	if err != nil {
		return redirect
	}
	switch {
	case u.Scheme == "https":
		return u.Host
	case u.Scheme == "http" && isLoopback(u.Hostname()):
		return "an application on this computer (" + u.Host + ")"
	default:
		return "the " + u.Scheme + ": application on this computer"
	}
}
