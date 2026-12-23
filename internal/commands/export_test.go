package commands

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// fakeJira serves one open and one closed issue. The closed one has 150 comments and
// two attachments called image.png.
func fakeJira(t *testing.T, failComments bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/rest/api/3/search/jql":
			fmt.Fprint(w, `{"issues":[
				{"key":"OPS-1","fields":{"summary":"open","status":{"name":"In Progress"}}},
				{"key":"OPS-2","fields":{"summary":"closed","status":{"name":"Done"},"attachment":[
					{"id":"10","filename":"image.png"},{"id":"11","filename":"image.png"}]}}]}`)
		case r.URL.Path == "/rest/api/3/issue/OPS-1/comment":
			fmt.Fprint(w, `{"comments":[],"total":0}`)
		case r.URL.Path == "/rest/api/3/issue/OPS-2/comment":
			if failComments {
				http.Error(w, `{"errorMessages":["no"]}`, http.StatusForbidden)
				return
			}
			start, _ := strconv.Atoi(r.URL.Query().Get("startAt"))
			var page []map[string]any
			for i := start; i < 150 && i < start+100; i++ {
				page = append(page, map[string]any{
					"id": strconv.Itoa(i), "author": map[string]string{"displayName": "Ada"},
					"created": "2025-01-01T00:00:00.000+0000",
					"body": map[string]any{"type": "doc", "version": 1, "content": []any{
						map[string]any{"type": "paragraph", "content": []any{
							map[string]any{"type": "text", "text": "hi"}}}}},
				})
			}
			json.NewEncoder(w).Encode(map[string]any{"comments": page, "total": 150})
		case strings.HasPrefix(r.URL.Path, "/rest/api/3/attachment/content/"):
			fmt.Fprint(w, "file "+filepath.Base(r.URL.Path))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runExport(t *testing.T, srv *httptest.Server) (string, error) {
	t.Helper()
	t.Setenv("JIRA_SERVER", srv.URL)
	t.Setenv("JIRA_EMAIL", "a@example.com")
	t.Setenv("JIRA_API_TOKEN", "x")
	dir := t.TempDir()
	rootCmd.SetArgs([]string{"export", "--project", "OPS", "--output", dir, "--download-attachments"})
	return dir, rootCmd.Execute()
}

func TestExportKeepsAllCommentsOfClosedIssues(t *testing.T) {
	dir, err := runExport(t, fakeJira(t, false))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "comments", "OPS-2.json"))
	if err != nil {
		t.Fatal(err)
	}
	var comments []map[string]any
	if err := json.Unmarshal(data, &comments); err != nil {
		t.Fatal(err)
	}
	if len(comments) != 150 {
		t.Fatalf("got %d comments, want 150", len(comments))
	}
	if last := comments[149]; last["id"] != "149" || last["author"] != "Ada" || last["body"] != "hi" {
		t.Errorf("last comment = %v", last)
	}
	if _, err := os.Stat(filepath.Join(dir, "comments", "OPS-1.json")); !os.IsNotExist(err) {
		t.Error("no file expected for an issue without comments")
	}
}

func TestExportKeepsAttachmentsWithTheSameName(t *testing.T) {
	dir, err := runExport(t, fakeJira(t, false))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"image.png": "file 10", "11-image.png": "file 11"} {
		got, err := os.ReadFile(filepath.Join(dir, "attachments", "OPS-2", name))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
	meta, _ := os.ReadFile(filepath.Join(dir, "attachments.json"))
	if !strings.Contains(string(meta), `"filename": "11-image.png"`) || !strings.Contains(string(meta), `"originalFilename": "image.png"`) {
		t.Errorf("attachments.json does not list the saved name: %s", meta)
	}
}

func TestExportFailsWhenCommentsCannotBeRead(t *testing.T) {
	dir, err := runExport(t, fakeJira(t, true))
	if err == nil {
		t.Fatal("want an error when comments cannot be read")
	}
	if _, serr := os.Stat(filepath.Join(dir, "attachments", "OPS-2", "image.png")); serr != nil {
		t.Error("attachments should still be exported")
	}
}

func TestAttachmentFileNames(t *testing.T) {
	got := attachmentFileNames([]attachmentMeta{{id: "1", filename: "a.png"}, {id: "2", filename: "A.png"}, {id: "3", filename: "b.pdf"}})
	if want := []string{"a.png", "2-A.png", "b.pdf"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
