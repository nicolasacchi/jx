package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/nicolasacchi/jx/internal/client"
	"github.com/spf13/cobra"
)

var (
	bulkJQL       string
	bulkSetLabels string
	bulkStatus    string
	bulkLimit     int
)

func init() {
	rootCmd.AddCommand(bulkCmd)
	bulkCmd.AddCommand(bulkEditCmd)
	bulkCmd.AddCommand(bulkMoveCmd)

	bulkEditCmd.Flags().StringVar(&bulkJQL, "jql", "", "JQL to select issues (required)")
	bulkEditCmd.Flags().StringVar(&bulkSetLabels, "set-labels", "", "Set labels (comma-separated)")
	bulkEditCmd.MarkFlagRequired("jql")

	bulkMoveCmd.Flags().StringVar(&bulkJQL, "jql", "", "JQL to select issues (required)")
	bulkMoveCmd.Flags().StringVar(&bulkStatus, "status", "", "Target status (required)")
	bulkMoveCmd.MarkFlagRequired("jql")
	bulkMoveCmd.MarkFlagRequired("status")

	// Their own --limit: the global one has a default of 50, which does not hold here.
	for _, cmd := range []*cobra.Command{bulkEditCmd, bulkMoveCmd} {
		cmd.Flags().IntVar(&bulkLimit, "limit", 0, "Change only the first N matches (0 = every match)")
	}
}

var bulkCmd = &cobra.Command{
	Use:   "bulk",
	Short: "Batch operations on multiple issues",
}

var bulkEditCmd = &cobra.Command{
	Use:   "edit",
	Short: "Bulk edit issues matching JQL",
	Long: `Edit fields on all issues matching a JQL query, however many they are.
With --limit N, only on the first N. Exits non-zero when an issue could not be edited.

Examples:
  jx bulk edit --jql "project = PROJ AND sprint = 42" --set-labels "v2.1"
  jx bulk edit --jql "project = PROJ AND sprint = 42" --set-labels "v2.1" --limit 5`,
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		fields := map[string]any{}
		if bulkSetLabels != "" {
			fields["labels"] = strings.Split(bulkSetLabels, ",")
		}
		if len(fields) == 0 {
			return fmt.Errorf("no fields to update; use --set-labels")
		}
		body := map[string]any{"fields": fields}

		keys, err := bulkSelect(cmd, c)
		if err != nil || len(keys) == 0 {
			return err
		}
		fmt.Fprintf(os.Stderr, "bulk edit: %d issues\n", len(keys))

		return bulkRun(keys, "updated", func(key string) error {
			_, err := c.Put(cmd.Context(), "rest/api/3/issue/"+key, body)
			return err
		})
	},
}

var bulkMoveCmd = &cobra.Command{
	Use:   "move",
	Short: "Bulk transition issues matching JQL",
	Long: `Transition all issues matching a JQL query to a new status, however many they are.
With --limit N, only the first N. Exits non-zero when an issue could not be moved,
also because its workflow has no transition to that status.

Examples:
  jx bulk move --jql "project = PROJ AND status = 'Code Review'" --status Done`,
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		keys, err := bulkSelect(cmd, c)
		if err != nil || len(keys) == 0 {
			return err
		}
		fmt.Fprintf(os.Stderr, "bulk move: %d issues → %s\n", len(keys), bulkStatus)

		return bulkRun(keys, "moved", func(key string) error {
			return moveIssue(cmd.Context(), c, key, bulkStatus)
		})
	},
}

// bulkSelect returns the keys of every issue that matches --jql, or the first
// --limit ones when that flag is given. They are all read before the first write:
// the writes can change what the query matches, and so its pages.
func bulkSelect(cmd *cobra.Command, c *client.Client) ([]string, error) {
	if bulkLimit < 0 {
		return nil, fmt.Errorf("--limit %d: want a number of issues, or 0 for every match", bulkLimit)
	}
	keys, more, err := issueKeys(cmd.Context(), c, bulkJQL, bulkLimit)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		fmt.Fprintln(os.Stderr, "no issues match the query")
	}
	if more {
		fmt.Fprintf(os.Stderr, "--limit %d: more issues match and are left as they are\n", bulkLimit)
	}
	return keys, nil
}

// bulkRun applies write to every issue, goes on after a failure, and returns an
// error when any of them failed.
func bulkRun(keys []string, verb string, write func(key string) error) error {
	fail := 0
	var lastErr error
	for _, key := range keys {
		if err := write(key); err != nil {
			fmt.Fprintf(os.Stderr, "  failed: %s — %s\n", key, err)
			fail++
			lastErr = err
		}
	}
	fmt.Fprintf(os.Stderr, "done: %d %s, %d failed\n", len(keys)-fail, verb, fail)
	return bulkError(fail, len(keys), lastErr)
}

// bulkError is the result of a bulk write: nil when every issue succeeded. It
// wraps the last error, which decides the exit code (403 → 3, 404 → 4, ...).
func bulkError(fail, total int, lastErr error) error {
	if fail == 0 {
		return nil
	}
	return fmt.Errorf("%d of %d issues failed: %w", fail, total, lastErr)
}

// moveIssue sends the transition that leads to status.
func moveIssue(ctx context.Context, c *client.Client, key, status string) error {
	path := "rest/api/3/issue/" + key + "/transitions"
	data, err := c.Get(ctx, path, nil)
	if err != nil {
		return err
	}
	var resp struct {
		Transitions []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			To   struct {
				Name string `json:"name"`
			} `json:"to"`
		} `json:"transitions"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return fmt.Errorf("parse transitions: %w", err)
	}
	for _, t := range resp.Transitions {
		if strings.EqualFold(t.Name, status) || strings.EqualFold(t.To.Name, status) {
			_, err := c.Post(ctx, path, map[string]any{"transition": map[string]any{"id": t.ID}})
			return err
		}
	}
	return fmt.Errorf("no transition to %q", status)
}
