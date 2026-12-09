package discord

import (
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
	cmds := []string{"np-set-pin", "np-unlock", "memo-connect", "wl-connect", "yt-connect", "router-add-key", "google-connect", "sec-verify-pin", "sec-reset-pin", "sec-change-pin", "backup-set-key"}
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
