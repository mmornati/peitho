package access

import (
	"testing"
	"time"

	"github.com/mmornati/peitho/internal/store"
)

func TestRoleOf(t *testing.T) {
	d := &store.Deck{Owner: "Ann@Example.com", Members: map[string]string{"bob@example.com": "commenter", "eve@example.com": "owner"}}
	cases := []struct {
		u    *User
		want Role
	}{
		{nil, Owner},
		{&User{Email: "x@example.com", Admin: true}, None}, // admins manage decks without reading them
		{&User{Email: "x@example.com", Admin: true, AdminReadAll: true}, Owner},
		{&User{Email: "ann@example.com"}, Owner},
		{&User{Email: "BOB@example.com"}, Commenter},
		{&User{Email: "eve@example.com"}, None}, // a member can never be owner
		{&User{Email: "zed@example.com"}, None},
		{&User{}, None},
	}
	for _, c := range cases {
		if got := RoleOf(c.u, d); got != c.want {
			t.Errorf("RoleOf(%+v) = %s, want %s", c.u, got, c.want)
		}
	}
	d.LinkAccess = "viewer"
	if got := RoleOf(&User{Email: "zed@example.com"}, d); got != Viewer {
		t.Errorf("link access: got %s", got)
	}
	if got := RoleOf(&User{Email: "bob@example.com"}, d); got != Commenter {
		t.Errorf("member role should win over a lower link role: got %s", got)
	}
	// Link access never makes someone an editor, even on a deck stored with
	// "editor" before 1.1.
	d.LinkAccess = "editor"
	if got := RoleOf(&User{Email: "zed@example.com"}, d); got != Commenter {
		t.Errorf("link access editor: got %s, want commenter", got)
	}
	d.Members["ed@example.com"] = "editor"
	if got := RoleOf(&User{Email: "ed@example.com"}, d); got != Editor {
		t.Errorf("named editor: got %s", got)
	}
	legacy := &store.Deck{}
	if got := RoleOf(&User{Email: "zed@example.com"}, legacy); got != Viewer {
		t.Errorf("legacy deck: got %s", got)
	}
}

func TestEmergency(t *testing.T) {
	now := time.Now()
	d := &store.Deck{Owner: "ann@example.com", Emergency: []store.Grant{
		{Email: "Root@example.com", Until: now.Add(time.Hour)},
		{Email: "old@example.com", Until: now.Add(-time.Minute)},
	}}
	for _, c := range []struct {
		u    *User
		want Role
	}{
		{&User{Email: "root@example.com", Admin: true}, Owner},
		{&User{Email: "old@example.com", Admin: true}, None},   // ended
		{&User{Email: "root@example.com"}, None},               // no longer an admin
		{&User{Email: "other@example.com", Admin: true}, None}, // someone else's access
	} {
		if got := RoleOf(c.u, d); got != c.want {
			t.Errorf("RoleOf(%+v) = %s, want %s", c.u, got, c.want)
		}
	}
	if !CanManage(&User{Email: "x@example.com", Admin: true}, d) || !CanManage(&User{Email: "ann@example.com"}, d) || CanManage(&User{Email: "bob@example.com"}, d) {
		t.Error("CanManage")
	}
}

func TestConfidentialAndExpiry(t *testing.T) {
	d := &store.Deck{Owner: "ann@example.com", LinkAccess: "viewer", Confidential: true,
		Members:     map[string]string{"bob@example.com": "editor", "carl@example.com": "viewer"},
		MemberUntil: map[string]time.Time{"carl@example.com": time.Now().Add(-time.Hour), "bob@example.com": time.Now().Add(time.Hour)}}
	for email, want := range map[string]Role{"zed@example.com": None, "carl@example.com": None, "bob@example.com": Editor, "ann@example.com": Owner} {
		if got := RoleOf(&User{Email: email}, d); got != want {
			t.Errorf("%s: %s, want %s", email, got, want)
		}
	}
	d.Confidential = false
	if got := RoleOf(&User{Email: "carl@example.com"}, d); got != Viewer {
		t.Errorf("expired member keeps link access: %s", got)
	}
}

func TestParseRole(t *testing.T) {
	for _, r := range []Role{None, Viewer, Commenter, Editor, Owner} {
		if ParseRole(r.String()) != r {
			t.Errorf("round trip %s", r)
		}
	}
	if ParseRole("boss") != None || Role(42).String() != "none" {
		t.Error("unknown role")
	}
}
