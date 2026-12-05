package access

import (
	"testing"

	"github.com/mmornati/peitho/internal/store"
)

func TestRoleOf(t *testing.T) {
	d := &store.Deck{Owner: "Ann@Example.com", Members: map[string]string{"bob@example.com": "commenter", "eve@example.com": "owner"}}
	cases := []struct {
		u    *User
		want Role
	}{
		{nil, Owner},
		{&User{Email: "x@example.com", Admin: true}, Owner},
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
	legacy := &store.Deck{}
	if got := RoleOf(&User{Email: "zed@example.com"}, legacy); got != Viewer {
		t.Errorf("legacy deck: got %s", got)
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
