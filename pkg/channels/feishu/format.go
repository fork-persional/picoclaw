package feishu

import (
	"encoding/json"
	"regexp"
	"strings"
)

var (
	feishuHeadingRe = regexp.MustCompile(`(?m)^(#{1,6})\s+(.+?)\s*$`)
	feishuBoldRe    = regexp.MustCompile(`\*\*([^\n*]+?)\*\*`)
	feishuUndRe     = regexp.MustCompile(`__([^\n_]+?)__`)
	feishuLinkRe    = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^\s)]+)\)`)
)

// detectCardTemplate picks a Feishu header color matching message semantics.
func detectCardTemplate(firstLine string) string {
	low := strings.ToLower(firstLine)
	switch {
	case strings.Contains(low, "❌") || strings.Contains(low, "lỗi") || strings.Contains(low, "thất bại") || strings.Contains(low, "nghiêm trọng"):
		return "red"
	case strings.Contains(low, "⚠️") || strings.Contains(low, "cảnh báo") || strings.Contains(low, "xác nhận"):
		return "orange"
	case strings.Contains(low, "✅") || strings.Contains(low, "thành công") || strings.Contains(low, "hoàn tất"):
		return "green"
	default:
		return "blue"
	}
}

// buildStyledCard wraps markdown content into a styled Feishu Card JSON 2.0
// with colored header, clean markdown body, divider, and optional note footer.
func buildStyledCard(content string) (string, error) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return buildMarkdownCard(content)
	}

	var headerTitle string
	body := trimmed
	if idx := strings.Index(trimmed, "\n"); idx > 0 {
		first := strings.TrimSpace(trimmed[:idx])
		rest := strings.TrimSpace(trimmed[idx+1:])
		if rest != "" {
			if m := feishuHeadingRe.FindStringSubmatch(first); len(m) == 3 && len([]rune(m[2])) <= 120 {
				headerTitle = strings.TrimSpace(m[2])
				body = rest
			} else if strings.HasPrefix(first, "**") && strings.HasSuffix(first, "**") && len([]rune(first)) <= 120 && !strings.Contains(first[2:len(first)-2], "**") {
				headerTitle = strings.TrimSpace(first[2 : len(first)-2])
				body = rest
			}
		}
	}

	// Pull trailing blockquote lines into a subtle footer element.
	var footerLines []string
	bodyLines := strings.Split(body, "\n")
	for len(bodyLines) > 0 {
		last := strings.TrimSpace(bodyLines[len(bodyLines)-1])
		if strings.HasPrefix(last, ">") {
			footerLines = append([]string{strings.TrimSpace(strings.TrimPrefix(last, ">"))}, footerLines...)
			bodyLines = bodyLines[:len(bodyLines)-1]
		} else {
			break
		}
	}
	body = strings.TrimSpace(strings.Join(bodyLines, "\n"))
	if body == "" {
		body = trimmed
		footerLines = nil
	}

	elements := []map[string]any{
		{
			"tag":     "markdown",
			"content": body,
		},
	}
	if len(footerLines) > 0 {
		elements = append(elements,
			map[string]any{"tag": "hr"},
			map[string]any{
				"tag":       "markdown",
				"content":   strings.Join(footerLines, " · "),
				"text_size": "notation",
			},
		)
	}

	card := map[string]any{
		"schema": "2.0",
		"body": map[string]any{
			"elements": elements,
		},
	}
	if headerTitle != "" {
		card["header"] = map[string]any{
			"template": detectCardTemplate(headerTitle),
			"title": map[string]any{
				"tag":     "plain_text",
				"content": headerTitle,
			},
		}
	}
	data, err := json.Marshal(card)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// stripMarkdownForPlainText cleans markdown markers (**, ###, [label](url))
// so plain-text fallback messages in Lark never expose raw formatting tokens.
func stripMarkdownForPlainText(input string) string {
	s := feishuLinkRe.ReplaceAllString(input, "$1: $2")
	s = feishuHeadingRe.ReplaceAllString(s, "$2")
	s = feishuBoldRe.ReplaceAllString(s, "$1")
	s = feishuUndRe.ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	return strings.TrimSpace(s)
}
