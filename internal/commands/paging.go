package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"

	"github.com/nicolasacchi/jx/internal/client"
	"github.com/spf13/cobra"
)

const (
	searchPath = "rest/api/3/search/jql"

	// maxSearchPage is the most issues Jira returns in one search page. It sends
	// fewer when many fields are requested, so the loop follows nextPageToken.
	maxSearchPage = 5000

	// limitHint tells how to get the rest of a list that --limit has cut.
	limitHint = "raise --limit, 0 = all"
)

// allUnlessLimit is the limit of a command that promises everything: no limit,
// unless --limit is on the command line.
func allUnlessLimit(cmd *cobra.Command) int {
	if cmd.Flags().Changed("limit") {
		return limitFlag
	}
	return 0
}

// searchIssues reads up to limit issues (0 = all) from an endpoint that pages with
// nextPageToken. more reports that the limit left issues out. With no limit, an
// answer that says it is not complete and gives no next page is an error.
func searchIssues(ctx context.Context, c *client.Client, path string, params url.Values, limit int) (issues []json.RawMessage, more bool, err error) {
	query := url.Values{}
	for k, v := range params {
		query[k] = v
	}
	issues = []json.RawMessage{}
	for {
		size := maxSearchPage
		if limit > 0 {
			size = min(size, limit-len(issues))
		}
		query.Set("maxResults", strconv.Itoa(size))

		data, err := c.Get(ctx, path, query)
		if err != nil {
			return nil, false, err
		}
		var page struct {
			Issues        []json.RawMessage `json:"issues"`
			NextPageToken string            `json:"nextPageToken"`
			IsLast        *bool             `json:"isLast"`
		}
		if err := json.Unmarshal(data, &page); err != nil {
			return nil, false, fmt.Errorf("parse issues: %w", err)
		}
		issues = append(issues, page.Issues...)

		more = page.NextPageToken != "" || (page.IsLast != nil && !*page.IsLast)
		if limit > 0 && len(issues) >= limit {
			return issues[:limit], more || len(issues) > limit, nil
		}
		if page.NextPageToken == "" {
			if more && limit <= 0 {
				return nil, false, fmt.Errorf("jira returned %d issues, said there are more and gave no next page", len(issues))
			}
			return issues, more, nil
		}
		if page.NextPageToken == query.Get("nextPageToken") {
			return nil, false, fmt.Errorf("jira returned the same page twice after %d issues", len(issues))
		}
		query.Set("nextPageToken", page.NextPageToken)
	}
}

// issueKeys returns the keys of the issues that match a JQL query.
func issueKeys(ctx context.Context, c *client.Client, jql string, limit int) (keys []string, more bool, err error) {
	issues, more, err := searchIssues(ctx, c, searchPath, url.Values{"jql": {jql}, "fields": {"key"}}, limit)
	if err != nil {
		return nil, false, err
	}
	for _, raw := range issues {
		var issue struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal(raw, &issue); err != nil {
			return nil, false, fmt.Errorf("parse issue: %w", err)
		}
		keys = append(keys, issue.Key)
	}
	return keys, more, nil
}

// printIssues prints up to --limit issues, and says on stderr when there are more.
func printIssues(ctx context.Context, c *client.Client, command, path string, params url.Values) error {
	params.Set("fields", defaultSearchFields)
	issues, more, err := searchIssues(ctx, c, path, params, limitFlag)
	if err != nil {
		return err
	}
	if more {
		fmt.Fprintf(os.Stderr, "issues: %d returned (more available; %s)\n", len(issues), limitHint)
	} else {
		fmt.Fprintf(os.Stderr, "issues: %d results\n", len(issues))
	}
	out, err := json.Marshal(flattenIssues(issues))
	if err != nil {
		return err
	}
	return printData(command, out)
}

// pagedList describes an endpoint that pages by offset.
type pagedList struct {
	path     string
	params   url.Values
	key      string // the array in the answer
	pageSize int    // 0 = 100

	startParam, sizeParam string // default startAt, maxResults
}

// list is what fetchList read.
type list struct {
	items []json.RawMessage
	total int  // 0 when Jira does not say
	more  bool // the limit left items out
}

// note reports on stderr how many items there are, and whether the list is cut.
func (l list) note(name string) {
	switch {
	case l.more && l.total > len(l.items):
		fmt.Fprintf(os.Stderr, "%s: showing %d of %d (%s)\n", name, len(l.items), l.total, limitHint)
	case l.more:
		fmt.Fprintf(os.Stderr, "%s: showing %d, more available (%s)\n", name, len(l.items), limitHint)
	default:
		fmt.Fprintf(os.Stderr, "%s: %d total\n", name, len(l.items))
	}
}

// json returns the items as one JSON array.
func (l list) json() (json.RawMessage, error) {
	return json.Marshal(l.items)
}

// fetchList reads up to limit items (0 = all) over as many pages as needed. Jira
// may send smaller pages than requested.
func fetchList(ctx context.Context, c *client.Client, p pagedList, limit int) (list, error) {
	pageSize, startParam, sizeParam := p.pageSize, p.startParam, p.sizeParam
	if pageSize == 0 {
		pageSize = 100
	}
	if startParam == "" {
		startParam, sizeParam = "startAt", "maxResults"
	}
	query := url.Values{}
	for k, v := range p.params {
		query[k] = v
	}

	res := list{items: []json.RawMessage{}}
	for {
		size := pageSize
		if limit > 0 {
			size = min(size, limit-len(res.items))
		}
		query.Set(startParam, strconv.Itoa(len(res.items)))
		query.Set(sizeParam, strconv.Itoa(size))
		data, err := c.Get(ctx, p.path, query)
		if err != nil {
			return list{}, err
		}

		var wrapper map[string]json.RawMessage
		if err := json.Unmarshal(data, &wrapper); err != nil {
			return list{}, fmt.Errorf("parse %s: %w", p.key, err)
		}
		var page []json.RawMessage
		if raw, ok := wrapper[p.key]; !ok {
			return list{}, fmt.Errorf("unexpected answer from Jira: no %q", p.key)
		} else if err := json.Unmarshal(raw, &page); err != nil {
			return list{}, fmt.Errorf("parse %s: %w", p.key, err)
		}
		var meta struct {
			Total  *int  `json:"total"`
			IsLast *bool `json:"isLast"`
		}
		if err := json.Unmarshal(data, &meta); err != nil {
			return list{}, fmt.Errorf("parse %s: %w", p.key, err)
		}

		res.items = append(res.items, page...)
		got := len(res.items)
		if meta.Total != nil {
			res.total = *meta.Total
		}

		var last bool
		switch {
		case meta.IsLast != nil:
			last = *meta.IsLast
		case meta.Total != nil:
			last = got >= *meta.Total
		default:
			last = len(page) < size
		}
		if limit > 0 && got >= limit {
			res.items = res.items[:limit]
			res.more = !last || got > limit
			return res, nil
		}
		if last {
			return res, nil
		}
		if len(page) == 0 {
			if meta.Total != nil && got >= *meta.Total {
				return res, nil
			}
			return list{}, fmt.Errorf("jira stopped after %d %s and said there are more", got, p.key)
		}
	}
}

// printList prints an offset-paged list as Jira returns it.
func printList(ctx context.Context, c *client.Client, command, name string, p pagedList, limit int) error {
	l, err := fetchList(ctx, c, p, limit)
	if err != nil {
		return err
	}
	l.note(name)
	out, err := l.json()
	if err != nil {
		return err
	}
	return printData(command, out)
}

// decodeLoose decodes JSON and leaves empty every field that has another type than
// expected, so that one odd field never hides the whole row.
func decodeLoose(raw json.RawMessage, v any) error {
	err := json.Unmarshal(raw, v)
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return nil
	}
	return err
}
