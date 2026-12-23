package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nicolasacchi/jx/internal/adf"
	"github.com/nicolasacchi/jx/internal/client"
	"github.com/spf13/cobra"
)

var (
	exportProject             string
	exportOutput              string
	exportUpdated             string
	exportInclude             string // "comments,attachments" or subset
	exportDownloadAttachments bool
)

func init() {
	rootCmd.AddCommand(exportCmd)

	exportCmd.Flags().StringVar(&exportProject, "project", "", "Project key (required)")
	exportCmd.MarkFlagRequired("project")
	exportCmd.Flags().StringVar(&exportOutput, "output", "", "Output directory (required)")
	exportCmd.MarkFlagRequired("output")
	exportCmd.Flags().StringVar(&exportUpdated, "updated", "", "Only issues updated since (e.g., -180d, -7d)")
	exportCmd.Flags().StringVar(&exportInclude, "include", "comments,attachments", "Data to include: comments,attachments (comma-separated)")
	exportCmd.Flags().BoolVar(&exportDownloadAttachments, "download-attachments", false, "Also download attachment binaries to <output>/attachments/<issue-key>/<filename>")
}

var exportCmd = &cobra.Command{
	Use:   "export",
	Short: "Export project issues for migration",
	Long: `Export all issues from a Jira project with descriptions converted to markdown.

Produces:
  <output>/issues.jsonl          — One flattened issue per line
  <output>/comments/<KEY>.json   — Comments per issue, open and closed (no file when there are none)
  <output>/attachments.json      — Attachment metadata for all issues

When an issue has several attachments with the same name, the first keeps it and
the others are saved as <attachment id>-<filename>.

Examples:
  jx export --project PROJ --output ./proj-export/
  jx export --project PROJ --updated -180d --output ./proj-export/
  jx export --project OPS --updated -90d --output ./ops-export/ --include comments`,
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		includes := parseIncludes(exportInclude)

		// Create output directory
		if err := os.MkdirAll(exportOutput, 0755); err != nil {
			return fmt.Errorf("create output dir: %w", err)
		}

		// Phase 1: Export issues with pagination
		fmt.Fprintf(os.Stderr, "export: extracting %s issues...\n", exportProject)

		issuesFile, err := os.Create(filepath.Join(exportOutput, "issues.jsonl"))
		if err != nil {
			return fmt.Errorf("create issues.jsonl: %w", err)
		}
		defer issuesFile.Close()

		var allIssues []exportedIssue
		var nextPageToken string
		totalExported := 0
		pageSize := 100

		for {
			jqlStr := fmt.Sprintf("project = %s", exportProject)
			if exportUpdated != "" {
				jqlStr += fmt.Sprintf(" AND updated >= %q", exportUpdated)
			}
			jqlStr += " ORDER BY created ASC"

			params := url.Values{
				"jql":        {jqlStr},
				"maxResults": {strconv.Itoa(pageSize)},
				"fields":     {defaultSearchFields + ",attachment"},
			}
			if nextPageToken != "" {
				params.Set("nextPageToken", nextPageToken)
			}

			data, err := c.Get(context.Background(), "rest/api/3/search/jql", params)
			if err != nil {
				return fmt.Errorf("search page: %w", err)
			}

			var searchResp struct {
				Issues        []json.RawMessage `json:"issues"`
				Total         int               `json:"total"`
				NextPageToken string            `json:"nextPageToken"`
			}
			if err := json.Unmarshal(data, &searchResp); err != nil {
				return fmt.Errorf("parse response: %w", err)
			}

			if totalExported == 0 && searchResp.Total > 0 {
				fmt.Fprintf(os.Stderr, "export: %d total issues found\n", searchResp.Total)
			}

			for _, raw := range searchResp.Issues {
				flat := flattenIssue(raw)
				if flat == nil {
					continue
				}

				// Convert description to markdown
				if desc, ok := flat["description"].(json.RawMessage); ok {
					flat["description"] = adf.ToMarkdownFromJSON(desc)
				}

				// Extract attachment metadata before removing from flat output
				var attachments []attachmentMeta
				if includes["attachments"] {
					attachments = extractAttachments(raw)
				}

				key, _ := flat["key"].(string)

				ei := exportedIssue{
					key:         key,
					attachments: attachments,
				}
				allIssues = append(allIssues, ei)

				// Write to JSONL
				line, _ := json.Marshal(flat)
				issuesFile.Write(line)
				issuesFile.WriteString("\n")
				totalExported++
			}

			if searchResp.Total > 0 {
				fmt.Fprintf(os.Stderr, "export: %d/%d issues exported\r", totalExported, searchResp.Total)
			} else {
				fmt.Fprintf(os.Stderr, "export: %d issues exported\r", totalExported)
			}

			if searchResp.NextPageToken == "" || len(searchResp.Issues) == 0 {
				break
			}
			nextPageToken = searchResp.NextPageToken
		}

		fmt.Fprintf(os.Stderr, "\nexport: %d issues written to issues.jsonl\n", totalExported)

		// Phase 2: Export comments for every issue, whatever its status
		failedComments := 0
		if includes["comments"] {
			commentsDir := filepath.Join(exportOutput, "comments")
			if err := os.MkdirAll(commentsDir, 0755); err != nil {
				return fmt.Errorf("create comments dir: %w", err)
			}

			withComments := 0
			commentCount := 0
			for _, ei := range allIssues {
				comments, err := fetchAllComments(cmd.Context(), c, ei.key)
				if err != nil {
					failedComments++
					fmt.Fprintf(os.Stderr, "export: comments for %s FAILED: %v\n", ei.key, err)
					continue
				}
				if len(comments) == 0 {
					continue
				}

				out, _ := json.MarshalIndent(comments, "", "  ")
				outPath := filepath.Join(commentsDir, ei.key+".json")
				if err := os.WriteFile(outPath, out, 0644); err != nil {
					failedComments++
					fmt.Fprintf(os.Stderr, "export: write %s FAILED: %v\n", outPath, err)
					continue
				}
				withComments++
				commentCount += len(comments)
			}
			fmt.Fprintf(os.Stderr, "export: %d comments from %d of %d issues (open and closed), %d failed\n",
				commentCount, withComments, len(allIssues), failedComments)
		}

		// Phase 3: Write attachment metadata
		if includes["attachments"] {
			var allAttachments []map[string]any
			for _, ei := range allIssues {
				names := attachmentFileNames(ei.attachments)
				for i, att := range ei.attachments {
					meta := map[string]any{
						"issueKey": ei.key,
						"id":       att.id,
						"filename": names[i],
						"size":     att.size,
						"mimeType": att.mimeType,
						"content":  att.contentURL,
						"author":   att.author,
						"created":  att.created,
					}
					if names[i] != att.filename {
						meta["originalFilename"] = att.filename
					}
					allAttachments = append(allAttachments, meta)
				}
			}

			out, _ := json.MarshalIndent(allAttachments, "", "  ")
			outPath := filepath.Join(exportOutput, "attachments.json")
			if err := os.WriteFile(outPath, out, 0644); err != nil {
				return fmt.Errorf("write attachments.json: %w", err)
			}
			fmt.Fprintf(os.Stderr, "export: %d attachments across %d issues\n",
				len(allAttachments), countIssuesWithAttachments(allIssues))

			// Phase 3b (optional): download binary content of every attachment.
			if exportDownloadAttachments {
				attachRoot := filepath.Join(exportOutput, "attachments")
				if err := os.MkdirAll(attachRoot, 0o755); err != nil {
					return fmt.Errorf("create attachments dir: %w", err)
				}

				totalAtt := len(allAttachments)
				downloaded := 0
				skipped := 0
				failed := 0
				idx := 0
				for _, ei := range allIssues {
					if len(ei.attachments) == 0 {
						continue
					}
					issueDir := filepath.Join(attachRoot, ei.key)
					if err := os.MkdirAll(issueDir, 0o755); err != nil {
						return fmt.Errorf("create issue attachment dir %s: %w", ei.key, err)
					}
					names := attachmentFileNames(ei.attachments)
					for i, att := range ei.attachments {
						idx++
						outPath := filepath.Join(issueDir, names[i])

						// Idempotent skip.
						if info, err := os.Stat(outPath); err == nil && info.Size() > 0 {
							skipped++
							continue
						}

						body, derr := c.GetBinary(context.Background(), "rest/api/3/attachment/content/"+att.id, nil)
						if derr != nil {
							failed++
							fmt.Fprintf(os.Stderr, "export: [%d/%d] %s/%s FAILED: %v\n", idx, totalAtt, ei.key, att.filename, derr)
							continue
						}
						if err := os.WriteFile(outPath, body, 0o644); err != nil {
							failed++
							fmt.Fprintf(os.Stderr, "export: [%d/%d] %s/%s FAILED to write: %v\n", idx, totalAtt, ei.key, att.filename, err)
							continue
						}
						downloaded++
						fmt.Fprintf(os.Stderr, "export: [%d/%d] %s/%s (%d KB)\n", idx, totalAtt, ei.key, att.filename, len(body)/1024)
					}
				}
				fmt.Fprintf(os.Stderr, "export: attachments → %d downloaded, %d skipped, %d failed (total %d) in %s\n",
					downloaded, skipped, failed, totalAtt, attachRoot)
				if failed > 0 {
					return fmt.Errorf("%d of %d attachment downloads failed", failed, totalAtt)
				}
			}
		}

		if failedComments > 0 {
			return fmt.Errorf("comments of %d issues could not be exported", failedComments)
		}

		fmt.Fprintf(os.Stderr, "export: done. Output in %s\n", exportOutput)
		return nil
	},
}

// commentsPageSize is the page size requested from Jira (its default is also 100).
const commentsPageSize = 100

// fetchAllComments reads every page of an issue's comments, with bodies as markdown.
func fetchAllComments(ctx context.Context, c *client.Client, key string) ([]map[string]any, error) {
	var comments []map[string]any
	for startAt := 0; ; {
		data, err := c.Get(ctx, "rest/api/3/issue/"+key+"/comment", url.Values{
			"startAt":    {strconv.Itoa(startAt)},
			"maxResults": {strconv.Itoa(commentsPageSize)},
		})
		if err != nil {
			return nil, err
		}

		var page struct {
			Comments []struct {
				ID     string          `json:"id"`
				Body   json.RawMessage `json:"body"`
				Author struct {
					DisplayName string `json:"displayName"`
				} `json:"author"`
				Created string `json:"created"`
				Updated string `json:"updated"`
			} `json:"comments"`
			Total int `json:"total"`
		}
		if err := json.Unmarshal(data, &page); err != nil {
			return nil, fmt.Errorf("parse comments: %w", err)
		}

		for _, cm := range page.Comments {
			comments = append(comments, map[string]any{
				"id":      cm.ID,
				"author":  cm.Author.DisplayName,
				"body":    adf.ToMarkdownFromJSON(cm.Body),
				"created": cm.Created,
				"updated": cm.Updated,
			})
		}

		startAt += len(page.Comments)
		if startAt >= page.Total {
			return comments, nil
		}
		if len(page.Comments) == 0 {
			return nil, fmt.Errorf("got %d of %d comments", startAt, page.Total)
		}
	}
}

// attachmentFileNames returns the name each attachment is saved under. Jira allows
// several attachments with the same name on one issue (pasted screenshots are all
// "image.png"): the first keeps its name, the others get their id as a prefix. Names
// are compared without case, because macOS and Windows filesystems do the same.
func attachmentFileNames(atts []attachmentMeta) []string {
	used := map[string]bool{}
	names := make([]string, len(atts))
	for i, a := range atts {
		name := a.filename
		if used[strings.ToLower(name)] {
			name = a.id + "-" + a.filename
		}
		used[strings.ToLower(name)] = true
		names[i] = name
	}
	return names
}

type exportedIssue struct {
	key         string
	attachments []attachmentMeta
}

type attachmentMeta struct {
	id         string
	filename   string
	size       int64
	mimeType   string
	contentURL string
	author     string
	created    string
}

func extractAttachments(raw json.RawMessage) []attachmentMeta {
	var issue struct {
		Fields struct {
			Attachment []struct {
				ID       string                       `json:"id"`
				Filename string                       `json:"filename"`
				Size     int64                        `json:"size"`
				MimeType string                       `json:"mimeType"`
				Content  string                       `json:"content"`
				Created  string                       `json:"created"`
				Author   struct{ DisplayName string } `json:"author"`
			} `json:"attachment"`
		} `json:"fields"`
	}
	if json.Unmarshal(raw, &issue) != nil {
		return nil
	}
	var metas []attachmentMeta
	for _, a := range issue.Fields.Attachment {
		metas = append(metas, attachmentMeta{
			id:         a.ID,
			filename:   a.Filename,
			size:       a.Size,
			mimeType:   a.MimeType,
			contentURL: a.Content,
			author:     a.Author.DisplayName,
			created:    a.Created,
		})
	}
	return metas
}

func countIssuesWithAttachments(issues []exportedIssue) int {
	count := 0
	for _, ei := range issues {
		if len(ei.attachments) > 0 {
			count++
		}
	}
	return count
}

func parseIncludes(s string) map[string]bool {
	m := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		m[strings.TrimSpace(part)] = true
	}
	return m
}
