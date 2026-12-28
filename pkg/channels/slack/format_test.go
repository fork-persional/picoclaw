package slack

import (
	"strings"
	"testing"
)

func TestMarkdownToSlackMrkdwn(t *testing.T) {
	in := "### Tiêu đề\n**Quan trọng**: xem [Tài liệu](https://example.com) và `**giữ nguyên**`\n- Mục 1\n- Mục 2\n```\n**code**\n```"
	got := markdownToSlackMrkdwn(in)
	if strings.Contains(got, "###") {
		t.Fatalf("heading marker leaked: %q", got)
	}
	if !strings.Contains(got, "*Tiêu đề*") || !strings.Contains(got, "*Quan trọng*") {
		t.Fatalf("expected bold converted to single asterisk: %q", got)
	}
	if !strings.Contains(got, "<https://example.com|Tài liệu>") {
		t.Fatalf("expected link converted to Slack format: %q", got)
	}
	if !strings.Contains(got, "• Mục 1") {
		t.Fatalf("expected bullet conversion: %q", got)
	}
	if !strings.Contains(got, "`**giữ nguyên**`") || !strings.Contains(got, "**code**") {
		t.Fatalf("expected code spans/blocks preserved: %q", got)
	}
}

func TestBuildSlackRichBlocks(t *testing.T) {
	blocks, fallback := buildSlackRichBlocks("**Báo cáo hệ thống**\n- CPU: **12%**\n> Cập nhật 13:00")
	if len(blocks) < 2 {
		t.Fatalf("expected header + section blocks, got %d", len(blocks))
	}
	if strings.Contains(fallback, "**") {
		t.Fatalf("fallback leaked **: %q", fallback)
	}
}
