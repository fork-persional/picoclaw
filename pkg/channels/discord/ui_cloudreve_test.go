package discord

import (
	"strings"
	"testing"
)

func TestCloudreveUploadConfirmCardAndHelpers(t *testing.T) {
	embed, rows := buildCloudreveUploadConfirmCard("tok123", "bao-cao.pdf", 2*1024*1024, "/01-Tai-Lieu/Hoc-Tap")
	assertDiscordEmbedValid(t, "cr-upload-confirm", embed)
	assertDiscordComponentsValid(t, "cr-upload-confirm", rows)
	if !strings.Contains(embed.Description, "bao-cao.pdf") || !strings.Contains(embed.Description, "2.00 MB") {
		t.Fatalf("unexpected embed description: %q", embed.Description)
	}
	if got := sanitizeStagingFilename(`../../evil:file?.pdf`); strings.ContainsAny(got, `/\:?`) {
		t.Fatalf("unsafe sanitized filename: %q", got)
	}
	if got := formatBytesHuman(1536); got != "1.5 KB" {
		t.Fatalf("formatBytesHuman(1536) = %q, want 1.5 KB", got)
	}
}
