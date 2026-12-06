// Package access defines users and the roles they hold on a deck.
//
// Roles are ordered: viewer < commenter < editor < owner. A deck has one
// owner, named members with a role each, and an optional link access: the
// role every signed-in user gets (sign-in is already restricted to the
// allowed domains or emails of the server).
package access

import (
	"context"
	"strings"
	"time"

	"github.com/mmornati/peitho/internal/store"
)

// MaxLinkAccess is the highest role that link access ("everyone signed
// in") can give.
const MaxLinkAccess = Commenter

// Role is what a user may do on a deck.
type Role int

// Roles, from least to most powerful.
const (
	None Role = iota
	Viewer
	Commenter
	Editor
	Owner
)

var names = []string{"none", "viewer", "commenter", "editor", "owner"}

func (r Role) String() string {
	if r < None || r > Owner {
		return "none"
	}
	return names[r]
}

// ParseRole parses a role name. Unknown names give None.
func ParseRole(s string) Role {
	s = strings.ToLower(strings.TrimSpace(s))
	for i, n := range names {
		if n == s {
			return Role(i)
		}
	}
	return None
}

// User is a signed-in person.
type User struct {
	Email string `json:"email"`
	Name  string `json:"name"`
	Admin bool   `json:"admin,omitempty"`
	// AdminReadAll lets an admin read every deck (--admins-read-all).
	// Otherwise admins manage decks without seeing their content, unless
	// they open an emergency access, which is logged.
	AdminReadAll bool `json:"-"`
	// Via is how the request came: browser, cli or mcp (for the audit log).
	Via string `json:"-"`
	// Scope limits what a token may do, whatever the person's roles: nil
	// for a browser session or a CLI token.
	Scope *Scope `json:"-"`
}

// Scope is what an OAuth token was granted (MCP clients): read only,
// and/or some decks only.
type Scope struct {
	ReadOnly bool  // decks:read without decks:write: at most viewer
	Decks    []int // deck:<id> scopes; empty means every deck
}

// Allows tells whether the scope lets the token touch deck id.
func (s *Scope) Allows(id int) bool {
	if s == nil || len(s.Decks) == 0 {
		return true
	}
	for _, d := range s.Decks {
		if d == id {
			return true
		}
	}
	return false
}

// CanCreate tells whether the scope lets the token create new decks.
func (s *Scope) CanCreate() bool { return s == nil || !s.ReadOnly && len(s.Decks) == 0 }

// Display is the name shown on comments and versions.
func (u *User) Display() string {
	if u == nil {
		return ""
	}
	if strings.TrimSpace(u.Name) != "" {
		return u.Name
	}
	return u.Email
}

// NormalizeEmail lowercases and trims an email address.
func NormalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// RoleOf returns the role of u on d. A nil user means authentication is
// disabled (local, single-user server): everything is allowed.
func RoleOf(u *User, d *store.Deck) Role {
	r := roleOf(u, d)
	if u != nil && u.Scope != nil {
		if !u.Scope.Allows(d.ID) {
			return None
		}
		if u.Scope.ReadOnly {
			r = min(r, Viewer)
		}
	}
	return r
}

func roleOf(u *User, d *store.Deck) Role {
	if u == nil || u.Admin && (u.AdminReadAll || HasEmergency(u, d, time.Now())) {
		return Owner
	}
	email := NormalizeEmail(u.Email)
	if email == "" {
		return None
	}
	if d.Owner != "" && NormalizeEmail(d.Owner) == email {
		return Owner
	}
	best := None
	if d.Owner == "" && !d.Confidential {
		// Decks published before authentication was enabled have no
		// owner: everyone signed in may view them, admins manage them.
		best = Viewer
	}
	if r := ParseRole(d.Members[email]); r > best && r < Owner && !MemberExpired(d, email, time.Now()) {
		best = r
	}
	if d.Confidential {
		// Confidential decks are for named people only.
		return best
	}
	// Link access is capped at commenter: an editor publishes HTML and
	// JavaScript that runs in the browser of every reader, so that role
	// goes to named people only.
	if r := min(ParseRole(d.LinkAccess), MaxLinkAccess); r > best {
		best = r
	}
	return best
}

// MemberExpired tells whether the access of a member has ended.
func MemberExpired(d *store.Deck, email string, now time.Time) bool {
	until, ok := d.MemberUntil[NormalizeEmail(email)]
	return ok && !now.Before(until)
}

// HasEmergency tells whether the admin u holds an emergency access to d
// at time now.
func HasEmergency(u *User, d *store.Deck, now time.Time) bool {
	if u == nil || !u.Admin {
		return false
	}
	email := NormalizeEmail(u.Email)
	for _, g := range d.Emergency {
		if NormalizeEmail(g.Email) == email && now.Before(g.Until) {
			return true
		}
	}
	return false
}

// CanManage tells whether u may manage d without reading it: move its
// ownership, open an emergency access, see its activity. That is its owner
// and the admins.
func CanManage(u *User, d *store.Deck) bool {
	if u != nil && u.Scope != nil {
		return false // tokens with a limited scope never manage decks
	}
	return u == nil || u.Admin || RoleOf(u, d) == Owner
}

type ctxKey struct{}

// WithUser returns a context carrying u.
func WithUser(ctx context.Context, u *User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

// FromContext returns the user stored in ctx, or nil.
func FromContext(ctx context.Context) *User {
	u, _ := ctx.Value(ctxKey{}).(*User)
	return u
}
