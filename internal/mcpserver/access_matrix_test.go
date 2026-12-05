package mcpserver

import (
	"context"
	"strings"
	"testing"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/review"
	"github.com/mmornati/peitho/internal/store"
)

// TestToolAccessMatrix calls every tool on a deck as every kind of user:
// a deck the caller cannot see answers like a missing deck, a role that is
// too low is refused, and nothing changes in either case.
func TestToolAccessMatrix(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	current := &access.User{Email: "alice@example.com", Name: "Alice"}
	srv := New(&review.Service{Store: st}, "http://peitho.test", "test", func(*mcpauth.TokenInfo) *access.User { return current })
	ct, stt := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := srv.MCP().Connect(ctx, stt, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	e := &env{t: t, st: st, cli: cs}

	md := "---\ntitle: T\n---\n<!-- id: a -->\n# A\n"
	var pub publishOutput
	e.call("publish_deck", map[string]any{"markdown": md}, &pub)
	e.call("publish_deck", map[string]any{"deck": pub.Deck, "markdown": md + "\nmore\n"}, nil)
	id := pub.Deck
	if _, err := st.SetSharing(id, map[string]string{"vera@example.com": "viewer", "colin@example.com": "commenter", "edith@example.com": "editor"}, ""); err != nil {
		t.Fatal(err)
	}
	c, _ := st.AddComment(id, store.Comment{Version: 1, Slide: "a", Body: "fix", Author: "Vera"})
	ed, _ := st.AddEdit(id, store.Edit{Version: 1, Slide: "a", SID: "a.h1", Before: "A", After: "B", Author: "Vera"})

	users := []struct {
		email string
		role  access.Role
	}{
		{"bob@example.com", access.None},
		{"vera@example.com", access.Viewer},
		{"colin@example.com", access.Commenter},
		{"edith@example.com", access.Editor},
		{"alice@example.com", access.Owner},
	}
	tools := []struct {
		name string
		min  access.Role
		args func(deck int) map[string]any
	}{
		{"get_feedback", access.Viewer, func(d int) map[string]any { return map[string]any{"deck": d} }},
		{"get_diff", access.Viewer, func(d int) map[string]any { return map[string]any{"deck": d} }},
		{"get_deck", access.Viewer, func(d int) map[string]any { return map[string]any{"deck": d} }},
		{"get_source_file", access.Viewer, func(d int) map[string]any { return map[string]any{"deck": d, "path": "slides.md"} }},
		{"list_comments", access.Viewer, func(d int) map[string]any { return map[string]any{"deck": d} }},
		{"list_edits", access.Viewer, func(d int) map[string]any { return map[string]any{"deck": d} }},
		{"get_slide", access.Viewer, func(d int) map[string]any { return map[string]any{"deck": d, "slide": "a"} }},
		{"reply_comment", access.Commenter, func(d int) map[string]any { return map[string]any{"deck": d, "comment": c.ID, "body": "ok"} }},
		{"resolve_comment", access.Commenter, func(d int) map[string]any { return map[string]any{"deck": d, "comment": c.ID} }},
		{"set_edit_status", access.Editor, func(d int) map[string]any {
			return map[string]any{"deck": d, "edit": ed.ID, "status": "rejected"}
		}},
		{"publish_deck", access.Editor, func(d int) map[string]any { return map[string]any{"deck": d, "markdown": md} }},
	}
	for _, tool := range tools {
		for _, u := range users {
			current = &access.User{Email: u.email}
			before, _ := st.Deck(id)
			res := e.call(tool.name, tool.args(id), nil)
			switch {
			case u.role == access.None:
				missing := e.call(tool.name, tool.args(999), nil)
				if !res.IsError || text(res) != strings.ReplaceAll(text(missing), "999", "1") {
					t.Errorf("%s as a stranger: %q, missing deck: %q", tool.name, text(res), text(missing))
				}
			case u.role < tool.min:
				if !res.IsError || !strings.Contains(text(res), "this needs "+tool.min.String()) {
					t.Errorf("%s as %s: want refused, got %v %q", tool.name, u.role, res.IsError, text(res))
				}
			default:
				if res.IsError {
					t.Errorf("%s as %s: %q", tool.name, u.role, text(res))
				}
			}
			if res.IsError {
				if after, _ := st.Deck(id); after.Latest() != before.Latest() {
					t.Errorf("%s as %s published although refused", tool.name, u.role)
				}
			}
		}
	}
	// Nobody but the owner and the admins sees the deck in list_decks.
	current = &access.User{Email: "bob@example.com"}
	var list listDecksOutput
	e.call("list_decks", nil, &list)
	if len(list.Decks) != 0 {
		t.Fatalf("a stranger lists %v", list.Decks)
	}
	// Without a user (no token), every tool is refused.
	current = nil
	for _, tool := range tools {
		if res := e.call(tool.name, tool.args(id), nil); !res.IsError || !strings.Contains(text(res), "not signed in") {
			t.Errorf("%s without a user: %q", tool.name, text(res))
		}
	}
}
