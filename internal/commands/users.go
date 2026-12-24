package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/nicolasacchi/jx/internal/client"
	"github.com/spf13/cobra"
)

var usersQuery string

func init() {
	rootCmd.AddCommand(usersCmd)
	usersCmd.AddCommand(usersListCmd)
	usersCmd.AddCommand(usersMeCmd)

	usersListCmd.Flags().StringVar(&usersQuery, "query", "", "Search by name or email")
}

var usersCmd = &cobra.Command{
	Use:   "users",
	Short: "Manage Jira users",
}

var usersListCmd = &cobra.Command{
	Use:   "list",
	Short: "Search users",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}
		size := limitFlag
		if size <= 0 {
			size = 1000 // Jira searches up to the thousandth user
		}
		params := url.Values{"maxResults": {strconv.Itoa(size)}}
		if usersQuery != "" {
			params.Set("query", usersQuery)
		}
		data, err := c.Get(context.Background(), "rest/api/3/user/search", params)
		if err != nil {
			return err
		}
		// The answer is a bare array without a total: a full page is the only sign
		// that there may be more.
		var users []json.RawMessage
		if json.Unmarshal(data, &users) == nil && len(users) >= size {
			fmt.Fprintf(os.Stderr, "users: %d returned, there may be more (raise --limit)\n", len(users))
		}
		return printData("users.list", data)
	},
}

var usersMeCmd = &cobra.Command{
	Use:   "me",
	Short: "Show current user",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}
		data, err := c.Get(context.Background(), "rest/api/3/myself", nil)
		if err != nil {
			return err
		}
		return printData("", data)
	},
}

// accountIDRe matches Atlassian account IDs: 24 hex digits, or a prefix and a UUID.
var accountIDRe = regexp.MustCompile(`^([0-9a-fA-F]{24}|[\w-]+:[\w-]+)$`)

// resolveAssignee returns the account ID for an account ID, 'me', or the exact
// display name or email of a user who can be assigned in the project. Jira's own
// search matches prefixes, so a partial match is refused, with the candidates.
func resolveAssignee(ctx context.Context, c *client.Client, project, who string) (string, error) {
	if accountIDRe.MatchString(who) {
		return who, nil
	}
	type user struct {
		AccountID    string `json:"accountId"`
		DisplayName  string `json:"displayName"`
		EmailAddress string `json:"emailAddress"`
	}
	if strings.EqualFold(who, "me") {
		data, err := c.Get(ctx, "rest/api/3/myself", nil)
		if err != nil {
			return "", err
		}
		var me user
		if err := json.Unmarshal(data, &me); err != nil {
			return "", fmt.Errorf("parse user: %w", err)
		}
		if me.AccountID == "" {
			return "", fmt.Errorf("jira did not return the account ID of the current user")
		}
		return me.AccountID, nil
	}

	data, err := c.Get(ctx, "rest/api/3/user/assignable/search", url.Values{
		"project":    {project},
		"query":      {who},
		"maxResults": {"1000"},
	})
	if err != nil {
		return "", fmt.Errorf("look up assignee %q: %w", who, err)
	}
	var users []user
	if err := json.Unmarshal(data, &users); err != nil {
		return "", fmt.Errorf("parse users: %w", err)
	}
	var exact []user
	for _, u := range users {
		if strings.EqualFold(u.DisplayName, who) || strings.EqualFold(u.EmailAddress, who) {
			exact = append(exact, u)
		}
	}
	// Jira hides most emails: a single answer to a full address is that user.
	if len(exact) == 0 && len(users) == 1 && strings.Contains(who, "@") && users[0].EmailAddress == "" {
		exact = users
	}
	if len(exact) == 1 {
		return exact[0].AccountID, nil
	}

	candidates := users
	reason := "no assignable user in " + project + " has exactly this name"
	if len(exact) > 1 {
		candidates, reason = exact, "several users have this name"
	}
	names := []string{}
	for i, u := range candidates {
		if i == 10 {
			names = append(names, "...")
			break
		}
		names = append(names, fmt.Sprintf("%s (%s)", u.DisplayName, u.AccountID))
	}
	msg := fmt.Sprintf("assignee %q: %s; pass the account ID", who, reason)
	if len(names) > 0 {
		msg += ". Candidates: " + strings.Join(names, ", ")
	}
	return "", errors.New(msg)
}
