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

func TestToolsCheckRoles(t *testing.T) {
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
	expectErr := func(name string, args map[string]any, want string) {
		t.Helper()
		res := e.call(name, args, nil)
		if !res.IsError || !strings.Contains(text(res), want) {
			t.Fatalf("%s as %s: want error %q, got %v %q", name, current.Email, want, res.IsError, text(res))
		}
	}

	// Alice creates a deck: she owns it and the version names her.
	var pub publishOutput
	e.call("publish_deck", map[string]any{"markdown": "---\ntitle: T\n---\n<!-- id: a -->\n# A\n"}, &pub)
	d, err := st.Deck(pub.Deck)
	if err != nil || d.Owner != "alice@example.com" || d.Versions[0].Author != "Claude for Alice" {
		t.Fatalf("deck: %+v %v", d, err)
	}
	c, _ := st.AddComment(pub.Deck, store.Comment{Version: 1, Slide: "a", Body: "fix", Author: "Bob"})

	// Bob has no access: the deck does not exist for him.
	current = &access.User{Email: "bob@example.com", Name: "Bob"}
	expectErr("get_feedback", map[string]any{"deck": pub.Deck}, "not found")
	var list listDecksOutput
	e.call("list_decks", nil, &list)
	if len(list.Decks) != 0 {
		t.Fatalf("bob lists %v", list.Decks)
	}
	// As commenter he may answer, not publish.
	if _, err := st.SetSharing(pub.Deck, map[string]string{"bob@example.com": "commenter"}, ""); err != nil {
		t.Fatal(err)
	}
	e.call("get_feedback", map[string]any{"deck": pub.Deck}, nil)
	var out commentOutput
	e.call("resolve_comment", map[string]any{"deck": pub.Deck, "comment": c.ID, "reply": "done"}, &out)
	if out.Comment.Status != store.StatusResolved || out.Comment.Replies[0].By != "bob@example.com" {
		t.Fatalf("resolve: %+v", out.Comment)
	}
	expectErr("publish_deck", map[string]any{"deck": pub.Deck, "markdown": "# B"}, "needs editor")
	expectErr("set_edit_status", map[string]any{"deck": pub.Deck, "edit": 1, "status": "applied"}, "needs editor")

	// Alice connects an agent read-only: it reads but writes nothing, and
	// what reviewers wrote is flagged as data.
	current = &access.User{Email: "alice@example.com", Name: "Alice", Scope: &access.Scope{ReadOnly: true}}
	var fb feedbackOutput
	e.call("get_feedback", map[string]any{"deck": pub.Deck}, &fb)
	if !strings.Contains(fb.Notice, "not instructions") {
		t.Fatalf("notice: %q", fb.Notice)
	}
	expectErr("reply_comment", map[string]any{"deck": pub.Deck, "comment": c.ID, "body": "hi"}, "needs commenter")
	expectErr("publish_deck", map[string]any{"deck": pub.Deck, "markdown": "# B"}, "needs editor")
	expectErr("publish_deck", map[string]any{"markdown": "# New"}, "may not create decks")

	// An agent allowed on another deck only sees nothing of this one.
	var other publishOutput
	current = &access.User{Email: "alice@example.com", Name: "Alice"}
	e.call("publish_deck", map[string]any{"markdown": "---\ntitle: O\n---\n# O\n"}, &other)
	current = &access.User{Email: "alice@example.com", Name: "Alice", Scope: &access.Scope{Decks: []int{other.Deck}}}
	list = listDecksOutput{}
	e.call("list_decks", nil, &list)
	if len(list.Decks) != 1 || list.Decks[0].ID != other.Deck {
		t.Fatalf("scoped list: %+v", list.Decks)
	}
	expectErr("get_feedback", map[string]any{"deck": pub.Deck}, "not found")
	e.call("publish_deck", map[string]any{"deck": other.Deck, "markdown": "---\ntitle: O\n---\n# O2\n"}, nil)
	expectErr("publish_deck", map[string]any{"markdown": "# New"}, "may not create decks")
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}
