# CLAUDE.md — jx

Go CLI for Jira Cloud. Single binary, JSON output, API token auth. 28 command groups, markdown→ADF converter, flag-based JQL builder, parallel health snapshots. Designed for AI agent integration.

**API**: Jira REST API v3 + Jira Software REST API. Base URL from config: `https://{instance}.atlassian.net`.

## Authentication

Resolution order (first non-empty wins):

1. `--email` / `--token` / `--server` flags
2. `JIRA_EMAIL` / `JIRA_API_TOKEN` / `JIRA_SERVER` env vars
3. `~/.config/jx/config.toml` — project from `--project` flag, then `default_project`

A config file that is there but cannot be parsed, and a `--project` that is not in it, are errors even when the environment has credentials: going on would use another account. The error names the line and never quotes the file. `config add/remove/use` never write over a file they could not read, and write through a temporary file and rename, mode 0600 (`clicore/config`).

### Multi-project config

```toml
default_project = "production"

[projects.production]
email = "you@example.com"
token = "ATATT3xFfGF0..."
server = "https://example.atlassian.net"
```

## Global Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--email` | — | JIRA_EMAIL override |
| `--token` | — | JIRA_API_TOKEN override |
| `--server` | — | JIRA_SERVER override |
| `--project` | — | Named project from config |
| `--json` | false | Force JSON output |
| `--jq` | — | gjson path filter |
| `--limit` | 50 | Max results, over as many pages as needed. `0` = all. When the limit cuts a list, stderr says so. `comments list`, `labels list`, `worklogs list` and `bulk` take everything unless `--limit` is given |
| `--verbose` | false | Print request/response to stderr |
| `--quiet` | false | Suppress non-error output |

## Commands

### issues

```bash
jx issues list --project PROJ --status "In Progress" --limit 10
jx issues list --project PROJ --sprint current --type Story
jx issues list --project PROJ --component Backend --resolution unresolved
jx issues get PROJ-126
jx issues get PROJ-126 --jq '{key:key,status:status,sprint:sprint,storyPoints:storyPoints}'
jx issues create --project PROJ --type Story --summary "Title" --description-file desc.md
jx issues create --project PROJ --type Sub-task --parent PROJ-127 --summary "Phase 1"
jx issues create --project PROJ --summary "Title" --assignee "Ada Example"   # account ID, exact name or email, or me
jx issues edit PROJ-126 --summary "New title" --description-file desc.md
jx issues delete PROJ-126
jx issues assign PROJ-126 --user ACCOUNT_ID
jx issues assign PROJ-126 --unassign
jx issues changelog PROJ-126 --limit 10
```

**API**: `GET /rest/api/3/search/jql` (list), `GET /rest/api/3/issue/{key}` (get), `POST /rest/api/3/issue` (create), `PUT /rest/api/3/issue/{key}` (edit), `DELETE /rest/api/3/issue/{key}` (delete), `GET /rest/api/3/issue/{key}/changelog` (changelog)

`issues create --assignee`: an account ID is used as it is; `me` is resolved with `/myself`; anything else is looked up with `GET /rest/api/3/user/assignable/search` and must be the exact display name or email of one user. Otherwise nothing is created and the error lists the candidates.

**issues list flags:**

| Flag | Default | Description |
|------|---------|-------------|
| `--project` | — | Filter by project key |
| `--status` | — | Filter by status |
| `--type` | — | Filter by issue type |
| `--assignee` | — | Filter by assignee ('me', 'unassigned', or name) |
| `--updated` | — | Updated since (e.g., -7d) |
| `--labels` | — | Filter by labels (comma-separated) |
| `--priority` | — | Filter by priority |
| `--parent` | — | Filter by parent key |
| `--sprint` | — | Filter by sprint (current, closed, future, or name) |
| `--component` | — | Filter by component |
| `--version` | — | Filter by fix version |
| `--epic` | — | Filter by epic key |
| `--resolution` | — | Filter by resolution (or 'unresolved') |
| `--order-by` | `updated DESC` | ORDER BY clause |

**Flattened issue fields** (always returned in JSON):

key, id, self, summary, status, type, priority, assignee, reporter, parent, resolution, duedate, created, updated, labels, fixVersions, affectedVersions, components, links, subtasks, timeTracking, votes, watches, sprint, storyPoints, epicLink, flagged, description

`sprint`, `storyPoints`, `epicLink` and `flagged` come from fixed custom field ids (10020, 10028, 10014, 10021), which differ between Jira sites. A field with another type than expected is left out; the issue is always listed. `jx fields list --custom` shows the ids of a site.

### comments

```bash
jx comments list PROJ-126
jx comments add PROJ-126 --body "Simple text"
jx comments add PROJ-126 --file comment.md          # Markdown → ADF
jx comments add PROJ-126 --adf-file raw.json         # Raw ADF JSON
jx comments edit COMMENT_ID --issue PROJ-126 --body "Updated"
jx comments delete COMMENT_ID --issue PROJ-126
```

**API**: `GET/POST /rest/api/3/issue/{key}/comment`, `PUT/DELETE .../comment/{id}`

`list` reads every page. `body` is plain text, one line per block: lists keep `- ` or their number, table cells are separated by ` | `.

### search

```bash
jx search "project = PROJ AND status = 'In Progress'"
jx search --project PROJ --status "In Progress" --updated -7d
jx search --project PROJ --sprint current --component Backend
jx search --text "login error" --project PROJ
```

Supports all `issues list` flags plus `--created`, `--text`, `--due-before`, `--due-after`.

### transitions

```bash
jx transitions list PROJ-126
jx transitions move PROJ-126 "In Progress"
jx transitions move PROJ-126 Done --comment "Shipped in PR #1234"
```

### context

```bash
jx context add PROJ-126 --file context.md
```

Posts: italic intro paragraph + code block with the file content. ADF-native.

### overview

```bash
jx overview --project PROJ
```

Parallel fetch: issues updated in 24h (by status), blocked count, in-progress count. The counts are exact (every page is read). When a part fails, the output has `issues_24h_error`, `blocked_error` or `in_progress_error` in its place and the exit code is not 0.

### sprints

```bash
jx sprints list --board 1
jx sprints active --board 1
jx sprints get 123
jx sprints issues 123
jx sprints create --board 1 --name "Sprint 1" --start 2030-01-07T09:00:00Z --end 2030-01-21T09:00:00Z
jx sprints start SPRINT_ID
jx sprints close SPRINT_ID
```

**API**: `GET/POST /rest/agile/1.0/sprint`, `GET /rest/agile/1.0/board/{id}/sprint`, `GET /rest/software/1.0/sprint/{id}/issue` (issues)

`start` and `close` use `POST /rest/agile/1.0/sprint/{id}`, the partial update. Never `PUT` there: it is a full update and sets to null every field that is not in the request. Jira starts only a future sprint with both dates, and closes only an active one.

### boards

```bash
jx boards list --project PROJ
jx boards get 1
jx boards config 1
```

### epics

```bash
jx epics list --project PROJ
jx epics get PROJ-100
jx epics issues PROJ-100
```

### versions

```bash
jx versions list --project PROJ
jx versions get VERSION_ID
jx versions create --project PROJ --name "v2.1" --release-date 2030-01-15
jx versions release VERSION_ID
jx versions delete VERSION_ID
```

### components

```bash
jx components list --project PROJ
jx components create --project PROJ --name "Backend"
jx components delete COMPONENT_ID
```

### statuses

```bash
jx statuses list
jx statuses list --project PROJ
```

### filters

```bash
jx filters list
jx filters get FILTER_ID
jx filters create --name "Blocked issues" --jql "project = PROJ AND status = Blocked"
jx filters delete FILTER_ID
```

### permissions

```bash
jx permissions mine --project PROJ
jx permissions check --project PROJ --permission EDIT_ISSUES
```

### remote-links

```bash
jx remote-links list PROJ-126
jx remote-links create PROJ-126 --url "https://github.com/.../pull/1234" --title "PR #1234"
jx remote-links delete PROJ-126 LINK_ID
```

### backlog

```bash
jx backlog move PROJ-126,PROJ-127
jx backlog move-to-sprint 123 PROJ-126,PROJ-127
```

### votes, properties, worklogs, watchers, attachments, links

```bash
jx votes list PROJ-126
jx votes add PROJ-126
jx properties list PROJ-126
jx properties set PROJ-126 --key "deploy.status" --value '{"env":"prod"}'
jx worklogs add PROJ-126 --time 2h --comment "Code review"
jx watchers list PROJ-126
jx attachments list PROJ-126
jx attachments add PROJ-126 --file screenshot.png
jx attachments get 12345 --output ./downloads/                    # download single binary by ID
jx attachments download-all PROJ-126 --output ./attachments/      # download every attachment into per-issue subdir
jx links create PROJ-126 PROJ-125 --type "is blocked by"
```

`attachments get` / `download-all` skip files that already exist on disk with the size of the attachment (idempotent re-runs). When the name is taken by another attachment, the file is saved as `<attachment id>-<filename>`. They use a separate 5-minute HTTP timeout for binary content (the standard 30 s API timeout would cut off large videos/archives).

### service-desk

```bash
jx service-desk list --project DESK --updated -2d
jx sd list --project DESK --type Bug
jx sd create --project DESK --summary "App crashes on login" --description-file bug.md
```

### bulk

```bash
jx bulk edit --jql "project = PROJ AND sprint = 42" --set-labels "v2.1"
jx bulk move --jql "project = PROJ AND status = 'Code Review'" --status Done
jx bulk edit --jql "project = PROJ AND sprint = 42" --set-labels "v2.1" --limit 5   # only the first 5
```

Every match is read first, over all pages, then written. There is no confirmation: try the JQL with `jx search` before. A failed issue (also one without a transition to the status) does not stop the others; the exit code is then that of the last failure.

### audit, projects, users, fields, labels, open, config

```bash
jx audit list --from 2030-01-01
jx projects list
jx users me
jx fields list --custom --search "story"
jx labels list
jx open PROJ-126
jx config add production --email user@example.com --token TOKEN --server https://...
```

### export (migration bulk extract)

```bash
jx export --project PROJ --output ./proj-export/                                  # all issues
jx export --project PROJ --updated -180d --output ./proj-export/                  # recent only
jx export --project OPS --updated -90d --output ./ops-export/ --include comments
jx export --project PROJ --output ./proj-export/ --download-attachments           # also fetch binaries
```

Produces:

- `<output>/issues.jsonl` — flattened issues, one per line, descriptions converted ADF→markdown
- `<output>/comments/<KEY>.json` — all comments per issue, open and closed (no file when an issue has none). Exits non-zero if any issue's comments could not be read
- `<output>/attachments.json` — attachment metadata for all issues (filename, size, content URL, author, created)
- `<output>/attachments/<KEY>/<filename>` — raw binaries (only with `--download-attachments`)

`--include` defaults to `comments,attachments`. Use `--include comments` to skip attachments metadata, `--include attachments` to skip comments. When an issue has several attachments with the same name, the first keeps it and the others are saved (and listed in `attachments.json`) as `<attachment id>-<filename>`, with the Jira name in `originalFilename`. `--download-attachments` is idempotent — existing files are skipped on re-run, and downloads use the 5-minute binary client timeout.

## Markdown → ADF Converter

`internal/adf/markdown.go` converts a subset of markdown to Jira's Atlassian Document Format:

| Markdown | ADF Node |
|----------|----------|
| `# Heading` (1-6) | heading |
| Paragraphs | paragraph |
| ` ``` ` code blocks | codeBlock (with language) |
| `- item` / `* item` | bulletList |
| `1. item` | orderedList |
| `**bold**` | text + strong mark |
| `*italic*` | text + em mark |
| `` `code` `` | text + code mark |
| `[text](url)` | text + link mark |
| `> quote` | blockquote |
| `---` | rule |

## JQL Builder

`internal/jql/builder.go` constructs JQL from structured inputs:

```go
q := jql.New().
    Project("PROJ").
    Status("In Progress").
    Sprint("current").
    Component("Backend").
    OrderBy("updated", "DESC").
    Build()
// → project = PROJ AND status = "In Progress" AND sprint in openSprints() AND component = "Backend" ORDER BY updated DESC
```

## Output

- **TTY**: Tables (go-pretty) for commands with table definitions, JSON otherwise
- **Piped**: Always JSON
- `--json`: Force JSON on TTY
- `--jq`: gjson filter (NOT jq syntax). Array: `#.field`. Object: `#.{a:a,b:b}`

### Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Success |
| 1 | API/network error, wrong usage, incomplete `overview` |
| 3 | Auth error (401/403) |
| 4 | Not found (404) |

## Architecture

```
cmd/jx/main.go              Entry point, version injection, exit codes
internal/
  client/client.go           HTTP client, Basic Auth, retries, dual API
  client/errors.go           APIError with ExitCode(), hints
  commands/root.go           Root command, global flags, getClient()
  commands/*.go              One file per command group
  commands/paging.go         Paging and the notes on cut lists: use fetchList / searchIssues for every list
  config/config.go           TOML config, multi-project, credential resolution
  output/output.go           JSON/table dispatcher, TTY detection
  output/table.go            go-pretty table rendering, column definitions
  output/filter.go           gjson --jq filter
  adf/adf.go                 Fluent ADF document builder
  adf/markdown.go            Markdown → ADF converter, and back
  adf/text.go                ADF → plain text
  adf/adf_test.go            Builder + converter tests
  jql/builder.go             Fluent JQL builder from flags
  jql/builder_test.go        JQL builder tests
```

## HTTP Client

- **Auth**: Basic Auth (base64 email:token)
- **Base URL**: `{server}/rest/api/3/` (Platform) or `{server}/rest/agile/1.0/` (Software)
- **Timeout**: 30s per request
- **Retries**: Max 3 on 429 (rate limit), exponential backoff (1s, 2s, 4s)
- **Error parsing**: Handles Jira's `{errorMessages: [...], errors: {...}}` format

## Adding a New Command Group

1. Create `internal/commands/{resource}.go`
2. Follow the pattern in `issues.go` or `comments.go`
3. Register parent command in `init()`: `rootCmd.AddCommand({resource}Cmd)`
4. Add table columns in `internal/output/table.go`
5. Lists: `printIssues` / `searchIssues` (token pages) or `printList` / `fetchList` (offset pages); decode rows with `decodeLoose`, so an odd field never hides a row
6. Test against the fake server in `run_test.go`, never a real Jira
