package feishu

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildStyledCardAndFallbackStrip(t *testing.T) {
	raw, err := buildStyledCard("**✅ Hoàn tất đồng bộ**\n- Đã nhập: 2 bài\n> Không có lỗi nào")
	if err != nil {
		t.Fatalf("buildStyledCard error: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	hdr, ok := doc["header"].(map[string]any)
	if !ok || hdr["template"] != "green" {
		t.Fatalf("expected green header, got %v", doc["header"])
	}
	plain := stripMarkdownForPlainText("### Tiêu đề\n**Quan trọng**: [Web](https://example.com)")
	if strings.Contains(plain, "**") || strings.Contains(plain, "###") {
		t.Fatalf("plain fallback leaked markdown: %q", plain)
	}
	if !strings.Contains(plain, "Web: https://example.com") {
		t.Fatalf("expected readable link fallback, got %q", plain)
	}
}
