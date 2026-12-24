package commands

import (
	"net/url"

	"github.com/spf13/cobra"
)

var (
	auditFrom   string
	auditTo     string
	auditFilter string
)

func init() {
	rootCmd.AddCommand(auditCmd)
	auditCmd.AddCommand(auditListCmd)

	auditListCmd.Flags().StringVar(&auditFrom, "from", "", "Start date (ISO 8601, e.g., 2030-01-01)")
	auditListCmd.Flags().StringVar(&auditTo, "to", "", "End date (ISO 8601)")
	auditListCmd.Flags().StringVar(&auditFilter, "filter", "", "Filter string")
}

var auditCmd = &cobra.Command{
	Use:   "audit",
	Short: "Jira audit log",
}

var auditListCmd = &cobra.Command{
	Use:   "list",
	Short: "List audit log entries",
	Long: `Fetch Jira audit log records. Requires admin permissions.

Examples:
  jx audit list --from 2030-01-01
  jx audit list --filter "issue.updated" --limit 20`,
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		params := url.Values{}
		if auditFrom != "" {
			params.Set("from", auditFrom)
		}
		if auditTo != "" {
			params.Set("to", auditTo)
		}
		if auditFilter != "" {
			params.Set("filter", auditFilter)
		}

		return printList(cmd.Context(), c, "", "audit records", pagedList{
			path:       "rest/api/3/auditing/record",
			params:     params,
			key:        "records",
			pageSize:   1000,
			startParam: "offset",
			sizeParam:  "limit",
		}, limitFlag)
	},
}
