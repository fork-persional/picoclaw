package slack

import (
	"regexp"
	"strings"

	"github.com/slack-go/slack"
)

const slackMaxSectionChars = 2800

var (
	mdHeadingRe  = regexp.MustCompile(`(?m)^(#{1,6})\s+(.+?)\s*$`)
	mdBoldStarRe = regexp.MustCompile(`\*\*([^\n*]+?)\*\*`)
	mdBoldUndRe  = regexp.MustCompile(`__([^\n_]+?)__`)
	mdLinkRe     = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^\s)]+)\)`)
	mdBulletRe   = regexp.MustCompile(`(?m)^([ \t]*)[-*]\s+`)
	mdHRRe       = regexp.MustCompile(`(?m)^\s*([-*_]){3,}\s*$`)
)

// markdownToSlackMrkdwn converts CommonMark into Slack mrkdwn while preserving fenced code blocks
// and inline code spans so literal "**", "###", and "[label](url)" never leak to Slack users.
func markdownToSlackMrkdwn(input string) string {
	if strings.TrimSpace(input) == "" {
		return ""
	}
	// Preserve fenced code blocks using placeholders.
	var codeBlocks []string
	var out strings.Builder
	lines := strings.Split(input, "\n")
	inFence := false
	var fenceBuf []string
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			if !inFence {
				inFence = true
				fenceBuf = []string{line}
			} else {
				fenceBuf = append(fenceBuf, line)
				placeholder := "\x00CB" + string(rune('A'+len(codeBlocks)%26)) + "\x00"
				// Use indexed marker safe for >26 blocks.
				placeholder = codeBlockPlaceholder(len(codeBlocks))
				codeBlocks = append(codeBlocks, strings.Join(fenceBuf, "\n"))
				out.WriteString(placeholder + "\n")
				inFence = false
				fenceBuf = nil
			}
			continue
		}
		if inFence {
			fenceBuf = append(fenceBuf, line)
			continue
		}
		out.WriteString(line + "\n")
	}
	if inFence && len(fenceBuf) > 0 {
		out.WriteString(strings.Join(fenceBuf, "\n"))
	}
	text := strings.TrimRight(out.String(), "\n")

	// Transform markdown outside inline `code` spans.
	segments := strings.Split(text, "`")
	for i := 0; i < len(segments); i += 2 {
		seg := segments[i]
		seg = mdLinkRe.ReplaceAllString(seg, "<$2|$1>")
		seg = mdHeadingRe.ReplaceAllString(seg, "*$2*")
		seg = mdBoldStarRe.ReplaceAllString(seg, "*$1*")
		seg = mdBoldUndRe.ReplaceAllString(seg, "*$1*")
		seg = mdBulletRe.ReplaceAllString(seg, "${1}• ")
		// Remove unmatched stray "**" left by partial LLM output.
		seg = strings.ReplaceAll(seg, "**", "")
		segments[i] = seg
	}
	converted := strings.Join(segments, "`")

	for i, blk := range codeBlocks {
		converted = strings.Replace(converted, codeBlockPlaceholder(i), blk, 1)
	}
	return converted
}

func codeBlockPlaceholder(i int) string {
	return "\x00SLACKCB_" + itoaSimple(i) + "\x00"
}

func itoaSimple(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	pos := len(buf)
	for n > 0 {
		pos--
		buf[pos] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[pos:])
}

// buildSlackRichBlocks transforms markdown content into clean Slack Block Kit blocks.
func buildSlackRichBlocks(rawContent string) ([]slack.Block, string) {
	mrkdwn := markdownToSlackMrkdwn(rawContent)
	if strings.TrimSpace(mrkdwn) == "" {
		return nil, ""
	}
	plainFallback := strings.ReplaceAll(mrkdwn, "**", "")
	var blocks []slack.Block

	// Split by horizontal rules into separate sections with dividers.
	parts := mdHRRe.Split(mrkdwn, -1)
	for pi, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		if pi > 0 && len(blocks) > 0 && len(blocks) < 48 {
			blocks = append(blocks, slack.NewDividerBlock())
		}

		// Extract a leading short bold/heading line as header block on the very first part.
		if len(blocks) == 0 {
			if idx := strings.Index(trimmed, "\n"); idx > 0 {
				first := strings.TrimSpace(trimmed[:idx])
				rest := strings.TrimSpace(trimmed[idx+1:])
				if strings.HasPrefix(first, "*") && strings.HasSuffix(first, "*") && len([]rune(first)) <= 140 && !strings.Contains(first[1:len(first)-1], "*") {
					headerText := strings.TrimSpace(strings.Trim(first, "*"))
					if headerText != "" && rest != "" {
						blocks = append(blocks, slack.NewHeaderBlock(slack.NewTextBlockObject(slack.PlainTextType, truncateRunes(headerText, 145), false, false)))
						trimmed = rest
					}
				}
			}
		}

		// Split trailing blockquote note lines into a compact context footer.
		var footerLines []string
		bodyLines := strings.Split(trimmed, "\n")
		for len(bodyLines) > 0 {
			last := strings.TrimSpace(bodyLines[len(bodyLines)-1])
			if strings.HasPrefix(last, ">") {
				footerLines = append([]string{strings.TrimSpace(strings.TrimPrefix(last, ">"))}, footerLines...)
				bodyLines = bodyLines[:len(bodyLines)-1]
			} else {
				break
			}
		}
		body := strings.TrimSpace(strings.Join(bodyLines, "\n"))
		for _, chunk := range splitSlackChunks(body, slackMaxSectionChars) {
			if len(blocks) >= 48 {
				break
			}
			blocks = append(blocks, slack.NewSectionBlock(
				slack.NewTextBlockObject(slack.MarkdownType, chunk, false, false),
				nil, nil,
			))
		}
		if len(footerLines) > 0 && len(blocks) < 49 {
			foot := strings.Join(footerLines, " · ")
			blocks = append(blocks, slack.NewContextBlock("",
				slack.NewTextBlockObject(slack.MarkdownType, truncateRunes(foot, 1900), false, false),
			))
		}
	}

	return blocks, plainFallback
}

func splitSlackChunks(text string, maxLen int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if len([]rune(text)) <= maxLen {
		return []string{text}
	}
	var out []string
	var cur strings.Builder
	for _, para := range strings.Split(text, "\n") {
		if cur.Len() > 0 && len([]rune(cur.String()))+len([]rune(para))+1 > maxLen {
			out = append(out, cur.String())
			cur.Reset()
		}
		if len([]rune(para)) > maxLen {
			runes := []rune(para)
			for i := 0; i < len(runes); i += maxLen {
				end := i + maxLen
				if end > len(runes) {
					end = len(runes)
				}
				out = append(out, string(runes[i:end]))
			}
			continue
		}
		if cur.Len() > 0 {
			cur.WriteByte('\n')
		}
		cur.WriteString(para)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
