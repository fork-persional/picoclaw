package discord

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
)

func TestContainsSensitiveSecret(t *testing.T) {
	positives := []string{
		"pin=123456",
		"PIN: 654321",
		"password=mysecret",
		"Mật khẩu: abc12345",
		"client_secret=GOCSPX-abcdef123456",
		"gho_1234567890abcdef123456",
		"ATATT3000000000000000000",
		"AGE-SECRET-KEY-1ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789",
	}
	for _, s := range positives {
		if !containsSensitiveSecret(s) {
			t.Fatalf("expected secret match for %q", s)
		}
	}

	negatives := []string{
		"/np-unlock",
		"/vps-start stack=memostack",
		"Khởi động lại memostack và wavelink giúp tôi",
		"Kiểm tra tình trạng RAM và 3 tunnel",
		"port 17880 đang chạy bình thường",
	}
	for _, s := range negatives {
		if containsSensitiveSecret(s) {
			t.Fatalf("unexpected false positive secret match for %q", s)
		}
	}
}

func TestAllModalSpecsWithinDiscord45CharLimit(t *testing.T) {
	cmds := []string{"np-set-pin", "np-unlock", "memo-connect", "wl-connect", "router-add-key", "google-custom-client", "google-paste-code", "sec-verify-pin", "sec-reset-pin", "sec-change-pin", "backup-set-key"}
	for _, cmd := range cmds {
		customID, title, rows, ok := fxzModalSpec(cmd)
		if !ok || customID == "" {
			t.Fatalf("missing modal spec for %s", cmd)
		}
		if n := utf8.RuneCountInString(title); n < 1 || n > 45 {
			t.Fatalf("modal %s title rune length %d out of [1,45]: %q", cmd, n, title)
		}
		for _, r := range rows {
			ar, ok := r.(discordgo.ActionsRow)
			if !ok {
				t.Fatalf("modal %s expected ActionsRow", cmd)
			}
			for _, c := range ar.Components {
				ti, ok := c.(discordgo.TextInput)
				if !ok {
					t.Fatalf("modal %s expected TextInput", cmd)
				}
				if n := utf8.RuneCountInString(ti.Label); n < 1 || n > 45 {
					t.Fatalf("modal %s field %s label rune length %d out of [1,45]: %q", cmd, ti.CustomID, n, ti.Label)
				}
				if cmd == "memo-connect" && ti.CustomID == "password" && ti.Required {
					t.Fatalf("memo-connect password field must be optional for Google login accounts")
				}
			}
		}
	}

	for _, mode := range []string{"restore", "verify_only"} {
		customID, title, rows := buildBackupRestoreModal("memostack", "monthly", "latest", mode, true)
		if len(customID) == 0 || len(customID) > 100 {
			t.Fatalf("backup-restore customID invalid length %d: %q", len(customID), customID)
		}
		if n := utf8.RuneCountInString(title); n < 1 || n > 45 {
			t.Fatalf("backup-restore (%s) title rune length %d out of [1,45]: %q", mode, n, title)
		}
		for _, r := range rows {
			ar := r.(discordgo.ActionsRow)
			for _, c := range ar.Components {
				ti := c.(discordgo.TextInput)
				if n := utf8.RuneCountInString(ti.Label); n < 1 || n > 45 {
					t.Fatalf("backup-restore (%s) field %s label rune length %d out of [1,45]: %q", mode, ti.CustomID, n, ti.Label)
				}
			}
		}
	}
}

func TestGoogleConnectCardPayloadButtonsAndLimits(t *testing.T) {
	_, embeds, components := buildGoogleConnectCardPayload(map[string]any{
		"session_id":       "0123456789abcdef0123456789abcdef",
		"login_url":        "https://google-connect.stephen.id.vn/oauth/google/go?sid=0123456789abcdef0123456789abcdef",
		"force_login_url":  "https://google-connect.stephen.id.vn/oauth/google/go?sid=0123456789abcdef0123456789abcdef&force=1",
		"portal_url":       "https://google-connect.stephen.id.vn/oauth/google?sid=0123456789abcdef0123456789abcdef",
		"has_default_json": true,
		"client_source":    "default_json",
		"client_type":      "installed",
		"redirect_uri":     "http://localhost",
		"message":          "Test prompt",
	})
	if len(embeds) != 1 || len(components) != 2 {
		t.Fatalf("expected 1 embed and 2 action rows, got embeds=%d rows=%d", len(embeds), len(components))
	}
	var labels, customIDs, linkURLs []string
	for _, rowComp := range components {
		ar := rowComp.(discordgo.ActionsRow)
		for _, comp := range ar.Components {
			btn := comp.(discordgo.Button)
			if n := utf8.RuneCountInString(btn.Label); n < 1 || n > 80 {
				t.Fatalf("button label length %d out of [1,80]: %q", n, btn.Label)
			}
			labels = append(labels, btn.Label)
			if btn.Style == discordgo.LinkButton {
				if len(btn.URL) == 0 || len(btn.URL) > 512 {
					t.Fatalf("link button URL invalid length %d: %q", len(btn.URL), btn.URL)
				}
				linkURLs = append(linkURLs, btn.URL)
			} else if len(btn.CustomID) == 0 || len(btn.CustomID) > 100 {
				t.Fatalf("button customID invalid length %d: %q", len(btn.CustomID), btn.CustomID)
			} else {
				customIDs = append(customIDs, btn.CustomID)
			}
		}
	}
	joinedLabels := strings.Join(labels, "|")
	for _, want := range []string{"Đăng nhập Google (1 chạm)", "Dán link fallback / mã code", "Tự nhập Client ID & Secret", "Dùng OAuth mặc định"} {
		if !strings.Contains(joinedLabels, want) {
			t.Fatalf("expected button %q in %q", want, joinedLabels)
		}
	}
	if len(linkURLs) != 2 || len(customIDs) != 3 {
		t.Fatalf("unexpected button counts: links=%v customIDs=%v", linkURLs, customIDs)
	}

	// Verify web HTTPS redirect_uri card variant.
	_, webEmbeds, webComponents := buildGoogleConnectCardPayload(map[string]any{
		"session_id":       "0123456789abcdef0123456789abcdef",
		"login_url":        "https://google-connect.stephen.id.vn/oauth/google/go?sid=0123456789abcdef0123456789abcdef",
		"portal_url":       "https://google-connect.stephen.id.vn/oauth/google?sid=0123456789abcdef0123456789abcdef",
		"has_default_json": true,
		"client_source":    "default_json",
		"client_type":      "web",
		"redirect_uri":     "https://google-connect.stephen.id.vn/oauth/google/callback",
		"message":          "Web mode",
	})
	if len(webEmbeds) != 1 || len(webComponents) != 2 {
		t.Fatalf("expected web card embeds/rows, got embeds=%d rows=%d", len(webEmbeds), len(webComponents))
	}
	var webLabels []string
	var pasteBtnStyle discordgo.ButtonStyle
	for _, rowComp := range webComponents {
		ar := rowComp.(discordgo.ActionsRow)
		for _, comp := range ar.Components {
			btn := comp.(discordgo.Button)
			if n := utf8.RuneCountInString(btn.Label); n < 1 || n > 80 {
				t.Fatalf("web button label length %d out of [1,80]: %q", n, btn.Label)
			}
			webLabels = append(webLabels, btn.Label)
			if strings.HasPrefix(btn.CustomID, btnGooglePasteCodePrefix) {
				pasteBtnStyle = btn.Style
			}
		}
	}
	webJoined := strings.Join(webLabels, "|")
	if !strings.Contains(webJoined, "Dán mã thủ công (dự phòng)") || pasteBtnStyle != discordgo.SecondaryButton {
		t.Fatalf("expected SecondaryButton manual fallback for HTTPS domain flow, got labels=%q style=%v", webJoined, pasteBtnStyle)
	}
}
