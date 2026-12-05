package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mmornati/peitho/internal/review"
	"github.com/mmornati/peitho/internal/store"
)

const deckMD = "---\ntitle: Demo\n---\n<!-- id: intro -->\n# Hello\n\nOld text\n---\n<!-- id: next -->\n## Next\n\n![logo](./logo.svg)\n"

const logo = `<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"/>`

type env struct {
	t   *testing.T
	st  *store.Store
	cli *mcp.ClientSession
}

func setup(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := New(&review.Service{Store: st}, "http://peitho.test", "test", nil)
	ct, stt := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := srv.MCP().Connect(ctx, stt, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return &env{t: t, st: st, cli: cs}
}

// call invokes a tool and decodes its structured output into out.
func (e *env) call(name string, args map[string]any, out any) *mcp.CallToolResult {
	e.t.Helper()
	res, err := e.cli.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		e.t.Fatalf("%s: %v", name, err)
	}
	if out != nil && !res.IsError {
		b, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(b, out); err != nil {
			e.t.Fatalf("%s: decode: %v", name, err)
		}
	}
	return res
}

func errorText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func TestFullFixLoop(t *testing.T) {
	e := setup(t)

	tools, err := e.cli.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) < 10 {
		t.Fatalf("only %d tools", len(tools.Tools))
	}

	// An agent creates a deck.
	var pub publishOutput
	e.call("publish_deck", map[string]any{
		"markdown": deckMD,
		"files":    []map[string]any{{"path": "logo.svg", "content": base64.StdEncoding.EncodeToString([]byte(logo)), "encoding": "base64"}},
		"message":  "first draft",
	}, &pub)
	if pub.Deck != 1 || pub.Version != 1 || pub.URL != "http://peitho.test/d/1" {
		t.Fatalf("publish: %+v", pub)
	}

	// Reviewers comment and edit.
	if _, err := e.st.AddComment(1, store.Comment{Slide: "intro", SID: "intro.h1", Body: "More energetic title", Author: "Marco"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.AddComment(1, store.Comment{Slide: "gone", Body: "orphan"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.AddEdit(1, store.Edit{Slide: "intro", SID: "intro.p1", Before: "Old text", After: "New text", Author: "Marco"}); err != nil {
		t.Fatal(err)
	}

	var fb feedbackOutput
	e.call("get_feedback", map[string]any{"deck": 1}, &fb)
	if fb.OpenComments != 2 || fb.PendingEdits != 1 || len(fb.Slides) != 1 || fb.Slides[0].Slide != "intro" || len(fb.Unanchored) != 1 {
		t.Fatalf("feedback: %+v", fb)
	}
	if !strings.Contains(fb.Slides[0].Markdown, "Old text") {
		t.Fatalf("slide markdown missing: %q", fb.Slides[0].Markdown)
	}

	var deck getDeckOutput
	e.call("get_deck", map[string]any{"deck": 1}, &deck)
	if deck.Markdown != deckMD || len(deck.Files) != 2 || len(deck.Slides) != 2 {
		t.Fatalf("get_deck: %+v", deck)
	}
	var file sourceFileOutput
	e.call("get_source_file", map[string]any{"deck": 1, "path": "logo.svg"}, &file)
	if file.Encoding != "utf-8" || file.Content != logo {
		t.Fatalf("get_source_file: %+v", file)
	}

	// The agent fixes and republishes without resending the image.
	fixed := strings.Replace(strings.Replace(deckMD, "# Hello", "# Hello, world!", 1), "Old text", "New text", 1)
	e.call("publish_deck", map[string]any{"deck": 1, "markdown": fixed, "message": "apply review"}, &pub)
	if pub.Version != 2 {
		t.Fatalf("republish: %+v", pub)
	}

	var cr commentOutput
	e.call("resolve_comment", map[string]any{"deck": 1, "comment": 1, "reply": "Changed the title to 'Hello, world!'"}, &cr)
	if cr.Comment.Status != store.StatusResolved || cr.Comment.ResolvedVersion != 2 || len(cr.Comment.Replies) != 1 || !cr.Comment.Replies[0].Agent || cr.Comment.Replies[0].Author != AgentName {
		t.Fatalf("resolve: %+v", cr.Comment)
	}
	e.call("reply_comment", map[string]any{"deck": 1, "comment": 2, "body": "Which slide do you mean?"}, &cr)
	if len(cr.Comment.Replies) != 1 {
		t.Fatalf("reply: %+v", cr.Comment)
	}
	var er editOutput
	e.call("set_edit_status", map[string]any{"deck": 1, "edit": 1, "status": "applied"}, &er)
	if er.Edit.Status != store.EditApplied || er.Edit.AppliedVersion != 2 {
		t.Fatalf("edit: %+v", er.Edit)
	}

	e.call("get_feedback", map[string]any{"deck": 1}, &fb)
	if fb.OpenComments != 1 || fb.PendingEdits != 0 {
		t.Fatalf("feedback after fix: %+v", fb)
	}

	var ctxOut review.SlideContext
	e.call("get_slide", map[string]any{"deck": 1, "slide": "intro"}, &ctxOut)
	if ctxOut.Version != 2 || !strings.Contains(ctxOut.Markdown, "Hello, world!") || len(ctxOut.Comments) != 1 || len(ctxOut.Edits) != 1 {
		t.Fatalf("get_slide: %+v", ctxOut)
	}

	var df diffOutput
	e.call("get_diff", map[string]any{"deck": 1}, &df)
	if df.Diff == nil || df.Diff.From.Number != 1 || df.Diff.To.Number != 2 || df.Diff.SummaryText != "1 slide changed: intro" ||
		len(df.Diff.Comments) != 1 || len(df.Diff.Edits) != 1 || !strings.Contains(df.Unified, "+New text") || df.URL != "http://peitho.test/d/1/diff?from=1&to=2" {
		t.Fatalf("get_diff: %+v %+v", df, df.Diff)
	}
	if res := e.call("get_diff", map[string]any{"deck": 1, "from": 9}, nil); !res.IsError || !strings.Contains(errorText(res), "no version 9") {
		t.Fatalf("get_diff with a bad version: %+v", res)
	}

	var lc commentsOutput
	e.call("list_comments", map[string]any{"deck": 1, "status": "all"}, &lc)
	if len(lc.Comments) != 2 {
		t.Fatalf("list_comments all: %d", len(lc.Comments))
	}
	var le editsOutput
	e.call("list_edits", map[string]any{"deck": 1}, &le)
	if len(le.Edits) != 0 {
		t.Fatalf("list_edits pending: %d", len(le.Edits))
	}
	var ld listDecksOutput
	e.call("list_decks", map[string]any{}, &ld)
	if len(ld.Decks) != 1 || ld.Decks[0].Latest != 2 || ld.Decks[0].OpenComments != 1 {
		t.Fatalf("list_decks: %+v", ld)
	}
}

func TestToolErrors(t *testing.T) {
	e := setup(t)
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"get_feedback", map[string]any{"deck": 3}, "not found"},
		{"publish_deck", map[string]any{"markdown": ""}, "empty"},
		{"publish_deck", map[string]any{"markdown": "<!-- layout: nope -->\n# A\n"}, "lint"},
		{"publish_deck", map[string]any{"markdown": "# A", "files": []map[string]any{{"path": "../x", "content": "x"}}}, "unsafe"},
		{"set_edit_status", map[string]any{"deck": 1, "edit": 1, "status": "pending"}, "applied or rejected"},
	} {
		res := e.call(c.tool, c.args, nil)
		if !res.IsError || !strings.Contains(errorText(res), c.want) {
			t.Errorf("%s %v: want error containing %q, got %v %q", c.tool, c.args, c.want, res.IsError, errorText(res))
		}
	}
}

func TestFixDeckPrompt(t *testing.T) {
	e := setup(t)
	res, err := e.cli.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: "fix_deck", Arguments: map[string]string{"deck": "12"}})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Messages[0].Content.(*mcp.TextContent).Text
	if !strings.Contains(text, "deck 12") || !strings.Contains(text, "get_feedback") {
		t.Fatalf("prompt: %s", text)
	}
	if _, err := e.cli.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: "fix_deck", Arguments: map[string]string{"deck": "abc"}}); err == nil {
		t.Error("non-numeric deck accepted")
	}
}
