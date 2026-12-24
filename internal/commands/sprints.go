package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"

	"github.com/nicolasacchi/jx/internal/client"
	"github.com/spf13/cobra"
)

var (
	sprintBoard     int
	sprintName      string
	sprintStartDate string
	sprintEndDate   string
)

func init() {
	rootCmd.AddCommand(sprintsCmd)
	sprintsCmd.AddCommand(sprintsListCmd)
	sprintsCmd.AddCommand(sprintsActiveCmd)
	sprintsCmd.AddCommand(sprintsGetCmd)
	sprintsCmd.AddCommand(sprintsIssuesCmd)
	sprintsCmd.AddCommand(sprintsCreateCmd)
	sprintsCmd.AddCommand(sprintsStartCmd)
	sprintsCmd.AddCommand(sprintsCloseCmd)

	sprintsListCmd.Flags().IntVar(&sprintBoard, "board", 0, "Board ID (required)")
	sprintsListCmd.MarkFlagRequired("board")

	sprintsActiveCmd.Flags().IntVar(&sprintBoard, "board", 0, "Board ID (required)")
	sprintsActiveCmd.MarkFlagRequired("board")

	sprintsCreateCmd.Flags().IntVar(&sprintBoard, "board", 0, "Board ID (required)")
	sprintsCreateCmd.Flags().StringVar(&sprintName, "name", "", "Sprint name (required)")
	sprintsCreateCmd.Flags().StringVar(&sprintStartDate, "start", "", "Start date (ISO 8601)")
	sprintsCreateCmd.Flags().StringVar(&sprintEndDate, "end", "", "End date (ISO 8601)")
	sprintsCreateCmd.MarkFlagRequired("board")
	sprintsCreateCmd.MarkFlagRequired("name")
}

var sprintsCmd = &cobra.Command{
	Use:   "sprints",
	Short: "Manage sprints",
}

var sprintsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List sprints for a board",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}
		return printList(cmd.Context(), c, "sprints.list", "sprints", pagedList{
			path: fmt.Sprintf("rest/agile/1.0/board/%d/sprint", sprintBoard),
			key:  "values",
		}, limitFlag)
	},
}

var sprintsActiveCmd = &cobra.Command{
	Use:   "active",
	Short: "Show the current active sprint",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}
		return printList(cmd.Context(), c, "sprints.list", "sprints", pagedList{
			path:   fmt.Sprintf("rest/agile/1.0/board/%d/sprint", sprintBoard),
			params: url.Values{"state": {"active"}},
			key:    "values",
		}, 0)
	},
}

var sprintsGetCmd = &cobra.Command{
	Use:   "get <sprint-id>",
	Short: "Get sprint details",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}
		data, err := c.Get(context.Background(), "rest/agile/1.0/sprint/"+args[0], nil)
		if err != nil {
			return err
		}
		return printData("", data)
	},
}

var sprintsIssuesCmd = &cobra.Command{
	Use:   "issues <sprint-id>",
	Short: "List issues in a sprint",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}
		// The older rest/agile/1.0/sprint/{id}/issue stops working on 30 January 2027.
		return printIssues(cmd.Context(), c, "issues.list", "rest/software/1.0/sprint/"+args[0]+"/issue", url.Values{})
	},
}

var sprintsCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a new sprint",
	Long: `Create a new sprint on a board.

Examples:
  jx sprints create --board 1 --name "Sprint 1"
  jx sprints create --board 1 --name "Sprint 1" --start 2030-01-07T09:00:00Z --end 2030-01-21T09:00:00Z`,
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}
		body := map[string]any{
			"name":          sprintName,
			"originBoardId": sprintBoard,
		}
		if sprintStartDate != "" {
			body["startDate"] = sprintStartDate
		}
		if sprintEndDate != "" {
			body["endDate"] = sprintEndDate
		}
		data, err := c.Post(context.Background(), "rest/agile/1.0/sprint", body)
		if err != nil {
			return err
		}
		if !quietFlag {
			fmt.Fprintf(os.Stderr, "sprint created: %s\n", sprintName)
		}
		return printData("", data)
	},
}

// setSprintState changes only the state. It uses POST, which Atlassian documents as
// the partial update: the PUT on the same path is a full update, and sets to null
// every field that is not in the request (name, goal, dates).
func setSprintState(ctx context.Context, c *client.Client, id, state string) (json.RawMessage, error) {
	return c.Post(ctx, "rest/agile/1.0/sprint/"+id, map[string]any{"state": state})
}

var sprintsStartCmd = &cobra.Command{
	Use:   "start <sprint-id>",
	Short: "Start (activate) a sprint",
	Long: `Start a sprint. The name, goal and dates stay as they are.

Jira accepts this only for a future sprint that has a start and an end date.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}
		data, err := setSprintState(cmd.Context(), c, args[0], "active")
		if err != nil {
			return err
		}
		if !quietFlag {
			fmt.Fprintf(os.Stderr, "sprint %s started\n", args[0])
		}
		return printData("", data)
	},
}

var sprintsCloseCmd = &cobra.Command{
	Use:   "close <sprint-id>",
	Short: "Close (complete) a sprint",
	Long: `Close a sprint. The name, goal and dates stay as they are.

Jira accepts this only for an active sprint.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}
		data, err := setSprintState(cmd.Context(), c, args[0], "closed")
		if err != nil {
			return err
		}
		if !quietFlag {
			fmt.Fprintf(os.Stderr, "sprint %s closed\n", args[0])
		}
		return printData("", data)
	},
}
