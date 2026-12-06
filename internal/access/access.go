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
}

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
	if u == nil || u.Admin {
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
	if d.Owner == "" {
		// Decks published before authentication was enabled have no
		// owner: everyone signed in may view them, admins manage them.
		best = Viewer
	}
	if r := ParseRole(d.Members[email]); r > best && r < Owner {
		best = r
	}
	// Link access is capped at commenter: an editor publishes HTML and
	// JavaScript that runs in the browser of every reader, so that role
	// goes to named people only.
	if r := min(ParseRole(d.LinkAccess), MaxLinkAccess); r > best {
		best = r
	}
	return best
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
