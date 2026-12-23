package commands

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestProjectIsNeverAssumed(t *testing.T) {
	var mu sync.Mutex
	var jql []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		jql = append(jql, r.URL.Query().Get("jql"))
		mu.Unlock()
		w.Write([]byte(`{"issues":[],"isLast":true}`))
	}))
	defer srv.Close()
	creds := []string{"--email", "a@example.com", "--token", "t", "--server", srv.URL}

	for _, cmd := range [][]string{{"overview"}, {"service-desk", "list"}, {"service-desk", "create", "--summary", "x"}} {
		rootCmd.SetArgs(append(cmd, creds...))
		if err := rootCmd.Execute(); err == nil || !strings.Contains(err.Error(), `"project" not set`) {
			t.Errorf("%v without --project: error = %v", cmd, err)
		}
	}
	if len(jql) != 0 {
		t.Fatalf("requests sent without a project: %q", jql)
	}

	rootCmd.SetArgs(append([]string{"service-desk", "list", "--project", "DESK"}, creds...))
	if err := rootCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if len(jql) != 1 || !strings.Contains(jql[0], "DESK") {
		t.Errorf("service-desk list query = %q", jql)
	}

	jql = nil
	rootCmd.SetArgs(append([]string{"overview", "--project", "PROJ,OPS"}, creds...))
	if err := rootCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if len(jql) != 3 {
		t.Fatalf("overview sent %d queries, want 3", len(jql))
	}
	for _, q := range jql {
		if !strings.HasPrefix(q, "project in (PROJ,OPS) AND") {
			t.Errorf("overview query = %q", q)
		}
	}
}
