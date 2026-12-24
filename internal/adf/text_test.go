package adf

import (
	"encoding/json"
	"testing"
)

func TestPlainText(t *testing.T) {
	for name, tt := range map[string]struct{ content, want string }{
		"marks make one line": {`{"type":"paragraph","content":[{"type":"text","text":"a "},{"type":"text","text":"b","marks":[{"type":"strong"}]},{"type":"text","text":" c"}]}`, "a b c"},
		"hard break":          {`{"type":"paragraph","content":[{"type":"text","text":"a"},{"type":"hardBreak"},{"type":"text","text":"b"}]}`, "a\nb"},
		"nested lists": {`{"type":"orderedList","attrs":{"order":3},"content":[{"type":"listItem","content":[
			{"type":"paragraph","content":[{"type":"text","text":"a"}]},
			{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"b"}]}]}]}]}]}`, "3. a\n  - b"},
		"quote and panel": {`{"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"q"}]}]},
			{"type":"panel","content":[{"type":"paragraph","content":[{"type":"text","text":"p"}]}]}`, "q\np"},
		"table": {`{"type":"table","content":[{"type":"tableRow","content":[
			{"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"h1"}]}]},
			{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"c1"}]},{"type":"paragraph","content":[{"type":"text","text":"c2"}]}]}]}]}`, "h1 | c1 c2"},
		"task list": {`{"type":"taskList","content":[{"type":"taskItem","content":[{"type":"text","text":"do it"}]}]}`, "do it"},
		"text in attributes": {`{"type":"paragraph","content":[{"type":"mention","attrs":{"id":"1","text":"@Ada"}},{"type":"text","text":" "},
			{"type":"status","attrs":{"text":"DONE"}},{"type":"text","text":" "},{"type":"date","attrs":{"timestamp":"1767225600000"}},
			{"type":"text","text":" "},{"type":"inlineCard","attrs":{"url":"https://example.com"}},{"type":"mention"}]}`, "@Ada DONE 2026-01-01 https://example.com"},
		"media": {`{"type":"mediaSingle","content":[{"type":"media","attrs":{"alt":"shot.png"}}]}`, "[shot.png]"},
	} {
		t.Run(name, func(t *testing.T) {
			raw := json.RawMessage(`{"type":"doc","version":1,"content":[` + tt.content + `]}`)
			if got := PlainText(raw); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
	if got := PlainText(json.RawMessage(`"plain"`)); got != "plain" {
		t.Errorf("string = %q", got)
	}
	if got := PlainText(json.RawMessage(`null`)); got != "" {
		t.Errorf("null = %q", got)
	}
}

// The export converts comments to markdown: these nodes used to disappear, and a
// mention without attributes made it panic.
func TestToMarkdownKeepsTextInAttributes(t *testing.T) {
	got := ToMarkdownFromJSON(json.RawMessage(`{"type":"doc","version":1,"content":[
		{"type":"paragraph","content":[{"type":"status","attrs":{"text":"DONE"}},{"type":"mention"},{"type":"emoji","attrs":{"shortName":":ok:"}}]},
		{"type":"blockCard","attrs":{"url":"https://example.com"}}]}`))
	if want := "DONE:ok:\n\nhttps://example.com"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
