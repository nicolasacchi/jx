package commands

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sync"

	"github.com/spf13/cobra"
)

var overviewProjects string

func init() {
	rootCmd.AddCommand(overviewCmd)
	overviewCmd.Flags().StringVar(&overviewProjects, "project", "", "Projects to scan (comma-separated, required)")
	overviewCmd.MarkFlagRequired("project")
}

var overviewCmd = &cobra.Command{
	Use:   "overview",
	Short: "Parallel project health snapshot",
	Long: `Fetch project health metrics in parallel: recent issues by status,
blocked items, and items in progress. The counts are exact: every page is read.

When a part cannot be read, the output has <part>_error instead of its count and the
exit code is not 0.

Examples:
  jx overview --project PROJ
  jx overview --project PROJ,OPS`,
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		project := overviewProjects
		result := map[string]any{"project": project}
		var mu sync.Mutex
		var wg sync.WaitGroup
		var failed error

		// run reads every issue that matches a query, in parallel with the others.
		run := func(errorKey, jql, fields string, collect func([]json.RawMessage)) {
			wg.Go(func() {
				issues, _, err := searchIssues(cmd.Context(), c, searchPath, url.Values{"jql": {jql}, "fields": {fields}}, 0)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					result[errorKey] = err.Error()
					failed = fmt.Errorf("overview is incomplete: %w", err)
					return
				}
				collect(issues)
			})
		}

		run("issues_24h_error", fmt.Sprintf("project in (%s) AND updated >= -1d ORDER BY updated DESC", project), "status",
			func(issues []json.RawMessage) {
				counts := map[string]int{}
				for _, raw := range issues {
					var issue struct {
						Fields struct {
							Status struct {
								Name string `json:"name"`
							} `json:"status"`
						} `json:"fields"`
					}
					_ = decodeLoose(raw, &issue)
					counts[issue.Fields.Status.Name]++
				}
				result["issues_updated_24h"] = counts
				result["issues_updated_24h_total"] = len(issues)
			})
		run("blocked_error", fmt.Sprintf(`project in (%s) AND status = Blocked`, project), "key",
			func(issues []json.RawMessage) { result["blocked_count"] = len(issues) })
		run("in_progress_error", fmt.Sprintf(`project in (%s) AND status = "In Progress"`, project), "key",
			func(issues []json.RawMessage) { result["in_progress_count"] = len(issues) })
		wg.Wait()

		out, err := json.Marshal(result)
		if err != nil {
			return err
		}
		if err := printData("", out); err != nil {
			return err
		}
		return failed
	},
}
