package agent

import (
	"strings"
	"testing"
)

func TestResolveWorkflowRoute(t *testing.T) {
	// Exact real screenshot regression: "3 cái nào trùng ?" in #wavelink
	r := resolveWorkflowRoute("#wavelink", "3 cái nào trùng ?")
	if r == nil || r.ID != "wavelink_last_sync" || !r.SkipBM25 {
		t.Fatalf("expected wavelink_last_sync fast route, got %+v", r)
	}
	if len(r.ToolPrefixes) != 2 || r.ToolPrefixes[0] != "yt_last_sync" {
		t.Fatalf("unexpected tools: %v", r.ToolPrefixes)
	}
	if !strings.Contains(r.DirectiveHint, "yt_last_sync") {
		t.Fatalf("expected directive hint referencing yt_last_sync")
	}

	cr := resolveWorkflowRoute("#kho-tai-lieu", "tìm file báo cáo pdf")
	if cr == nil || cr.ID != "cloudreve_docs" {
		t.Fatalf("expected cloudreve_docs route, got %+v", cr)
	}

	q := resolveWorkflowRoute("#chung", "hạn mức AI 9router còn bao nhiêu")
	if q == nil || q.ID != "ai_quota" {
		t.Fatalf("expected ai_quota route, got %+v", q)
	}

	if got := resolveWorkflowRoute("#chung", "kể tôi nghe một câu chuyện vui"); got != nil {
		t.Fatalf("expected nil route for unrelated chat, got %+v", got)
	}
}
