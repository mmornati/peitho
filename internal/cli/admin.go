package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const adminUsage = `Usage:
  peitho admin decks                      List every deck (title, owner, members), without content
  peitho admin owner <deck-id> <email>    Give a deck to someone else (its owner left...)
  peitho admin emergency <deck-id> --reason TEXT
                                          Read a deck for one hour; logged and told to its owner
  peitho admin sessions <email>           List the browser sessions and tokens of a person
  peitho admin revoke <email>             End every session and revoke every token of a person
  peitho admin unlink <email>             Forget the account bound to an email (it changed at the identity provider)
  peitho activity <deck-id>               Who opened, downloaded, published or shared a deck (its owner and admins)

Flags: --server URL (default $PEITHO_SERVER), --json`

func cmdAdmin(args []string, stdout io.Writer) error {
	fs := newFlags("admin")
	srvFlag := fs.String("server", "", "review server URL")
	reason := fs.String("reason", "", "why an emergency access is needed (logged, sent to the deck's owner)")
	asJSON := fs.Bool("json", false, "print the server's JSON answer")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error() + "\n" + adminUsage)
	}
	if len(pos) == 0 {
		return usageError(adminUsage)
	}
	base := serverURL(*srvFlag, "")
	need := func(n int) error {
		if len(pos) != n+1 {
			return usageError(adminUsage)
		}
		return nil
	}
	deckArg := func() (int, error) {
		id, err := strconv.Atoi(pos[1])
		if err != nil || id < 1 {
			return 0, usageError("deck id must be a positive number")
		}
		return id, nil
	}
	user := func() string { return url.PathEscape(strings.TrimSpace(pos[1])) }
	var method, path string
	var body any
	switch pos[0] {
	case "decks":
		if err := need(0); err != nil {
			return err
		}
		method, path = http.MethodGet, "/api/admin/decks"
	case "owner":
		if err := need(2); err != nil {
			return err
		}
		id, err := deckArg()
		if err != nil {
			return err
		}
		method, path, body = http.MethodPut, fmt.Sprintf("/api/admin/decks/%d/owner", id), map[string]string{"owner": pos[2]}
	case "emergency":
		if err := need(1); err != nil {
			return err
		}
		id, err := deckArg()
		if err != nil {
			return err
		}
		if strings.TrimSpace(*reason) == "" {
			return usageError("emergency needs --reason: it is logged and sent to the deck's owner")
		}
		method, path, body = http.MethodPost, fmt.Sprintf("/api/decks/%d/emergency", id), map[string]string{"reason": *reason}
	case "activity":
		return cmdActivity(append(pos[1:], "--server", base), stdout)
	case "sessions":
		if err := need(1); err != nil {
			return err
		}
		method, path = http.MethodGet, "/api/admin/users/"+user()+"/sessions"
	case "revoke":
		if err := need(1); err != nil {
			return err
		}
		method, path = http.MethodDelete, "/api/admin/users/"+user()+"/sessions"
	case "unlink":
		if err := need(1); err != nil {
			return err
		}
		method, path = http.MethodDelete, "/api/admin/users/"+user()+"/identity"
	default:
		return usageError(fmt.Sprintf("unknown admin command %q\n%s", pos[0], adminUsage))
	}
	out, err := apiCall(base, method, path, body)
	if err != nil {
		return err
	}
	if *asJSON {
		_, err = stdout.Write(out)
		return err
	}
	return printAdmin(stdout, pos[0], out)
}

func cmdActivity(args []string, stdout io.Writer) error {
	fs := newFlags("activity")
	srvFlag := fs.String("server", "", "review server URL")
	asJSON := fs.Bool("json", false, "print the server's JSON answer")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 1 {
		return usageError("activity needs a deck id")
	}
	id, err := strconv.Atoi(pos[0])
	if err != nil || id < 1 {
		return usageError("deck id must be a positive number")
	}
	out, err := apiCall(serverURL(*srvFlag, ""), http.MethodGet, fmt.Sprintf("/api/decks/%d/activity", id), nil)
	if err != nil {
		return err
	}
	if *asJSON {
		_, err = stdout.Write(out)
		return err
	}
	return printAdmin(stdout, "activity", out)
}

// apiCall sends an authenticated JSON request and returns the answer.
func apiCall(base, method, path string, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	authorize(req, base)
	res, err := (&http.Client{Timeout: time.Minute}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach the review server at %s: %w", base, err)
	}
	defer func() { _ = res.Body.Close() }()
	out, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusUnauthorized {
		return nil, needsLogin(base)
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(out, &e) == nil && e.Error != "" {
			return nil, fmt.Errorf("%s", e.Error)
		}
		return nil, fmt.Errorf("%s %s: %s", method, path, res.Status)
	}
	return out, nil
}

func printAdmin(w io.Writer, cmd string, out []byte) error {
	switch cmd {
	case "decks":
		var decks []struct {
			ID        int       `json:"id"`
			Title     string    `json:"title"`
			Owner     string    `json:"owner"`
			Members   int       `json:"members"`
			Link      string    `json:"linkAccess"`
			UpdatedAt time.Time `json:"updatedAt"`
		}
		if err := json.Unmarshal(out, &decks); err != nil {
			return err
		}
		for _, d := range decks {
			owner := d.Owner
			if owner == "" {
				owner = "(no owner)"
			}
			link := ""
			if d.Link != "" {
				link = ", everyone signed in: " + d.Link
			}
			fmt.Fprintf(w, "%4d  %-40s %s, %d members%s, updated %s\n", d.ID, d.Title, owner, d.Members, link, d.UpdatedAt.Local().Format("2006-01-02"))
		}
	case "activity":
		var a struct {
			Events []struct {
				Time    time.Time `json:"time"`
				Action  string    `json:"action"`
				Outcome string    `json:"outcome"`
				Actor   string    `json:"actor"`
				Via     string    `json:"via"`
				IP      string    `json:"ip"`
				Version int       `json:"version"`
				Target  string    `json:"target"`
				Detail  string    `json:"detail"`
			} `json:"events"`
		}
		if err := json.Unmarshal(out, &a); err != nil {
			return err
		}
		for _, e := range a.Events {
			line := fmt.Sprintf("%s  %-22s %s", e.Time.Local().Format("2006-01-02 15:04:05"), e.Action, e.Actor)
			if e.Via != "" {
				line += " (" + e.Via + ")"
			}
			if e.Version > 0 {
				line += fmt.Sprintf(" v%d", e.Version)
			}
			for _, s := range []string{e.Target, e.Detail, e.IP} {
				if s != "" {
					line += "  " + s
				}
			}
			fmt.Fprintln(w, line)
		}
	default:
		var v any
		if err := json.Unmarshal(out, &v); err != nil {
			return err
		}
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(w, string(b))
	}
	return nil
}

func cmdDelete(args []string, stdout io.Writer) error {
	fs := newFlags("delete")
	srvFlag := fs.String("server", "", "review server URL")
	version := fs.Int("version", 0, "delete only this version")
	comment := fs.Int("comment", 0, "delete only this comment thread")
	yes := fs.Bool("yes", false, "confirm: deleting cannot be undone")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 1 {
		return usageError("delete needs a deck id: peitho delete <deck-id> [--version N | --comment N] --yes")
	}
	id, err := strconv.Atoi(pos[0])
	if err != nil || id < 1 {
		return usageError("deck id must be a positive number")
	}
	path, what := fmt.Sprintf("/api/decks/%d", id), fmt.Sprintf("deck %d, with every version and comment", id)
	switch {
	case *version > 0 && *comment > 0:
		return usageError("--version or --comment, not both")
	case *version > 0:
		path, what = fmt.Sprintf("%s/versions/%d", path, *version), fmt.Sprintf("version %d of deck %d", *version, id)
	case *comment > 0:
		path, what = fmt.Sprintf("%s/comments/%d", path, *comment), fmt.Sprintf("comment %d of deck %d", *comment, id)
	}
	if !*yes {
		return usageError("this deletes " + what + " for good: add --yes")
	}
	if _, err := apiCall(serverURL(*srvFlag, ""), http.MethodDelete, path, nil); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "deleted %s\n", what)
	return nil
}
