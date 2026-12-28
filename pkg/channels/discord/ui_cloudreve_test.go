package discord

import (
	"strings"
	"testing"
)

func TestCloudreveUploadConfirmCardAndHelpers(t *testing.T) {
	embed, rows := buildCloudreveUploadConfirmCard("tok123", "bao-cao.pdf", 2*1024*1024, "/01-Tai-Lieu/Hoc-Tap", true, "")
	assertDiscordEmbedValid(t, "cr-upload-confirm", embed)
	assertDiscordComponentsValid(t, "cr-upload-confirm", rows)
	if !strings.Contains(embed.Description, "bao-cao.pdf") || !strings.Contains(embed.Description, "2.00 MB") {
		t.Fatalf("unexpected embed description: %q", embed.Description)
	}

	// Disconnected card shows direct Login LinkButton and keeps Save button ready.
	dEmbed, dRows := buildCloudreveUploadConfirmCard("tok456", "vandon.jpg", 265728, "/", false, "http://100.123.94.61:8091/link/cloudreve/start")
	assertDiscordEmbedValid(t, "cr-upload-login", dEmbed)
	assertDiscordComponentsValid(t, "cr-upload-login", dRows)
	if !strings.Contains(dEmbed.Title, "đăng nhập Cloudreve") {
		t.Fatalf("expected login prompt title, got %q", dEmbed.Title)
	}

	if got := sanitizeStagingFilename(`../../evil:file?.pdf`); strings.ContainsAny(got, `/\:?`) {
		t.Fatalf("unsafe sanitized filename: %q", got)
	}
	if got := formatBytesHuman(1536); got != "1.5 KB" {
		t.Fatalf("formatBytesHuman(1536) = %q, want 1.5 KB", got)
	}
}

func TestCloudreveSaveIntentAndDirHint(t *testing.T) {
	if !isCloudreveSaveIntent("lưu vào kho") || !isCloudreveSaveIntent("lưu") || !isCloudreveSaveIntent("upload giúp tôi") || !isCloudreveSaveIntent("làm lại") || !isCloudreveSaveIntent("thử lại") {
		t.Fatal("expected explicit save/retry captions to match")
	}
	if isCloudreveSaveIntent("đọc ảnh vận đơn này") || isCloudreveSaveIntent("lưu ảnh này là gì?") || isCloudreveSaveIntent("tóm tắt nội dung") {
		t.Fatal("did not expect analysis/question captions to be suppressed")
	}
	if got := parseCloudreveTargetDirHint("lưu vào kho"); got != "/" {
		t.Fatalf("expected default root '/', got %q", got)
	}
	if got := parseCloudreveTargetDirHint("lưu vào /01-Tai-Lieu/Cong-Viec"); got != "/01-Tai-Lieu/Cong-Viec" {
		t.Fatalf("expected explicit path, got %q", got)
	}
	if got := parseCloudreveTargetDirHint("lưu ở root"); got != "/" {
		t.Fatalf("expected root hint '/', got %q", got)
	}
	t.Setenv("FXZ_CLOUDREVE_SHARED_STAGE_DIR", "/custom/shared/staging")
	if got := cloudreveStageDir(); got != "/custom/shared/staging" {
		t.Fatalf("expected env override staging dir, got %q", got)
	}
}
