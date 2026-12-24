package commands

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(labelsCmd)
	labelsCmd.AddCommand(labelsListCmd)
}

var labelsCmd = &cobra.Command{
	Use:   "labels",
	Short: "Manage Jira labels",
}

var labelsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all labels",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}
		// Without --limit, all of them: the command promises every label.
		labels, err := fetchList(cmd.Context(), c, pagedList{path: "rest/api/3/label", key: "values", pageSize: 1000}, allUnlessLimit(cmd))
		if err != nil {
			return err
		}
		labels.note("labels")
		rows := []map[string]any{}
		for _, raw := range labels.items {
			var l string
			if err := json.Unmarshal(raw, &l); err != nil {
				return fmt.Errorf("parse label: %w", err)
			}
			rows = append(rows, map[string]any{"label": l})
		}
		out, _ := json.Marshal(rows)
		return printData("labels.list", out)
	},
}
