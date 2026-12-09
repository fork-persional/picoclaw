package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/sipeed/picoclaw/pkg/logger"
)

const (
	modalNPSetPIN            = "fxz_modal_np_set_pin"
	modalNPUnlock            = "fxz_modal_np_unlock"
	modalMemoConnect         = "fxz_modal_memo_connect"
	modalWLConnect           = "fxz_modal_wl_connect"
	modalYTConnect           = "fxz_modal_yt_connect"
	modalRouterAddKey        = "fxz_modal_router_add_key"
	modalGoogleConnect       = "fxz_modal_google_connect"
	modalSecVerifyPIN        = "fxz_modal_sec_verify_pin"
	modalSecResetPIN         = "fxz_modal_sec_reset_pin"
	modalSecChangePIN        = "fxz_modal_sec_change_pin"
	modalBackupSetKey        = "fxz_modal_backup_set_key"
	modalBackupRestorePrefix = "fxz_br|"
)

var (
	secretPairRegex   = regexp.MustCompile(`(?i)\b(pin|password|passwd|pwd|mật\s*khẩu|mat\s*khau|matkhau|client_secret|secret|reset_key)\s*[:=]\s*\S+`)
	secretPrefixRegex = regexp.MustCompile(`(GOCSPX-[A-Za-z0-9_-]{8,}|gho_[A-Za-z0-9]{12,}|ghp_[A-Za-z0-9]{12,}|ATATT3[A-Za-z0-9_=:-]{12,}|sk-[A-Za-z0-9]{16,}|AGE-SECRET-KEY-[A-Za-z0-9]{16,})`)
)

// containsSensitiveSecret detects accidentally pasted credentials or PIN assignments in public Discord chat.
func containsSensitiveSecret(content string) bool {
	if strings.TrimSpace(content) == "" {
		return false
	}
	return secretPairRegex.MatchString(content) || secretPrefixRegex.MatchString(content)
}

func vaultAPIBaseAndToken() (string, string) {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("FXZ_VAULT_API_URL")), "/")
	if base == "" {
		base = "http://127.0.0.1:8090"
	}
	tok := strings.TrimSpace(os.Getenv("FXZ_VAULT_INTERNAL_TOKEN"))
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv("VAULT_INTERNAL_TOKEN"))
	}
	return base, tok
}

func callVaultInternalAPI(path string, payload any) (map[string]any, error) {
	return callVaultInternalAPIWithTimeout(path, payload, 20*time.Second)
}

func callVaultInternalAPIWithTimeout(path string, payload any, timeout time.Duration) (map[string]any, error) {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	base, tok := vaultAPIBaseAndToken()
	if tok == "" {
		return nil, fmt.Errorf("chưa cấu hình VAULT_INTERNAL_TOKEN trên picoclaw")
	}
	b, _ := json.Marshal(payload)
	contentType := "application/json"
	ipcKey, useEnc := loadFXZIPCKey()
	if useEnc {
		sealed, err := sealFXZIPC(ipcKey, b)
		if err != nil {
			return nil, fmt.Errorf("lỗi mã hóa IPC: %w", err)
		}
		b = sealed
		contentType = fxzEncMediaType
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-FXZ-Internal-Token", tok)
	if useEnc {
		req.Header.Set(fxzEncHeader, fxzEncValue)
	}
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if useEnc && strings.EqualFold(strings.TrimSpace(resp.Header.Get(fxzEncHeader)), fxzEncValue) {
		plain, decErr := openFXZIPC(ipcKey, raw)
		if decErr != nil {
			return nil, fmt.Errorf("failed to decrypt IPC response: %w", decErr)
		}
		raw = plain
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode >= 300 {
		errMsg, _ := out["error"].(string)
		if errMsg == "" {
			errMsg = strings.TrimSpace(string(raw))
		}
		return out, fmt.Errorf("%s", errMsg)
	}
	return out, nil
}

func modalInputRow(customID, label, placeholder string, required bool, maxLen int) discordgo.ActionsRow {
	return modalInputRowWithValue(customID, label, placeholder, "", required, maxLen)
}

func modalInputRowWithValue(customID, label, placeholder, value string, required bool, maxLen int) discordgo.ActionsRow {
	return discordgo.ActionsRow{
		Components: []discordgo.MessageComponent{
			discordgo.TextInput{
				CustomID:    customID,
				Label:       label,
				Style:       discordgo.TextInputShort,
				Placeholder: placeholder,
				Value:       value,
				Required:    required,
				MaxLength:   maxLen,
			},
		},
	}
}

// fxzModalSpec defines all Discord popup modal forms with strict <= 45 char titles and labels.
func fxzModalSpec(cmdName string) (customID, title string, rows []discordgo.MessageComponent, ok bool) {
	switch cmdName {
	case "np-set-pin":
		return modalNPSetPIN, "Đặt / Đổi mã PIN Root 6 số", []discordgo.MessageComponent{
			modalInputRow("new_pin", "Mã PIN mới (đúng 6 chữ số)", "Ví dụ: 310306", true, 6),
			modalInputRow("old_pin", "Mã PIN cũ (trống nếu đặt lần đầu)", "Nhập PIN hiện tại nếu đang đổi", false, 6),
			modalInputRow("reset_key", "Mã Reset server (nếu quên PIN cũ)", "VAULT_RESET_KEY trên server", false, 128),
		}, true

	case "np-unlock":
		return modalNPUnlock, "Mở khóa Quyền Root (30 ngày)", []discordgo.MessageComponent{
			modalInputRow("pin", "Nhập mã PIN Root 6 số", "6 chữ số bí mật", true, 6),
		}, true

	case "memo-connect":
		return modalMemoConnect, "Kết nối Tài khoản MemoStack", []discordgo.MessageComponent{
			modalInputRow("alias", "Tên gợi nhớ (vd: personal, work)", "personal", true, 40),
			modalInputRow("email", "Email đăng nhập MemoStack", "email@example.com", true, 120),
			modalInputRow("password", "Mật khẩu (để trống nếu dùng Google)", "Trống nếu đăng nhập Google không pass", false, 128),
		}, true

	case "wl-connect":
		return modalWLConnect, "Kết nối Tài khoản WaveLink", []discordgo.MessageComponent{
			modalInputRow("username", "Username hoặc Email WaveLink", "admin123", true, 120),
			modalInputRow("password", "Mật khẩu WaveLink", "Mật khẩu sẽ bị ẩn & mã hóa", true, 128),
		}, true

	case "yt-connect":
		return modalYTConnect, "Kết nối YouTube OAuth 2.0", []discordgo.MessageComponent{
			modalInputRow("client_id", "Bước 1: Google OAuth Client ID", "Bỏ trống ở Bước 2 nếu đã nhập", false, 200),
			modalInputRow("client_secret", "Bước 1: Google OAuth Client Secret", "Bỏ trống ở Bước 2 nếu đã nhập", false, 200),
			modalInputRow("auth_code", "Bước 2: URL localhost/?code=... hoặc mã", "Trống ở Bước 1 để nhận link cấp quyền", false, 1500),
		}, true

	case "router-add-key":
		return modalRouterAddKey, "Thêm API Key vào 9Router-Go", []discordgo.MessageComponent{
			modalInputRow("provider", "Tên nhà cung cấp (groq, openrouter...)", "groq / openrouter / gemini / openai", true, 40),
			modalInputRow("name", "Tên gợi nhớ tài khoản (tùy chọn)", "vd: groq-free-1", false, 60),
			modalInputRow("api_key", "API Key bí mật (ẩn khỏi chat)", "gsk_... / sk-or-... / AIza...", true, 300),
		}, true

	case "google-connect":
		return modalGoogleConnect, "Kết nối Gmail & Google Calendar", []discordgo.MessageComponent{
			modalInputRow("client_id", "Bước 1: Google Client ID (trống nếu có)", "Dùng chung /yt-connect nếu đã nhập", false, 200),
			modalInputRow("client_secret", "Bước 1: Client Secret (trống nếu có)", "Dùng chung /yt-connect nếu đã nhập", false, 200),
			modalInputRow("auth_code", "Bước 2: URL localhost/?code=... hoặc mã", "Trống ở Bước 1 để nhận link cấp quyền", false, 1500),
		}, true

	case "sec-verify-pin":
		return modalSecVerifyPIN, "Xác thực PIN Root (Hiệu lực 5 phút)", []discordgo.MessageComponent{
			modalInputRow("pin", "Mã PIN NodePilot 6 chữ số", "6 chữ số bí mật", true, 6),
			modalInputRow("purpose", "Mục đích thao tác (tùy chọn)", "vd: Tắt container hoặc xóa file", false, 100),
		}, true

	case "sec-reset-pin":
		return modalSecResetPIN, "Khôi phục PIN Root qua Gmail OTP", []discordgo.MessageComponent{
			modalInputRow("otp_code", "Mã OTP 6 số nhận từ Gmail", "6 chữ số OTP", true, 6),
			modalInputRow("new_pin", "Mã PIN Root mới (đúng 6 số)", "6 chữ số bí mật mới", true, 6),
		}, true

	case "sec-change-pin":
		return modalSecChangePIN, "Đổi PIN Root 2 lớp (PIN cũ + OTP)", []discordgo.MessageComponent{
			modalInputRow("old_pin", "Mã PIN Root hiện tại (6 số)", "6 chữ số cũ", true, 6),
			modalInputRow("new_pin", "Mã PIN Root mới (đúng 6 số)", "6 chữ số mới", true, 6),
			modalInputRow("otp_code", "Mã OTP 6 số nhận từ Gmail", "6 chữ số OTP", true, 6),
		}, true

	case "backup-set-key":
		return modalBackupSetKey, "Lưu Khóa Giải Mã Backup (Age)", []discordgo.MessageComponent{
			modalInputRow("pin", "Mã PIN Root 6 số (xác thực chủ VPS)", "6 chữ số PIN Root", true, 6),
			modalInputRow("age_private_key", "Private Key (AGE-SECRET-KEY-1...)", "AGE-SECRET-KEY-1...", true, 128),
		}, true

	default:
		return "", "", nil, false
	}
}

func buildBackupRestoreModal(target, tier, file, mode string, drop bool) (customID, title string, rows []discordgo.MessageComponent) {
	if tier == "" {
		tier = "daily"
	}
	if file == "" {
		file = "latest"
	}
	if mode == "" {
		mode = "verify_only"
	}
	dropFlag := "0"
	if drop {
		dropFlag = "1"
	}
	customID = fmt.Sprintf("%s%s|%s|%s|%s", modalBackupRestorePrefix, target, tier, mode, dropFlag)
	title = "Kiểm tra Backup (Cần OTP Gmail)"
	confirmDefault := "VERIFY"
	if mode == "restore" {
		title = "Khôi phục Backup (Cần OTP Gmail)"
		confirmDefault = ""
	}
	rows = []discordgo.MessageComponent{
		modalInputRow("otp_code", "Mã OTP 6 số nhận từ Gmail", "Chạy /backup-restore send_otp:true nếu chưa có", true, 6),
		modalInputRowWithValue("file", "Tên file trên Drive (mặc định latest)", "latest", file, true, 120),
		modalInputRowWithValue("confirm", "Xác nhận (gõ RESTORE hoặc VERIFY)", "Gõ RESTORE để nạp dữ liệu thật", confirmDefault, true, 12),
		modalInputRow("age_private_key", "Khóa Age (để trống nếu đã lưu Vault)", "AGE-SECRET-KEY-1... (tùy chọn)", false, 128),
	}
	return customID, title, rows
}

func (c *DiscordChannel) maybeHandleSecretSlashCommand(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, cmdName string) bool {
	if cmdName == "np-lock" {
		deferred := c.deferInteractionResponse(s, ic, true)
		out, err := callVaultInternalAPI("/internal/vault/pin/lock", map[string]string{"user_id": user.ID})
		var text string
		if err != nil {
			text = fmt.Sprintf("**[FXZ harness]** Lỗi khóa phiên Root: %s", err.Error())
		} else {
			msg, _ := out["message"].(string)
			text = "**[FXZ harness]** " + msg
		}
		c.finishInteractionResponse(s, ic, text, true, deferred)
		return true
	}

	if cmdName == "sec-otp-request" {
		deferred := c.deferInteractionResponse(s, ic, true)
		purpose := "reset_pin"
		for _, opt := range ic.ApplicationCommandData().Options {
			if opt.Name == "purpose" && strings.TrimSpace(opt.StringValue()) != "" {
				purpose = strings.TrimSpace(opt.StringValue())
			}
		}
		out, err := callVaultInternalAPI("/internal/security/otp-request", map[string]string{
			"purpose": purpose,
			"detail":  "Yêu cầu từ Discord slash command /sec-otp-request",
		})
		var text string
		if err != nil {
			text = fmt.Sprintf("**[FXZ harness · Bảo mật]** Lỗi gửi OTP Gmail: %s", err.Error())
		} else {
			msg, _ := out["message"].(string)
			text = "**[FXZ harness · Bảo mật]** " + msg
		}
		c.finishInteractionResponse(s, ic, text, true, deferred)
		return true
	}

	if cmdName == "router-oauth" {
		deferred := c.deferInteractionResponse(s, ic, true)
		provider := ""
		for _, opt := range ic.ApplicationCommandData().Options {
			if opt.Name == "provider" {
				provider = strings.TrimSpace(opt.StringValue())
			}
		}
		out, err := callVaultInternalAPI("/internal/vault/router/oauth-start", map[string]string{
			"provider":   provider,
			"channel_id": ic.ChannelID,
		})
		var text string
		if err != nil {
			text = fmt.Sprintf("**[FXZ harness]** Không thể tạo link OAuth `%s`: %s", provider, err.Error())
		} else {
			text, _ = out["message"].(string)
		}
		c.finishInteractionResponse(s, ic, text, true, deferred)
		return true
	}

	if cmdName == "backup-list" {
		deferred := c.deferInteractionResponse(s, ic, true)
		target := "all"
		tier := "daily"
		for _, opt := range ic.ApplicationCommandData().Options {
			switch opt.Name {
			case "target":
				if v := strings.TrimSpace(opt.StringValue()); v != "" {
					target = v
				}
			case "tier":
				if v := strings.TrimSpace(opt.StringValue()); v != "" {
					tier = v
				}
			}
		}
		out, err := callVaultInternalAPIWithTimeout("/internal/backup/list", map[string]string{
			"target": target,
			"tier":   tier,
		}, 35*time.Second)
		var text string
		if err != nil {
			text = fmt.Sprintf("**[FXZ harness · Backup]** Lỗi lấy danh sách Google Drive: %s", err.Error())
		} else {
			msg, _ := out["message"].(string)
			text = "**[FXZ harness · Backup]** " + msg
		}
		c.finishInteractionResponse(s, ic, text, true, deferred)
		return true
	}

	if cmdName == "backup-restore" {
		target := "wavelink"
		tier := "daily"
		file := "latest"
		mode := "verify_only"
		drop := false
		sendOTP := false
		for _, opt := range ic.ApplicationCommandData().Options {
			switch opt.Name {
			case "target":
				if v := strings.TrimSpace(opt.StringValue()); v != "" {
					target = v
				}
			case "tier":
				if v := strings.TrimSpace(opt.StringValue()); v != "" {
					tier = v
				}
			case "file":
				if v := strings.TrimSpace(opt.StringValue()); v != "" {
					file = v
				}
			case "mode":
				if v := strings.TrimSpace(opt.StringValue()); v != "" {
					mode = v
				}
			case "drop":
				drop = opt.BoolValue()
			case "send_otp":
				sendOTP = opt.BoolValue()
			}
		}
		if sendOTP {
			deferred := c.deferInteractionResponse(s, ic, true)
			out, err := callVaultInternalAPI("/internal/security/otp-request", map[string]string{
				"purpose": "restore_backup",
				"detail":  fmt.Sprintf("Khôi phục backup %s (tier=%s, file=%s, mode=%s)", target, tier, file, mode),
			})
			var text string
			if err != nil {
				text = fmt.Sprintf("**[FXZ harness · Bảo mật]** Lỗi gửi OTP Gmail: %s", err.Error())
			} else {
				msg, _ := out["message"].(string)
				text = fmt.Sprintf("**[FXZ harness · Bảo mật]** %s\nSau khi nhận mã OTP 6 số, hãy chạy lại `/backup-restore target:%s tier:%s mode:%s` (bỏ chọn `send_otp`) để mở popup nhập OTP.", msg, target, tier, mode)
			}
			c.finishInteractionResponse(s, ic, text, true, deferred)
			return true
		}
		cid, title, rows := buildBackupRestoreModal(target, tier, file, mode, drop)
		c.respondModal(s, ic, cid, title, rows)
		return true
	}

	customID, title, rows, ok := fxzModalSpec(cmdName)
	if !ok {
		return false
	}
	c.respondModal(s, ic, customID, title, rows)
	return true
}

func (c *DiscordChannel) respondModal(s *discordgo.Session, ic *discordgo.InteractionCreate, customID, title string, rows []discordgo.MessageComponent) {
	err := s.InteractionRespond(ic.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseModal,
		Data: &discordgo.InteractionResponseData{
			CustomID:   customID,
			Title:      title,
			Components: rows,
		},
	})
	if err != nil {
		logger.WarnCF("discord", "Failed to open modal", map[string]any{"custom_id": customID, "error": err.Error()})
	}
}

func modalValuesMap(data discordgo.ModalSubmitInteractionData) map[string]string {
	vals := make(map[string]string)
	for _, rowComp := range data.Components {
		row, ok := rowComp.(*discordgo.ActionsRow)
		if !ok {
			if rowVal, okVal := rowComp.(discordgo.ActionsRow); okVal {
				row = &rowVal
			} else {
				continue
			}
		}
		for _, child := range row.Components {
			switch ti := child.(type) {
			case *discordgo.TextInput:
				vals[ti.CustomID] = strings.TrimSpace(ti.Value)
			case discordgo.TextInput:
				vals[ti.CustomID] = strings.TrimSpace(ti.Value)
			}
		}
	}
	return vals
}

func (c *DiscordChannel) handleModalSubmit(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User) {
	deferred := c.deferInteractionResponse(s, ic, true)
	data := ic.ModalSubmitData()
	vals := modalValuesMap(data)

	var (
		out map[string]any
		err error
	)
	switch data.CustomID {
	case modalNPSetPIN:
		out, err = callVaultInternalAPI("/internal/vault/pin/set", map[string]string{
			"new_pin":   vals["new_pin"],
			"old_pin":   vals["old_pin"],
			"reset_key": vals["reset_key"],
		})
	case modalNPUnlock:
		out, err = callVaultInternalAPI("/internal/vault/pin/unlock", map[string]string{
			"user_id": user.ID,
			"pin":     vals["pin"],
		})
	case modalMemoConnect:
		out, err = callVaultInternalAPI("/internal/vault/memo/connect", map[string]string{
			"alias":    vals["alias"],
			"email":    vals["email"],
			"password": vals["password"],
		})
	case modalWLConnect:
		out, err = callVaultInternalAPI("/internal/vault/wavelink/connect", map[string]string{
			"username": vals["username"],
			"password": vals["password"],
		})
	case modalYTConnect:
		out, err = callVaultInternalAPI("/internal/vault/youtube/oauth-start", map[string]string{
			"client_id":     vals["client_id"],
			"client_secret": vals["client_secret"],
			"auth_code":     vals["auth_code"],
		})
	case modalRouterAddKey:
		out, err = callVaultInternalAPI("/internal/vault/router/add-apikey", map[string]string{
			"provider": vals["provider"],
			"name":     vals["name"],
			"api_key":  vals["api_key"],
		})
	case modalGoogleConnect:
		out, err = callVaultInternalAPI("/internal/vault/google/oauth-start", map[string]string{
			"client_id":     vals["client_id"],
			"client_secret": vals["client_secret"],
			"auth_code":     vals["auth_code"],
		})
	case modalSecVerifyPIN:
		out, err = callVaultInternalAPI("/internal/security/verify-pin", map[string]string{
			"user_id": "owner",
			"pin":     vals["pin"],
			"purpose": vals["purpose"],
		})
	case modalSecResetPIN:
		out, err = callVaultInternalAPI("/internal/security/reset-pin-otp", map[string]string{
			"otp_code": vals["otp_code"],
			"new_pin":  vals["new_pin"],
		})
	case modalSecChangePIN:
		out, err = callVaultInternalAPI("/internal/security/change-pin-otp", map[string]string{
			"old_pin":  vals["old_pin"],
			"new_pin":  vals["new_pin"],
			"otp_code": vals["otp_code"],
		})
	case modalBackupSetKey:
		out, err = callVaultInternalAPI("/internal/backup/set-key", map[string]string{
			"user_id":         user.ID,
			"pin":             vals["pin"],
			"age_private_key": vals["age_private_key"],
		})
	default:
		if strings.HasPrefix(data.CustomID, modalBackupRestorePrefix) {
			parts := strings.Split(strings.TrimPrefix(data.CustomID, modalBackupRestorePrefix), "|")
			if len(parts) != 4 {
				c.finishInteractionResponse(s, ic, "**[FXZ harness]** Form khôi phục backup không hợp lệ.", true, deferred)
				return
			}
			fileVal := strings.TrimSpace(vals["file"])
			if fileVal == "" {
				fileVal = "latest"
			}
			out, err = callVaultInternalAPIWithTimeout("/internal/backup/restore", map[string]any{
				"user_id":         user.ID,
				"target":          parts[0],
				"tier":            parts[1],
				"file":            fileVal,
				"mode":            parts[2],
				"drop":            parts[3] == "1",
				"otp_code":        vals["otp_code"],
				"confirm":         vals["confirm"],
				"age_private_key": vals["age_private_key"],
			}, 140*time.Second)
		} else {
			c.finishInteractionResponse(s, ic, "**[FXZ harness]** Form xác thực không hợp lệ.", true, deferred)
			return
		}
	}

	if err != nil {
		c.finishInteractionResponse(s, ic, fmt.Sprintf("**[FXZ harness]** Thao tác bảo mật thất bại: %s", err.Error()), true, deferred)
		return
	}
	msg, _ := out["message"].(string)
	if msg == "" {
		msg = "Đã xác nhận và lưu mã hóa thành công trên server."
	}
	c.finishInteractionResponse(s, ic, "**[FXZ harness]** "+msg, true, deferred)
}

func (c *DiscordChannel) deferInteractionResponse(s *discordgo.Session, ic *discordgo.InteractionCreate, ephemeral bool) bool {
	if s == nil || ic == nil || ic.Interaction == nil {
		return false
	}
	var flags discordgo.MessageFlags
	if ephemeral {
		flags = discordgo.MessageFlagsEphemeral
	}
	err := s.InteractionRespond(ic.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags: flags,
		},
	})
	return err == nil
}

func (c *DiscordChannel) finishInteractionResponse(s *discordgo.Session, ic *discordgo.InteractionCreate, content string, ephemeral, deferred bool) {
	if !deferred {
		c.respondInteractionText(s, ic, content, ephemeral)
		return
	}
	if s == nil || ic == nil || ic.Interaction == nil {
		return
	}
	if _, err := s.InteractionResponseEdit(ic.Interaction, &discordgo.WebhookEdit{
		Content: &content,
	}); err != nil {
		logger.WarnCF("discord", "Failed to edit deferred interaction response", map[string]any{"error": err.Error()})
	}
}
