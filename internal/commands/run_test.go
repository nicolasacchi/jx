package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// request is one call received by the fake Jira.
type request struct {
	method, path string
	query        map[string][]string
	body         string
}

// fakeServer answers with handler and records every request.
type fakeServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []request
}

func newFakeServer(t *testing.T, handler http.HandlerFunc) *fakeServer {
	t.Helper()
	s := &fakeServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.requests = append(s.requests, request{r.Method, r.URL.Path, r.URL.Query(), string(body)})
		s.mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

// sent returns the requests with this method.
func (s *fakeServer) sent(method string) []request {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []request
	for _, r := range s.requests {
		if r.method == method {
			out = append(out, r)
		}
	}
	return out
}

// run executes jx against the fake server, with an empty home and dummy
// credentials, and returns what it printed.
func run(t *testing.T, srv *fakeServer, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("JIRA_SERVER", srv.URL)
	t.Setenv("JIRA_EMAIL", "a@example.com")
	t.Setenv("JIRA_API_TOKEN", "dummy")

	// cobra keeps the flag values of the previous run.
	resetFlags(rootCmd)
	t.Cleanup(func() { resetFlags(rootCmd) })

	dir := t.TempDir()
	outFile, errFile := createFile(t, dir, "out"), createFile(t, dir, "err")
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outFile, errFile
	rootCmd.SetArgs(args)
	err = rootCmd.Execute()
	os.Stdout, os.Stderr = oldOut, oldErr
	outFile.Close()
	errFile.Close()
	out, _ := os.ReadFile(outFile.Name())
	errOut, _ := os.ReadFile(errFile.Name())
	return string(out), string(errOut), err
}

func createFile(t *testing.T, dir, name string) *os.File {
	t.Helper()
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func resetFlags(cmd *cobra.Command) {
	reset := func(f *pflag.Flag) {
		if f.Changed {
			_ = f.Value.Set(f.DefValue)
			f.Changed = false
		}
	}
	cmd.Flags().VisitAll(reset)
	cmd.PersistentFlags().VisitAll(reset)
	for _, sub := range cmd.Commands() {
		resetFlags(sub)
	}
}

func decodeRows(t *testing.T, out string) []map[string]any {
	t.Helper()
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("stdout is not a JSON array: %v\n%s", err, out)
	}
	return rows
}

// serveIssues answers a token-paged search over total issues named PROJ-1, PROJ-2,
// ..., with at most pageMax of them in a page.
func serveIssues(w http.ResponseWriter, r *http.Request, total, pageMax int) {
	start, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Query().Get("nextPageToken"), "t"))
	size, _ := strconv.Atoi(r.URL.Query().Get("maxResults"))
	size = min(size, pageMax)
	issues := []any{}
	for i := start; i < total && i < start+size; i++ {
		issues = append(issues, map[string]any{
			"key": fmt.Sprintf("PROJ-%d", i+1), "fields": map[string]any{"status": map[string]any{"name": "Open"}},
		})
	}
	resp := map[string]any{"issues": issues, "isLast": start+size >= total}
	if start+size < total {
		resp["nextPageToken"] = fmt.Sprintf("t%d", start+size)
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// serveList answers an offset-paged list of total items, with at most pageMax of
// them in a page.
func serveList(w http.ResponseWriter, r *http.Request, key string, total, pageMax int, item func(i int) any) {
	start, _ := strconv.Atoi(r.URL.Query().Get("startAt"))
	size := pageMax
	if n, err := strconv.Atoi(r.URL.Query().Get("maxResults")); err == nil {
		size = min(n, pageMax)
	}
	items := []any{}
	for i := start; i < total && i < start+size; i++ {
		items = append(items, item(i))
	}
	_ = json.NewEncoder(w).Encode(map[string]any{key: items, "startAt": start, "maxResults": size, "total": total})
}
