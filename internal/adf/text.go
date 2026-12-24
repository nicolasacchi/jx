package adf

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// PlainText returns the text of an ADF document without formatting marks: one line
// per block, at any depth. List items start with "- " or their number, and table
// cells are separated by " | ". A plain JSON string is returned as it is.
func PlainText(raw json.RawMessage) string {
	var doc Node
	if err := json.Unmarshal(raw, &doc); err != nil {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		return ""
	}
	return strings.Join(plainLines(doc), "\n")
}

func plainLines(node Node) []string {
	children := getContent(node)
	typ, _ := node["type"].(string)
	switch typ {
	case "bulletList", "orderedList":
		var lines []string
		for i, item := range children {
			prefix := "- "
			if typ == "orderedList" {
				prefix = strconv.Itoa(getAttrInt(node, "order", 1)+i) + ". "
			}
			for j, line := range plainLines(item) {
				if j > 0 {
					prefix = "  "
				}
				lines = append(lines, prefix+line)
			}
		}
		return lines
	case "tableRow":
		cells := make([]string, len(children))
		for i, cell := range children {
			cells[i] = strings.Join(plainLines(cell), " ")
		}
		return []string{strings.Join(cells, " | ")}
	}

	// Consecutive inline children make one line; every block starts a new one.
	var lines []string
	var inline strings.Builder
	flush := func() {
		if inline.Len() > 0 {
			lines = append(lines, strings.Split(inline.String(), "\n")...)
			inline.Reset()
		}
	}
	if len(children) == 0 {
		inline.WriteString(leafText(node))
	}
	for _, child := range children {
		if len(getContent(child)) == 0 && !isBlock(child) {
			inline.WriteString(leafText(child))
			continue
		}
		flush()
		lines = append(lines, plainLines(child)...)
	}
	flush()
	return lines
}

// isBlock tells the blocks without content from the inline nodes.
func isBlock(node Node) bool {
	switch node["type"] {
	case "paragraph", "heading", "codeBlock", "rule", "media", "blockCard", "embedCard", "extension":
		return true
	}
	return false
}

// leafText returns the text that a node without content stands for. Mentions,
// statuses, emojis, dates and links to pages keep it in their attributes.
func leafText(node Node) string {
	if text, _ := node["text"].(string); text != "" {
		return text
	}
	switch node["type"] {
	case "hardBreak":
		return "\n"
	case "media", "mediaInline":
		if alt := getAttrString(node, "alt"); alt != "" {
			return "[" + alt + "]"
		}
		return "[attachment]"
	case "date":
		ts := getAttrString(node, "timestamp")
		if ms, err := strconv.ParseInt(ts, 10, 64); err == nil {
			return time.UnixMilli(ms).UTC().Format("2006-01-02")
		}
		return ts
	}
	for _, key := range []string{"text", "url", "shortName"} {
		if s := getAttrString(node, key); s != "" {
			return s
		}
	}
	if attrs, ok := node["attrs"].(map[string]any); ok && node["type"] == "mention" && attrs["id"] != nil {
		return fmt.Sprintf("@%v", attrs["id"])
	}
	return ""
}
