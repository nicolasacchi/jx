package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nicolasacchi/jx/internal/client"
)

const searchURL = "/rest/api/3/search/jql"

func TestBulkReachesEveryMatch(t *testing.T) {
	srv := func(t *testing.T) *fakeServer {
		return newFakeServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == searchURL:
				serveIssues(w, r, 250, 100)
			case r.Method == "GET":
				fmt.Fprint(w, `{"transitions":[{"id":"7","name":"Finish","to":{"name":"Done"}}]}`)
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		})
	}
	edit := []string{"bulk", "edit", "--jql", "project = PROJ", "--set-labels", "x"}
	move := []string{"bulk", "move", "--jql", "project = PROJ", "--status", "done"}
	for _, tt := range []struct {
		name, method string
		args         []string
		want         int
		note         string
	}{
		{"edit", "PUT", edit, 250, "done: 250 updated, 0 failed"},
		{"move", "POST", move, 250, "done: 250 moved, 0 failed"},
		{"edit with a limit", "PUT", append(edit, "--limit", "120"), 120, "more issues match and are left as they are"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := srv(t)
			_, stderr, err := run(t, s, tt.args...)
			if err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			for _, r := range s.sent(tt.method) {
				seen[r.path] = true
			}
			if len(seen) != tt.want {
				t.Errorf("%d issues written, want %d", len(seen), tt.want)
			}
			if !strings.Contains(stderr, tt.note) {
				t.Errorf("stderr = %q, want %q", stderr, tt.note)
			}
		})
	}
}

func TestBulkRefusesAnIncompleteSearch(t *testing.T) {
	srv := newFakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"issues":[{"key":"PROJ-1"}],"isLast":false}`)
	})
	if _, _, err := run(t, srv, "bulk", "edit", "--jql", "x", "--set-labels", "y"); err == nil {
		t.Error("want an error when Jira says there are more issues and gives no next page")
	}
	if n := len(srv.sent("PUT")); n != 0 {
		t.Errorf("%d issues written", n)
	}
}

func TestBulkRefusesANegativeLimit(t *testing.T) {
	srv := newFakeServer(t, func(w http.ResponseWriter, r *http.Request) { serveIssues(w, r, 3, 100) })
	for _, args := range [][]string{
		{"bulk", "edit", "--jql", "x", "--set-labels", "y", "--limit", "-1"},
		{"bulk", "move", "--jql", "x", "--status", "Done", "--limit", "-1"},
	} {
		if _, _, err := run(t, srv, args...); err == nil {
			t.Errorf("%v: want an error, a negative limit must not mean every match", args)
		}
	}
	if n := len(srv.sent("PUT")) + len(srv.sent("POST")); n != 0 {
		t.Errorf("%d issues written", n)
	}
}

func TestBulkFailuresAreAnError(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == searchURL:
			serveIssues(w, r, 3, 100)
		case r.Method == "GET" && strings.Contains(r.URL.Path, "PROJ-3/"):
			fmt.Fprint(w, `{"transitions":[]}`)
		case r.Method == "GET":
			fmt.Fprint(w, `{"transitions":[{"id":"7","name":"Done","to":{"name":"Done"}}]}`)
		case strings.Contains(r.URL.Path, "PROJ-1"):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, `{"errorMessages":["no permission"]}`, http.StatusForbidden)
		}
	}
	for _, args := range [][]string{
		{"bulk", "edit", "--jql", "x", "--set-labels", "y"},
		{"bulk", "move", "--jql", "x", "--status", "Done"},
	} {
		srv := newFakeServer(t, handler)
		_, stderr, err := run(t, srv, args...)
		if err == nil || !strings.Contains(err.Error(), "2 of 3 issues failed") {
			t.Errorf("%v: error = %v", args, err)
		}
		if !strings.Contains(stderr, "1 ") || !strings.Contains(stderr, "2 failed") {
			t.Errorf("%v: stderr = %q", args, stderr)
		}
	}
	// The status of the last failure decides the exit code.
	srv := newFakeServer(t, handler)
	_, _, err := run(t, srv, "bulk", "edit", "--jql", "x", "--set-labels", "y")
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.ExitCode() != 3 {
		t.Errorf("error = %v, want one with exit code 3", err)
	}
}

func TestCreateAssignee(t *testing.T) {
	const (
		ada  = `{"accountId":"111:ada","displayName":"Ada Example"}`
		adam = `{"accountId":"222:adam","displayName":"Ada Examples"}`
	)
	for _, tt := range []struct {
		name, who, users, want, wantErr string
	}{
		{name: "account ID", who: "111:abc-def", want: "111:abc-def"},
		{name: "old account ID", who: "5b10a2844c20165700ede21a", want: "5b10a2844c20165700ede21a"},
		{name: "me", who: "me", want: "333:me"},
		{name: "exact name", who: "ada example", users: "[" + adam + "," + ada + "]", want: "111:ada"},
		{name: "hidden email", who: "ada@example.com", users: "[" + ada + "]", want: "111:ada"},
		{name: "partial name", who: "Ada", users: "[" + ada + "]", wantErr: "Ada Example (111:ada)"},
		{name: "two users", who: "Ada Example", users: "[" + ada + "," + ada + "]", wantErr: "several users"},
		{name: "nobody", who: "Bob", users: "[]", wantErr: "no assignable user in PROJ"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/rest/api/3/myself":
					fmt.Fprint(w, `{"accountId":"333:me"}`)
				case "/rest/api/3/user/assignable/search":
					if r.URL.Query().Get("project") != "PROJ" || r.URL.Query().Get("query") != tt.who {
						t.Errorf("lookup = %s", r.URL.RawQuery)
					}
					fmt.Fprint(w, tt.users)
				default:
					fmt.Fprint(w, `{"key":"PROJ-9","id":"9"}`)
				}
			})
			_, _, err := run(t, srv, "issues", "create", "--project", "PROJ", "--summary", "x", "--assignee", tt.who)
			posts := srv.sent("POST")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %v, want %q", err, tt.wantErr)
				}
				if len(posts) != 0 {
					t.Error("the issue was created anyway")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var body struct {
				Fields struct {
					Assignee struct{ AccountID string }
				}
			}
			if len(posts) != 1 || json.Unmarshal([]byte(posts[0].body), &body) != nil || body.Fields.Assignee.AccountID != tt.want {
				t.Errorf("requests = %+v, want assignee %s", posts, tt.want)
			}
		})
	}
}

// PUT on a sprint is a full update that sets the missing fields to null.
func TestSprintStateIsAPartialUpdate(t *testing.T) {
	for verb, state := range map[string]string{"start": "active", "close": "closed"} {
		srv := newFakeServer(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"id":5}`) })
		if _, _, err := run(t, srv, "sprints", verb, "5"); err != nil {
			t.Fatal(err)
		}
		posts := srv.sent("POST")
		if len(srv.sent("PUT")) != 0 || len(posts) != 1 || posts[0].path != "/rest/agile/1.0/sprint/5" || posts[0].body != `{"state":"`+state+`"}` {
			t.Errorf("%s sent %+v", verb, srv.requests)
		}
	}
}

func TestOddFieldTypesDoNotHideIssues(t *testing.T) {
	srv := newFakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"isLast":true,"issues":[
			{"key":"PROJ-1","fields":{"summary":"a","customfield_10028":3,"customfield_10014":"PROJ-7"}},
			{"key":"PROJ-2","fields":{"summary":"b","customfield_10028":{"value":"L"},"customfield_10014":["x"],
				"customfield_10020":"text","customfield_10021":4,"status":{"name":"Open"}}},
			{"key":"PROJ-3","fields":{"labels":"one","votes":"many","summary":"c","status":{"name":"Done"}}}]}`)
	})
	out, _, err := run(t, srv, "search", "project = PROJ")
	if err != nil {
		t.Fatal(err)
	}
	rows := decodeRows(t, out)
	if len(rows) != 3 {
		t.Fatalf("%d rows, want 3", len(rows))
	}
	if rows[0]["storyPoints"] != 3.0 || rows[0]["epicLink"] != "PROJ-7" {
		t.Errorf("row 1 = %v", rows[0])
	}
	if _, ok := rows[1]["storyPoints"]; ok || rows[1]["epicLink"] != nil || rows[1]["summary"] != "b" || rows[1]["status"] != "Open" {
		t.Errorf("row 2 = %v", rows[1])
	}
	if rows[2]["summary"] != "c" || rows[2]["status"] != "Done" {
		t.Errorf("row 3 = %v", rows[2])
	}
}

func attachmentServer(t *testing.T) *fakeServer {
	return newFakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		id := filepath.Base(r.URL.Path)
		switch {
		case strings.HasPrefix(r.URL.Path, "/rest/api/3/attachment/content/"):
			fmt.Fprint(w, map[string]string{"11": "one", "12": "three"}[id])
		case strings.HasPrefix(r.URL.Path, "/rest/api/3/attachment/"):
			fmt.Fprintf(w, `{"filename":"image.png","size":%d}`, map[string]int{"11": 3, "12": 5}[id])
		default:
			fmt.Fprint(w, `{"fields":{"attachment":[
				{"id":"11","filename":"image.png","size":3},{"id":"12","filename":"image.png","size":5}]}}`)
		}
	})
}

func wantFiles(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	if len(entries) != len(want) {
		t.Errorf("files = %v, want %v", entries, want)
	}
	for name, content := range want {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != content {
			t.Errorf("%s = %q, %v; want %q", name, got, err, content)
		}
	}
}

func TestAttachmentsWithTheSameName(t *testing.T) {
	want := map[string]string{"image.png": "one", "12-image.png": "three"}

	t.Run("download-all", func(t *testing.T) {
		srv, dir := attachmentServer(t), t.TempDir()
		for _, summary := range []string{"2 downloaded, 0 skipped", "0 downloaded, 2 skipped"} {
			_, stderr, err := run(t, srv, "attachments", "download-all", "PROJ-1", "--output", dir)
			if err != nil || !strings.Contains(stderr, summary) {
				t.Errorf("stderr = %q, %v; want %q", stderr, err, summary)
			}
			wantFiles(t, filepath.Join(dir, "PROJ-1"), want)
		}
	})

	t.Run("get", func(t *testing.T) {
		srv, dir := attachmentServer(t), t.TempDir()
		for _, id := range []string{"11", "12", "11", "12"} {
			if _, _, err := run(t, srv, "attachments", "get", id, "--output", dir); err != nil {
				t.Fatal(err)
			}
		}
		wantFiles(t, dir, want)
	})
}

// An attachment can already be called like the "<id>-<filename>" of another one,
// for example a downloaded file that was attached again.
func TestAttachmentNamesAreUnique(t *testing.T) {
	got := attachmentFileNames([]attachmentMeta{
		{id: "1", filename: "2-image.png"}, {id: "3", filename: "image.png"}, {id: "2", filename: "image.png"},
	})
	if want := []string{"2-image.png", "image.png", "2-2-image.png"}; !slices.Equal(got, want) {
		t.Errorf("names = %q, want %q", got, want)
	}
}

func TestAttachmentNamesStayInTheDirectory(t *testing.T) {
	got := attachmentFileNames([]attachmentMeta{{id: "1", filename: "../../x"}, {id: "2", filename: ".."}, {id: "3", filename: ""}})
	if got[0] != "x" || got[1] != "2" || got[2] != "3" {
		t.Errorf("names = %q", got)
	}
}

func TestListsReadEveryPage(t *testing.T) {
	srv := newFakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "comment":
			serveList(w, r, "comments", 120, 50, func(i int) any { return map[string]any{"id": fmt.Sprint(i)} })
		case "worklog":
			serveList(w, r, "worklogs", 120, 50, func(i int) any { return map[string]any{"id": fmt.Sprint(i)} })
		case "label":
			serveList(w, r, "values", 120, 50, func(i int) any { return fmt.Sprint(i) })
		case "changelog":
			serveList(w, r, "values", 120, 50, func(i int) any {
				return map[string]any{"id": fmt.Sprint(i), "items": []any{map[string]any{"field": "status"}}}
			})
		case "sprint", "board", "version":
			serveList(w, r, "values", 120, 50, func(i int) any { return map[string]any{"id": fmt.Sprint(i)} })
		default: // search, sprint issues
			serveIssues(w, r, 120, 50)
		}
	})
	const all, cut = "120 total", "showing 60 of 120 (raise --limit, 0 = all)"
	for _, tt := range []struct {
		args string
		rows int
		note string
	}{
		// Promise everything.
		{"comments list PROJ-1", 120, all},
		{"comments list PROJ-1 --limit 60", 60, cut},
		{"worklogs list PROJ-1", 120, all},
		{"worklogs list PROJ-1 --limit 60", 60, cut},
		{"labels list", 120, all},
		{"labels list --limit 60", 60, cut},
		// Follow --limit, also above the page size of the server.
		{"issues changelog PROJ-1", 50, "showing 50 of 120"},
		{"issues changelog PROJ-1 --limit 0", 120, all},
		{"sprints list --board 1 --limit 60", 60, cut},
		{"boards list --limit 60", 60, cut},
		{"versions list --project PROJ --limit 60", 60, cut},
		{"versions list --project PROJ --limit 120", 120, all},
		{"issues list --project PROJ", 50, "more available; raise --limit"},
		{"issues list --project PROJ --limit 60", 60, "60 returned (more available"},
		{"issues list --project PROJ --limit 0", 120, "120 results"},
		{"epics issues PROJ-1 --limit 120", 120, "120 results"},
		{"sprints issues 5 --limit 0", 120, "120 results"},
	} {
		t.Run(tt.args, func(t *testing.T) {
			out, stderr, err := run(t, srv, strings.Fields(tt.args)...)
			if err != nil {
				t.Fatal(err)
			}
			if rows := decodeRows(t, out); len(rows) != tt.rows {
				t.Errorf("%d rows, want %d", len(rows), tt.rows)
			}
			if !strings.Contains(stderr, tt.note) {
				t.Errorf("stderr = %q, want %q", stderr, tt.note)
			}
		})
	}
}

func TestAuditListPagesWithOffset(t *testing.T) {
	srv := newFakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("limit") != "2" || q.Get("offset") != "0" {
			t.Errorf("query = %v", q)
		}
		fmt.Fprint(w, `{"offset":0,"limit":2,"total":5,"records":[{"id":1},{"id":2}]}`)
	})
	out, stderr, err := run(t, srv, "audit", "list", "--limit", "2")
	if err != nil || len(decodeRows(t, out)) != 2 || !strings.Contains(stderr, "showing 2 of 5") {
		t.Errorf("out = %q, stderr = %q, %v", out, stderr, err)
	}
}

func TestCommentBodyKeepsNestedText(t *testing.T) {
	srv := newFakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"total":1,"comments":[{"id":"1","body":{"type":"doc","version":1,"content":[
			{"type":"paragraph","content":[{"type":"text","text":"intro"}]},
			{"type":"bulletList","content":[
				{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"one"}]}]},
				{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"two"}]}]}]}]}}]}`)
	})
	out, _, err := run(t, srv, "comments", "list", "PROJ-1")
	if err != nil {
		t.Fatal(err)
	}
	if body := decodeRows(t, out)[0]["body"]; body != "intro\n- one\n- two" {
		t.Errorf("body = %q", body)
	}
}

func TestOverviewCountsEverything(t *testing.T) {
	srv := newFakeServer(t, func(w http.ResponseWriter, r *http.Request) { serveIssues(w, r, 230, 100) })
	out, _, err := run(t, srv, "overview", "--project", "PROJ")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"in_progress_count", "blocked_count", "issues_updated_24h_total"} {
		if got[key] != 230.0 {
			t.Errorf("%s = %v, want 230", key, got[key])
		}
	}
	if byStatus, _ := got["issues_updated_24h"].(map[string]any); byStatus["Open"] != 230.0 {
		t.Errorf("issues_updated_24h = %v", got["issues_updated_24h"])
	}
}

func TestOverviewFailureIsAnError(t *testing.T) {
	srv := newFakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Query().Get("jql"), "Blocked") {
			http.Error(w, `{"errorMessages":["no status Blocked"]}`, http.StatusBadRequest)
			return
		}
		serveIssues(w, r, 2, 100)
	})
	out, _, err := run(t, srv, "overview", "--project", "PROJ")
	if err == nil {
		t.Error("want an error when a part cannot be read")
	}
	if !strings.Contains(out, `"in_progress_count": 2`) || !strings.Contains(out, "no status Blocked") {
		t.Errorf("the rest should still be printed: %s", out)
	}
}
