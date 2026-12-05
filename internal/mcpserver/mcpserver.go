// Package mcpserver exposes the review service to coding agents through the
// Model Context Protocol, so that "fix deck 12" is enough for an agent to
// read the feedback, change the source and publish a new version.
package mcpserver

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mmornati/peitho/internal/publish"
	"github.com/mmornati/peitho/internal/review"
	"github.com/mmornati/peitho/internal/store"
)

// AgentName is the default author of agent replies.
const AgentName = "Claude"

const instructions = `Peitho hosts slide decks written in Markdown and collects review feedback on them.
Typical task: "fix deck 12".
1. Call get_feedback with the deck id: it returns the open comments and the pending text edits, grouped by slide, with each slide's Markdown.
2. Change the deck source. If you are not in the deck's folder, call get_deck to get the Markdown (and get_source_file for other files).
   Element ids look like "<slide-id>.<kind><n>" (e.g. "intro.p2" = second paragraph of slide "intro").
   Apply text edits exactly unless they are clearly wrong. Never change existing slide ids.
3. Publish with publish_deck (or "peitho publish" from the deck folder).
4. For each comment you addressed, call resolve_comment with a short reply saying what you changed; for each edit, call set_edit_status (applied or rejected, with a note).
   Ask the reviewer with reply_comment when a comment is unclear instead of guessing.`

// Server wraps the MCP server.
type Server struct {
	svc     *review.Service
	baseURL string
	mcp     *mcp.Server
}

// New creates the MCP server. baseURL is used to build links to decks.
func New(svc *review.Service, baseURL, version string) *Server {
	s := &Server{svc: svc, baseURL: strings.TrimRight(baseURL, "/")}
	s.mcp = mcp.NewServer(&mcp.Implementation{Name: "peitho", Title: "Peitho slide review", Version: version}, &mcp.ServerOptions{Instructions: instructions})
	s.register()
	return s
}

// MCP returns the underlying server (useful for in-memory tests).
func (s *Server) MCP() *mcp.Server { return s.mcp }

// Handler returns a Streamable HTTP handler. Localhost protection is relaxed
// only when the server listens on a public address.
func (s *Server) Handler(public bool) http.Handler {
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s.mcp }, &mcp.StreamableHTTPOptions{
		DisableLocalhostProtection: public,
	})
}

func (s *Server) deckURL(id int) string { return fmt.Sprintf("%s/d/%d", s.baseURL, id) }

// ---- inputs and outputs

type deckInput struct {
	Deck int `json:"deck" jsonschema:"deck id, as shown in the review server (e.g. 12)"`
}

type deckSummary struct {
	ID           int    `json:"id"`
	Title        string `json:"title"`
	Theme        string `json:"theme"`
	Latest       int    `json:"latestVersion"`
	OpenComments int    `json:"openComments"`
	PendingEdits int    `json:"pendingEdits"`
	URL          string `json:"url"`
}

type listDecksOutput struct {
	Decks []deckSummary `json:"decks"`
}

type slideInfo struct {
	ID     string `json:"id"`
	Index  int    `json:"index"`
	Layout string `json:"layout"`
	Line   int    `json:"line"`
}

type getDeckInput struct {
	Deck    int `json:"deck" jsonschema:"deck id"`
	Version int `json:"version,omitempty" jsonschema:"version number, 0 or omitted for the latest"`
}

type getDeckOutput struct {
	ID       int             `json:"id"`
	Title    string          `json:"title"`
	Theme    string          `json:"theme"`
	Version  int             `json:"version"`
	Latest   int             `json:"latestVersion"`
	Entry    string          `json:"entry"`
	Markdown string          `json:"markdown"`
	Files    []string        `json:"files"`
	Slides   []slideInfo     `json:"slides"`
	Versions []store.Version `json:"versions"`
	URL      string          `json:"url"`
}

type sourceFileInput struct {
	Deck    int    `json:"deck" jsonschema:"deck id"`
	Path    string `json:"path" jsonschema:"file path inside the deck source, as listed by get_deck"`
	Version int    `json:"version,omitempty" jsonschema:"version number, 0 or omitted for the latest"`
}

type sourceFileOutput struct {
	Path     string `json:"path"`
	Encoding string `json:"encoding" jsonschema:"utf-8 or base64"`
	Content  string `json:"content"`
}

type listInput struct {
	Deck   int    `json:"deck" jsonschema:"deck id"`
	Status string `json:"status,omitempty" jsonschema:"comments: open (default), resolved or all; edits: pending (default), applied, rejected or all"`
}

type commentsOutput struct {
	Comments []store.Comment `json:"comments"`
}

type editsOutput struct {
	Edits []store.Edit `json:"edits"`
}

type slideInput struct {
	Deck  int    `json:"deck" jsonschema:"deck id"`
	Slide string `json:"slide" jsonschema:"slide id"`
}

type feedbackSlide struct {
	Slide    string          `json:"slide"`
	Index    int             `json:"index"`
	Line     int             `json:"line"`
	Markdown string          `json:"markdown"`
	Comments []store.Comment `json:"comments"`
	Edits    []store.Edit    `json:"edits"`
}

type feedbackOutput struct {
	Deck         int             `json:"deck"`
	Title        string          `json:"title"`
	Version      int             `json:"latestVersion"`
	Entry        string          `json:"entry"`
	URL          string          `json:"url"`
	OpenComments int             `json:"openComments"`
	PendingEdits int             `json:"pendingEdits"`
	Slides       []feedbackSlide `json:"slides"`
	Unanchored   []store.Comment `json:"unanchoredComments,omitempty" jsonschema:"open comments whose slide no longer exists"`
	Next         string          `json:"next"`
}

type replyInput struct {
	Deck    int    `json:"deck" jsonschema:"deck id"`
	Comment int    `json:"comment" jsonschema:"comment id"`
	Body    string `json:"body" jsonschema:"reply text"`
	Author  string `json:"author,omitempty" jsonschema:"name shown on the reply, defaults to Claude"`
}

type resolveInput struct {
	Deck    int    `json:"deck" jsonschema:"deck id"`
	Comment int    `json:"comment" jsonschema:"comment id"`
	Reply   string `json:"reply,omitempty" jsonschema:"optional short reply explaining the change"`
	Author  string `json:"author,omitempty" jsonschema:"name shown on the reply, defaults to Claude"`
}

type commentOutput struct {
	Comment *store.Comment `json:"comment"`
}

type editStatusInput struct {
	Deck   int    `json:"deck" jsonschema:"deck id"`
	Edit   int    `json:"edit" jsonschema:"edit id"`
	Status string `json:"status" jsonschema:"applied or rejected"`
	Note   string `json:"note,omitempty" jsonschema:"why, especially when rejecting"`
}

type editOutput struct {
	Edit *store.Edit `json:"edit"`
}

type fileInput struct {
	Path     string `json:"path" jsonschema:"relative path, e.g. assets/chart.png"`
	Content  string `json:"content" jsonschema:"file content"`
	Encoding string `json:"encoding,omitempty" jsonschema:"utf-8 (default) or base64"`
}

type publishInput struct {
	Deck     int         `json:"deck,omitempty" jsonschema:"deck id to publish a new version of; omit or 0 to create a new deck"`
	Markdown string      `json:"markdown" jsonschema:"the complete Markdown source of the deck"`
	Entry    string      `json:"entry,omitempty" jsonschema:"file name of the Markdown source; defaults to the deck's current entry or slides.md"`
	Files    []fileInput `json:"files,omitempty" jsonschema:"other files to add or replace (images...); files of the previous version are kept"`
	Message  string      `json:"message,omitempty" jsonschema:"short description of the changes"`
	Author   string      `json:"author,omitempty" jsonschema:"defaults to Claude"`
}

type publishOutput struct {
	Deck     int      `json:"deck"`
	Version  int      `json:"version"`
	URL      string   `json:"url"`
	Warnings []string `json:"warnings,omitempty"`
}

// ---- tools

func (s *Server) register() {
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true}

	mcp.AddTool(s.mcp, &mcp.Tool{Name: "list_decks", Description: "List the published decks with their open comments and pending edits.", Annotations: ro},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, listDecksOutput, error) {
			decks, err := s.svc.Store.Decks()
			if err != nil {
				return nil, listDecksOutput{}, err
			}
			out := listDecksOutput{Decks: []deckSummary{}}
			for _, d := range decks {
				c, _ := s.svc.Store.Comments(d.ID, store.StatusOpen)
				e, _ := s.svc.Store.Edits(d.ID, store.EditPending)
				out.Decks = append(out.Decks, deckSummary{d.ID, d.Title, d.Theme, d.Latest(), len(c), len(e), s.deckURL(d.ID)})
			}
			return nil, out, nil
		})

	mcp.AddTool(s.mcp, &mcp.Tool{Name: "get_feedback", Description: "Start here to fix a deck: open comments and pending reviewer text edits, grouped by slide, with each slide's Markdown source.", Annotations: ro},
		func(_ context.Context, _ *mcp.CallToolRequest, in deckInput) (*mcp.CallToolResult, feedbackOutput, error) {
			out, err := s.feedback(in.Deck)
			return nil, out, err
		})

	mcp.AddTool(s.mcp, &mcp.Tool{Name: "get_deck", Description: "Get a deck's metadata, its full Markdown source, the list of source files and its slides.", Annotations: ro},
		func(_ context.Context, _ *mcp.CallToolRequest, in getDeckInput) (*mcp.CallToolResult, getDeckOutput, error) {
			d, files, parsed, n, err := s.svc.Source(in.Deck, in.Version)
			if err != nil {
				return nil, getDeckOutput{}, err
			}
			out := getDeckOutput{ID: d.ID, Title: d.Title, Theme: d.Theme, Version: n, Latest: d.Latest(), Entry: d.Entry,
				Markdown: string(files[d.Entry]), Files: publish.Names(files), Versions: d.Versions, URL: s.deckURL(d.ID)}
			for _, sl := range parsed.Slides {
				out.Slides = append(out.Slides, slideInfo{sl.ID, sl.Index, sl.Layout, sl.Line})
			}
			return nil, out, nil
		})

	mcp.AddTool(s.mcp, &mcp.Tool{Name: "get_source_file", Description: "Get one file of a deck's source (an image, a second Markdown file...). Binary files are base64-encoded.", Annotations: ro},
		func(_ context.Context, _ *mcp.CallToolRequest, in sourceFileInput) (*mcp.CallToolResult, sourceFileOutput, error) {
			files, _, err := s.svc.Store.SourceFiles(in.Deck, in.Version)
			if err != nil {
				return nil, sourceFileOutput{}, err
			}
			p, err := store.CleanPath(in.Path)
			if err != nil {
				return nil, sourceFileOutput{}, err
			}
			b, ok := files[p]
			if !ok {
				return nil, sourceFileOutput{}, fmt.Errorf("file %q not found (files: %s)", in.Path, strings.Join(publish.Names(files), ", "))
			}
			if utf8.Valid(b) {
				return nil, sourceFileOutput{p, "utf-8", string(b)}, nil
			}
			return nil, sourceFileOutput{p, "base64", base64.StdEncoding.EncodeToString(b)}, nil
		})

	mcp.AddTool(s.mcp, &mcp.Tool{Name: "list_comments", Description: "List the review comments of a deck.", Annotations: ro},
		func(_ context.Context, _ *mcp.CallToolRequest, in listInput) (*mcp.CallToolResult, commentsOutput, error) {
			status := in.Status
			switch status {
			case "":
				status = store.StatusOpen
			case "all":
				status = ""
			}
			c, err := s.svc.Store.Comments(in.Deck, status)
			return nil, commentsOutput{c}, err
		})

	mcp.AddTool(s.mcp, &mcp.Tool{Name: "list_edits", Description: "List the text edits reviewers made directly on the rendered deck.", Annotations: ro},
		func(_ context.Context, _ *mcp.CallToolRequest, in listInput) (*mcp.CallToolResult, editsOutput, error) {
			status := in.Status
			switch status {
			case "":
				status = store.EditPending
			case "all":
				status = ""
			}
			e, err := s.svc.Store.Edits(in.Deck, status)
			return nil, editsOutput{e}, err
		})

	mcp.AddTool(s.mcp, &mcp.Tool{Name: "get_slide", Description: "Get one slide's Markdown, notes, comments and edits.", Annotations: ro},
		func(_ context.Context, _ *mcp.CallToolRequest, in slideInput) (*mcp.CallToolResult, *review.SlideContext, error) {
			ctx, err := s.svc.Slide(in.Deck, in.Slide)
			return nil, ctx, err
		})

	mcp.AddTool(s.mcp, &mcp.Tool{Name: "reply_comment", Description: "Reply on a comment thread, e.g. to ask the reviewer a question."},
		func(_ context.Context, _ *mcp.CallToolRequest, in replyInput) (*mcp.CallToolResult, commentOutput, error) {
			c, err := s.svc.Store.Reply(in.Deck, in.Comment, store.Reply{Author: orAgent(in.Author), Body: in.Body, Agent: true})
			return nil, commentOutput{c}, err
		})

	mcp.AddTool(s.mcp, &mcp.Tool{Name: "resolve_comment", Description: "Mark a comment as resolved by the latest version, with an optional reply saying what changed."},
		func(_ context.Context, _ *mcp.CallToolRequest, in resolveInput) (*mcp.CallToolResult, commentOutput, error) {
			if strings.TrimSpace(in.Reply) != "" {
				if _, err := s.svc.Store.Reply(in.Deck, in.Comment, store.Reply{Author: orAgent(in.Author), Body: in.Reply, Agent: true}); err != nil {
					return nil, commentOutput{}, err
				}
			}
			c, err := s.svc.Store.SetCommentStatus(in.Deck, in.Comment, store.StatusResolved, orAgent(in.Author))
			return nil, commentOutput{c}, err
		})

	mcp.AddTool(s.mcp, &mcp.Tool{Name: "set_edit_status", Description: "Mark a reviewer's text edit as applied (in the latest version) or rejected."},
		func(_ context.Context, _ *mcp.CallToolRequest, in editStatusInput) (*mcp.CallToolResult, editOutput, error) {
			if in.Status != store.EditApplied && in.Status != store.EditRejected {
				return nil, editOutput{}, errors.New("status must be applied or rejected")
			}
			e, err := s.svc.Store.SetEditStatus(in.Deck, in.Edit, in.Status, in.Note)
			return nil, editOutput{e}, err
		})

	mcp.AddTool(s.mcp, &mcp.Tool{Name: "publish_deck", Description: "Build and publish a new version of a deck (or a new deck) from its Markdown source. Files of the previous version are kept unless replaced. Fails on lint errors."},
		func(_ context.Context, _ *mcp.CallToolRequest, in publishInput) (*mcp.CallToolResult, publishOutput, error) {
			out, err := s.publish(in)
			return nil, out, err
		})

	s.mcp.AddPrompt(&mcp.Prompt{
		Name:        "fix_deck",
		Title:       "Fix a deck from its review feedback",
		Description: "Read the open comments and edits of a deck, fix the source, publish and answer the reviewers.",
		Arguments:   []*mcp.PromptArgument{{Name: "deck", Description: "deck id", Required: true}},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		id := strings.TrimSpace(req.Params.Arguments["deck"])
		if _, err := strconv.Atoi(id); err != nil {
			return nil, fmt.Errorf("deck must be a number, got %q", id)
		}
		text := "Fix Peitho deck " + id + " from its review feedback.\n\n" + instructions +
			"\n\nIf the current folder contains the deck source (a .peitho.json file pointing to deck " + id + "), edit the files here and publish with `peitho publish`; otherwise use get_deck and publish_deck."
		return &mcp.GetPromptResult{
			Description: "Fix deck " + id,
			Messages:    []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: text}}},
		}, nil
	})
}

func (s *Server) feedback(deckID int) (feedbackOutput, error) {
	d, _, parsed, n, err := s.svc.Source(deckID, 0)
	if err != nil {
		return feedbackOutput{}, err
	}
	comments, err := s.svc.Store.Comments(deckID, store.StatusOpen)
	if err != nil {
		return feedbackOutput{}, err
	}
	edits, err := s.svc.Store.Edits(deckID, store.EditPending)
	if err != nil {
		return feedbackOutput{}, err
	}
	out := feedbackOutput{Deck: d.ID, Title: d.Title, Version: n, Entry: d.Entry, URL: s.deckURL(d.ID),
		OpenComments: len(comments), PendingEdits: len(edits), Slides: []feedbackSlide{}}
	bySlide := map[string]*feedbackSlide{}
	for _, sl := range parsed.Slides {
		bySlide[sl.ID] = &feedbackSlide{Slide: sl.ID, Index: sl.Index, Line: sl.Line, Markdown: sl.Body, Comments: []store.Comment{}, Edits: []store.Edit{}}
	}
	for _, c := range comments {
		if fs, ok := bySlide[c.Slide]; ok {
			fs.Comments = append(fs.Comments, c)
		} else {
			out.Unanchored = append(out.Unanchored, c)
		}
	}
	for _, e := range edits {
		if fs, ok := bySlide[e.Slide]; ok {
			fs.Edits = append(fs.Edits, e)
		}
	}
	for _, fs := range bySlide {
		if len(fs.Comments)+len(fs.Edits) > 0 {
			out.Slides = append(out.Slides, *fs)
		}
	}
	sort.Slice(out.Slides, func(i, j int) bool { return out.Slides[i].Index < out.Slides[j].Index })
	if out.OpenComments+out.PendingEdits == 0 {
		out.Next = "Nothing to do: no open comments and no pending edits."
	} else {
		out.Next = "Change the source, publish (publish_deck or `peitho publish`), then resolve_comment each addressed comment and set_edit_status each edit."
	}
	return out, nil
}

func (s *Server) publish(in publishInput) (publishOutput, error) {
	if strings.TrimSpace(in.Markdown) == "" {
		return publishOutput{}, errors.New("markdown is empty")
	}
	files := map[string][]byte{}
	entry := in.Entry
	if in.Deck != 0 {
		d, err := s.svc.Store.Deck(in.Deck)
		if err != nil {
			return publishOutput{}, err
		}
		prev, _, err := s.svc.Store.SourceFiles(in.Deck, 0)
		if err != nil {
			return publishOutput{}, err
		}
		files = prev
		if entry == "" {
			entry = d.Entry
		}
	}
	if entry == "" {
		entry = "slides.md"
	}
	for _, f := range in.Files {
		p, err := store.CleanPath(f.Path)
		if err != nil {
			return publishOutput{}, err
		}
		switch f.Encoding {
		case "", "utf-8", "utf8", "text":
			files[p] = []byte(f.Content)
		case "base64":
			b, err := base64.StdEncoding.DecodeString(f.Content)
			if err != nil {
				return publishOutput{}, fmt.Errorf("%s: invalid base64: %w", f.Path, err)
			}
			files[p] = b
		default:
			return publishOutput{}, fmt.Errorf("%s: unknown encoding %q", f.Path, f.Encoding)
		}
	}
	files[entry] = []byte(in.Markdown)
	res, err := s.svc.Publish(review.PublishRequest{DeckID: in.Deck, Files: files, Entry: entry, Author: orAgent(in.Author), Message: in.Message})
	if err != nil {
		return publishOutput{}, err
	}
	return publishOutput{Deck: res.Deck.ID, Version: res.Version, URL: s.deckURL(res.Deck.ID), Warnings: res.Warnings}, nil
}

func orAgent(s string) string {
	if strings.TrimSpace(s) == "" {
		return AgentName
	}
	return s
}
