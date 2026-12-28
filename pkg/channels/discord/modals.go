package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/sipeed/picoclaw/pkg/bus"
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
	modalNPSetPIN              = "fxz_modal_np_set_pin"
	modalNPUnlock              = "fxz_modal_np_unlock"
	modalMemoConnect           = "fxz_modal_memo_connect"
	modalCRConnect             = "fxz_modal_cr_connect"
	modalWLConnect             = "fxz_modal_wl_connect"
	modalRouterAddKey          = "fxz_modal_router_add_key"
	modalGoogleConnect         = "fxz_modal_google_connect"
	modalGoogleCustomClient    = "fxz_modal_google_custom_client"
	modalGooglePasteCodePrefix = "fxz_modal_google_paste|"
	btnGoogleCustomClient      = "fxz_btn_google_custom_client"
	btnGoogleUseDefault        = "fxz_btn_google_use_default"
	btnGooglePasteCodePrefix   = "fxz_btn_google_paste|"
	modalSecVerifyPIN          = "fxz_modal_sec_verify_pin"
	modalSecResetPIN           = "fxz_modal_sec_reset_pin"
	modalSecChangePIN          = "fxz_modal_sec_change_pin"
	modalBackupSetKey          = "fxz_modal_backup_set_key"
	modalBackupRestorePrefix   = "fxz_br|"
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
	decodeErr := json.Unmarshal(raw, &out)
	if resp.StatusCode >= 300 {
		errMsg, _ := out["error"].(string)
		if errMsg == "" {
			errMsg = strings.TrimSpace(string(raw))
		}
		return out, fmt.Errorf("%s", errMsg)
	}
	if decodeErr != nil || out == nil {
		return nil, fmt.Errorf("phản hồi IPC không hợp lệ")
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

	case "router-add-key":
		return modalRouterAddKey, "Thêm API Key vào 9Router-Go", []discordgo.MessageComponent{
			modalInputRow("provider", "Tên nhà cung cấp (groq, openrouter...)", "groq / openrouter / gemini / openai", true, 40),
			modalInputRow("name", "Tên gợi nhớ tài khoản (tùy chọn)", "vd: groq-free-1", false, 60),
			modalInputRow("api_key", "API Key bí mật (ẩn khỏi chat)", "gsk_... / sk-or-... / AIza...", true, 300),
		}, true

	case "cr-connect":
		return modalCRConnect, "Kết nối Cloudreve (Mã hóa Vault)", []discordgo.MessageComponent{
			modalInputRow("refresh_token", "Refresh Token Cloudreve", "Lấy từ phiên Cloudreve hoặc OAuth CLI", true, 1000),
			modalInputRow("default_dir", "Thư mục mặc định", "/00-Inbox", false, 120),
		}, true

	case "google-custom-client":
		return modalGoogleCustomClient, "Tự nhập Google Client ID & Secret", []discordgo.MessageComponent{
			modalInputRow("client_id", "Google OAuth Client ID", "xxx.apps.googleusercontent.com", true, 220),
			modalInputRow("client_secret", "Google OAuth Client Secret", "GOCSPX-...", true, 220),
		}, true

	case "google-paste-code":
		return modalGooglePasteCodePrefix + "sample", "Hoàn tất đăng nhập Google", []discordgo.MessageComponent{
			modalInputRow("auth_code", "URL fallback (?code=...) hoặc mã code", "Dán nguyên URL http://localhost/?code=... hoặc mã code", true, 1500),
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
		modalInputRow("otp_code", "Mã OTP 6 số nhận từ Gmail", "Nhập mã OTP 6 số vừa nhận từ Gmail", true, 6),
		modalInputRowWithValue("file", "Tên bản sao lưu (mặc định mới nhất)", "latest", file, true, 120),
		modalInputRowWithValue("confirm", "Xác nhận (gõ RESTORE hoặc VERIFY)", "Gõ RESTORE để nạp dữ liệu thật", confirmDefault, true, 12),
		modalInputRow("age_private_key", "Khóa Age (để trống nếu đã lưu Vault)", "AGE-SECRET-KEY-1... (tùy chọn)", false, 128),
	}
	return customID, title, rows
}

func (c *DiscordChannel) maybeHandleSecretSlashCommand(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, cmdName string, appData discordgo.ApplicationCommandInteractionData) bool {
	if cmdName == "np-lock" {
		c.handleNPLockCard(s, ic, user)
		return true
	}

	if cmdName == "sec-otp-request" {
		purpose := slashOptionString(appData, "purpose")
		if purpose == "" {
			c.showOTPRequestPicker(s, ic, false)
		} else {
			c.runOTPRequestCard(s, ic, purpose, "", false)
		}
		return true
	}

	if cmdName == "router-oauth" {
		provider := slashOptionString(appData, "provider")
		if provider == "" {
			c.showRouterOAuthPicker(s, ic, false)
		} else {
			c.startRouterOAuthCard(s, ic, provider, false)
		}
		return true
	}

	if cmdName == "backup-list" {
		target := slashOptionString(appData, "target")
		tier := slashOptionString(appData, "tier")
		c.showBackupListCard(s, ic, target, tier, false, true)
		return true
	}

	if cmdName == "backup-restore" {
		target := slashOptionString(appData, "target")
		tier := slashOptionString(appData, "tier")
		file := slashOptionString(appData, "file")
		mode := slashOptionString(appData, "mode")
		drop, _ := slashOptionBool(appData, "drop")
		sendOTP, _ := slashOptionBool(appData, "send_otp")
		if target == "" && !sendOTP {
			c.showBackupRestoreStudio(s, ic, "wavelink", tier, mode, drop, false)
			return true
		}
		if target == "" {
			target = "wavelink"
		}
		if tier == "" {
			tier = "daily"
		}
		if file == "" {
			file = "latest"
		}
		if mode == "" {
			mode = "verify_only"
		}
		if sendOTP {
			c.sendBackupRestoreOTPCard(s, ic, target, tier, file, mode, drop, false)
			return true
		}
		cid, title, rows := buildBackupRestoreModal(target, tier, file, mode, drop)
		c.respondModal(s, ic, cid, title, rows)
		return true
	}

	if cmdName == "google-connect" {
		deferred := c.deferInteractionResponse(s, ic, true)
		out, err := callVaultInternalAPI("/internal/vault/google/oauth-start", map[string]any{
			"guild_id":   ic.GuildID,
			"channel_id": ic.ChannelID,
		})
		c.finishGoogleConnectCard(s, ic, out, err, deferred)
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
	data := ic.ModalSubmitData()
	if strings.HasPrefix(data.CustomID, "ui_modal:") {
		c.handleUIModalSubmit(s, ic, user)
		return
	}
	deferred := c.deferInteractionResponse(s, ic, true)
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
	case modalCRConnect:
		out, err = callVaultInternalAPI("/internal/vault/cloudreve/connect", map[string]string{
			"refresh_token":      vals["refresh_token"],
			"default_upload_dir": vals["default_dir"],
		})
	case modalWLConnect:
		out, err = callVaultInternalAPI("/internal/vault/wavelink/connect", map[string]string{
			"username": vals["username"],
			"password": vals["password"],
		})
	case modalRouterAddKey:
		out, err = callVaultInternalAPI("/internal/vault/router/add-apikey", map[string]string{
			"provider": vals["provider"],
			"name":     vals["name"],
			"api_key":  vals["api_key"],
		})
	case modalGoogleCustomClient:
		out, err = callVaultInternalAPI("/internal/vault/google/oauth-start", map[string]any{
			"client_id":     vals["client_id"],
			"client_secret": vals["client_secret"],
			"guild_id":      ic.GuildID,
			"channel_id":    ic.ChannelID,
		})
		c.finishGoogleConnectCard(s, ic, out, err, deferred)
		return
	case modalGoogleConnect:
		out, err = callVaultInternalAPI("/internal/vault/google/oauth-start", map[string]string{
			"client_id":     vals["client_id"],
			"client_secret": vals["client_secret"],
			"auth_code":     vals["auth_code"],
			"channel_id":    ic.ChannelID,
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
		if strings.HasPrefix(data.CustomID, modalGooglePasteCodePrefix) {
			sid := strings.TrimPrefix(data.CustomID, modalGooglePasteCodePrefix)
			out, err = callVaultInternalAPI("/internal/vault/google/oauth-start", map[string]any{
				"auth_code":  vals["auth_code"],
				"session_id": sid,
				"channel_id": ic.ChannelID,
			})
		} else if strings.HasPrefix(data.CustomID, modalBackupRestorePrefix) {
			parts := strings.Split(strings.TrimPrefix(data.CustomID, modalBackupRestorePrefix), "|")
			if len(parts) != 4 {
				c.sendInteractionCard(s, ic, uiErrorEmbed("Biểu mẫu sao lưu không hợp lệ", "Vui lòng mở lại bảng Khôi phục sao lưu."), true, deferred)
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
			c.sendInteractionCard(s, ic, uiErrorEmbed("Biểu mẫu không hợp lệ", "Vui lòng mở lại từ Bảng điều khiển."), true, deferred)
			return
		}
	}

	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Thao tác bảo mật chưa thành công", err.Error()), true, deferred, modalErrorButtons(data.CustomID))
		return
	}
	if verified, _ := out["ok"].(bool); data.CustomID == modalSecVerifyPIN && verified && c.bus != nil && user != nil {
		ctx, cancel := context.WithTimeout(c.ctx, 3*time.Second)
		defer cancel()
		if err := c.bus.PublishInbound(ctx, bus.InboundMessage{
			RootPINVerified: true,
			Context: bus.InboundContext{
				Channel: c.Name(), ChatID: ic.ChannelID, SpaceID: ic.GuildID, SenderID: user.ID,
			},
		}); err != nil {
			logger.WarnCF("discord", "Unable to notify agent of Root PIN verification", map[string]any{"error": err.Error()})
		}
	}
	c.finishSecurityModalSuccess(s, ic, data.CustomID, out, deferred)
}

func modalErrorButtons(customID string) discordgo.MessageComponent {
	switch customID {
	case modalNPUnlock:
		return uiActionRow(uiButton("ui:modal:np-unlock", "Nhập lại mã PIN", discordgo.PrimaryButton), uiButton("ui:go:sec-otp-request", "Quên mã PIN (gửi OTP)", discordgo.SecondaryButton))
	case modalNPSetPIN:
		return uiActionRow(uiButton("ui:modal:np-set-pin", "Thử đặt lại PIN", discordgo.PrimaryButton))
	case modalMemoConnect:
		return uiActionRow(uiButton("ui:modal:memo-connect", "Thử kết nối lại", discordgo.PrimaryButton))
	case modalWLConnect:
		return uiActionRow(uiButton("ui:modal:wl-connect", "Thử kết nối lại", discordgo.PrimaryButton))
	case modalRouterAddKey:
		return uiActionRow(uiButton("ui:modal:router-add-key", "Thử thêm lại", discordgo.PrimaryButton))
	case modalSecVerifyPIN:
		return uiActionRow(uiButton("ui:modal:sec-verify-pin", "Nhập lại mã PIN", discordgo.PrimaryButton), uiButton("ui:go:sec-otp-request", "Quên mã PIN", discordgo.SecondaryButton))
	case modalSecResetPIN:
		return uiActionRow(uiButton("ui:modal:sec-reset-pin", "Nhập lại OTP & PIN", discordgo.PrimaryButton), uiButton("ui:sec:otp_send:reset_pin", "Gửi mã OTP mới", discordgo.SecondaryButton))
	case modalSecChangePIN:
		return uiActionRow(uiButton("ui:modal:sec-change-pin", "Nhập lại", discordgo.PrimaryButton), uiButton("ui:sec:otp_send:change_pin", "Gửi mã OTP mới", discordgo.SecondaryButton))
	case modalBackupSetKey:
		return uiActionRow(uiButton("ui:modal:backup-set-key", "Thử lưu lại", discordgo.PrimaryButton))
	default:
		if strings.HasPrefix(customID, modalBackupRestorePrefix) {
			return uiActionRow(uiButton("ui:go:backup-restore", "Mở lại bảng Sao lưu", discordgo.PrimaryButton), uiButton("ui:modal:backup-set-key", "Lưu khóa Age", discordgo.SecondaryButton))
		}
		return uiActionRow(uiButton("ui:go:fxz", "Mở Bảng điều khiển", discordgo.SecondaryButton))
	}
}

func (c *DiscordChannel) finishSecurityModalSuccess(s *discordgo.Session, ic *discordgo.InteractionCreate, customID string, out map[string]any, deferred bool) {
	msg := uiStr(out, "message")
	if msg == "" {
		msg = "Đã xác nhận và lưu mã hóa thành công trên máy chủ."
	}

	switch customID {
	case modalNPSetPIN:
		embed := uiSuccessEmbed("Đã cập nhật mã PIN Root", msg, "Mã PIN luôn được mã hóa an toàn")
		c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
			uiButton("ui:modal:np-unlock", "Mở khóa phiên 30 ngày", discordgo.PrimaryButton),
			uiButton("ui:modal:sec-verify-pin", "Xác thực thao tác 5 phút", discordgo.SecondaryButton),
		))
	case modalNPUnlock:
		embed := uiSuccessEmbed("Đã mở khóa quyền quản trị Root", msg, "Phiên có hiệu lực trong 30 ngày")
		c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
			uiButton("ui:go:np-status", "Tổng quan NodePilot", discordgo.PrimaryButton),
			uiButton("ui:go:vps-start", "Khởi động dịch vụ", discordgo.SecondaryButton),
			uiButton("ui:go:np-lock", "Khóa phiên ngay", discordgo.DangerButton),
		))
	case modalMemoConnect:
		if uiStr(out, "stage") == "need_link_confirm" && uiStr(out, "link_url") != "" {
			embed := uiEmbed("🔗 Xác nhận liên kết MemoStack", msg, uiColorPrimary, nil, "Liên kết riêng tư có hiệu lực trong 10 phút")
			c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
				uiLinkButton("Xác nhận kết nối MemoStack", uiStr(out, "link_url")),
				uiButton("ui:memo:accounts", "Xem tài khoản đã nối", discordgo.SecondaryButton),
			))
			return
		}
		embed := uiSuccessEmbed("Đã kết nối tài khoản MemoStack", msg, "Sẵn sàng đồng bộ ghi chú")
		c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
			uiButton("ui:memo:list", "Xem ghi chú gần đây", discordgo.PrimaryButton),
			uiButton("ui:modal:memo-add", "Tạo ghi chú mới", discordgo.SuccessButton),
			uiLinkButton("Mở MemoStack", memoStackWebURL),
		))
	case modalWLConnect:
		embed := uiSuccessEmbed("Đã kết nối tài khoản WaveLink", msg, "Sẵn sàng nhập và phát âm thanh")
		c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
			uiButton("ui:media:wl:stats", "Xem thống kê WaveLink", discordgo.PrimaryButton),
			uiButton("ui:modal:wl-import", "Nhập bài từ YouTube", discordgo.SuccessButton),
			uiLinkButton("Mở WaveLink", wavelinkWebURL),
		))
	case modalRouterAddKey:
		embed := uiSuccessEmbed("Đã thêm API Key vào 9Router", msg, "API Key đã được lưu mã hóa trên máy chủ")
		c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
			uiButton("ui:work:quota", "Xem hạn mức AI", discordgo.PrimaryButton),
			uiButton("ui:modal:router-add-key", "Thêm API Key khác", discordgo.SecondaryButton),
			uiLinkButton("Mở bảng 9Router", nineRouterWebURL),
		))
	case modalSecVerifyPIN:
		embed := uiSuccessEmbed("Đã xác thực mã PIN bảo mật", msg, "Mở khóa thao tác nhạy cảm trong 5 phút")
		c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
			uiButton("ui:infra:vitals:all", "Kiểm tra máy chủ", discordgo.PrimaryButton),
			uiButton("ui:go:vps-restart", "Khởi động lại dịch vụ", discordgo.SecondaryButton),
		))
	case modalSecResetPIN, modalSecChangePIN:
		embed := uiSuccessEmbed("Đã cập nhật mã PIN Root", msg, "Xác thực 2 lớp hoàn tất")
		c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
			uiButton("ui:modal:np-unlock", "Mở khóa phiên 30 ngày", discordgo.PrimaryButton),
		))
	case modalBackupSetKey:
		embed := uiSuccessEmbed("Đã lưu khóa giải mã sao lưu", msg, "Khóa Age đã được mã hóa trong Vault")
		c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
			uiButton("ui:go:backup-list", "Xem bản sao lưu", discordgo.PrimaryButton),
			uiButton("ui:go:backup-restore", "Kiểm tra / Khôi phục", discordgo.SecondaryButton),
		))
	default:
		if strings.HasPrefix(customID, modalGooglePasteCodePrefix) {
			embed := uiSuccessEmbed("Đã kết nối Google thành công", msg, "Gmail · Lịch Google · YouTube đã sẵn sàng")
			c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
				uiButton("ui:go:yt-watch", "Theo dõi nguồn YouTube", discordgo.PrimaryButton),
				uiButton("ui:go:fxz", "Mở Bảng điều khiển", discordgo.SecondaryButton),
			))
			return
		}
		if strings.HasPrefix(customID, modalBackupRestorePrefix) {
			embed := uiSuccessEmbed("Hoàn tất tác vụ sao lưu", msg, "Kết quả từ Google Drive")
			c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
				uiButton("ui:go:backup-list", "Danh sách sao lưu", discordgo.PrimaryButton),
				uiButton("ui:infra:vitals:all", "Kiểm tra máy chủ", discordgo.SecondaryButton),
			))
			return
		}
		embed := uiSuccessEmbed("Hoàn tất thao tác", msg, "")
		c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
			uiButton("ui:go:fxz", "Mở Bảng điều khiển", discordgo.SecondaryButton),
		))
	}
}

func (c *DiscordChannel) deferInteractionResponse(s *discordgo.Session, ic *discordgo.InteractionCreate, ephemeral bool) bool {
	if s == nil || ic == nil || ic.Interaction == nil {
		return false
	}
	var flags discordgo.MessageFlags
	if ephemeral || isEphemeralUIMessage(ic) {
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
	components := c.withUIBack(ic, nil)
	if _, err := s.InteractionResponseEdit(ic.Interaction, &discordgo.WebhookEdit{
		Content:         &content,
		Components:      &components,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}); err != nil {
		logger.WarnCF("discord", "Failed to edit deferred interaction response", map[string]any{"error": err.Error()})
	}
}

func buildGoogleConnectCardPayload(out map[string]any) (string, []*discordgo.MessageEmbed, []discordgo.MessageComponent) {
	alreadyHealthy, _ := out["already_healthy"].(bool)
	hasDefaultJSON, _ := out["has_default_json"].(bool)
	sessionID, _ := out["session_id"].(string)
	loginURL, _ := out["login_url"].(string)
	forceLoginURL, _ := out["force_login_url"].(string)
	portalURL, _ := out["portal_url"].(string)
	existingEmail, _ := out["existing_email"].(string)
	clientSource, _ := out["client_source"].(string)
	clientType, _ := out["client_type"].(string)
	redirectURI, _ := out["redirect_uri"].(string)
	msg, _ := out["message"].(string)

	acctLabel := "Chưa kết nối"
	if strings.TrimSpace(existingEmail) != "" {
		acctLabel = "`" + strings.TrimSpace(existingEmail) + "`"
	}

	sourceLabel := "Tự nhập (Vault)"
	if clientSource == "default_json" {
		if clientType == "web" {
			sourceLabel = "Mặc định Web OAuth (`web`)"
		} else if clientType != "" {
			sourceLabel = fmt.Sprintf("Mặc định (`%s`)", clientType)
		} else {
			sourceLabel = "Mặc định"
		}
	}

	isDomainCB := strings.HasPrefix(strings.ToLower(strings.TrimSpace(redirectURI)), "https://")
	callbackLabel := "Localhost (dán fallback ngay bên dưới)"
	if isDomainCB {
		callbackLabel = "Tự động qua HTTPS domain"
	}

	color := 0x5865F2
	if alreadyHealthy {
		color = 0x22C55E
	}

	desc := strings.TrimSpace(msg)
	if desc == "" {
		desc = "Chọn nút **Đăng nhập Google** để cấp quyền Gmail, Google Calendar & YouTube."
	}

	embed := &discordgo.MessageEmbed{
		Title:       "🔐 Kết nối Google OAuth 2.0",
		Description: desc,
		Color:       color,
		Fields: []*discordgo.MessageEmbedField{
			{Name: "Tài khoản", Value: acctLabel, Inline: true},
			{Name: "Client OAuth", Value: sourceLabel, Inline: true},
			{Name: "Callback", Value: callbackLabel, Inline: true},
		},
		Footer: &discordgo.MessageEmbedFooter{
			Text: "Chống tràn 100 Refresh Token · Tái sử dụng token an toàn",
		},
	}

	var row1 []discordgo.MessageComponent
	primaryLogin := strings.TrimSpace(loginURL)
	loginLabel := "Đăng nhập Google (1 chạm)"
	if alreadyHealthy && strings.TrimSpace(forceLoginURL) != "" {
		primaryLogin = strings.TrimSpace(forceLoginURL)
		loginLabel = "Cấp lại Token / Đổi tài khoản"
	}
	if primaryLogin != "" {
		row1 = append(row1, discordgo.Button{
			Label: loginLabel,
			Style: discordgo.LinkButton,
			URL:   primaryLogin,
		})
	}
	if strings.TrimSpace(portalURL) != "" {
		row1 = append(row1, discordgo.Button{
			Label: "Mở Cổng Web UI",
			Style: discordgo.LinkButton,
			URL:   strings.TrimSpace(portalURL),
		})
	}
	if strings.TrimSpace(sessionID) != "" {
		pasteLabel := "Dán link fallback / mã code"
		pasteStyle := discordgo.PrimaryButton
		if isDomainCB {
			pasteLabel = "Dán mã thủ công (dự phòng)"
			pasteStyle = discordgo.SecondaryButton
		}
		row1 = append(row1, discordgo.Button{
			Label:    pasteLabel,
			Style:    pasteStyle,
			CustomID: btnGooglePasteCodePrefix + strings.TrimSpace(sessionID),
		})
	}

	row2 := []discordgo.MessageComponent{
		discordgo.Button{
			Label:    "Tự nhập Client ID & Secret",
			Style:    discordgo.SecondaryButton,
			CustomID: btnGoogleCustomClient,
		},
	}
	if hasDefaultJSON {
		row2 = append(row2, discordgo.Button{
			Label:    "Dùng OAuth mặc định",
			Style:    discordgo.SecondaryButton,
			CustomID: btnGoogleUseDefault,
		})
	}

	var components []discordgo.MessageComponent
	if len(row1) > 0 {
		components = append(components, discordgo.ActionsRow{Components: row1})
	}
	components = append(components, discordgo.ActionsRow{Components: row2})

	return "", []*discordgo.MessageEmbed{embed}, components
}

func (c *DiscordChannel) finishGoogleConnectCard(s *discordgo.Session, ic *discordgo.InteractionCreate, out map[string]any, callErr error, deferred bool) {
	if s == nil || ic == nil || ic.Interaction == nil {
		return
	}
	if callErr != nil {
		errContent := fmt.Sprintf("Không thể khởi tạo Google OAuth: %s", callErr.Error())
		errComponents := []discordgo.MessageComponent{
			discordgo.ActionsRow{
				Components: []discordgo.MessageComponent{
					discordgo.Button{
						Label:    "Tự nhập Client ID & Secret",
						Style:    discordgo.PrimaryButton,
						CustomID: btnGoogleCustomClient,
					},
					discordgo.Button{
						Label:    "Dùng OAuth mặc định",
						Style:    discordgo.SecondaryButton,
						CustomID: btnGoogleUseDefault,
					},
				},
			},
		}
		errComponents = c.withUIBack(ic, filterNonEmptyRows(errComponents...))
		if deferred {
			_, _ = s.InteractionResponseEdit(ic.Interaction, &discordgo.WebhookEdit{
				Content:    &errContent,
				Components: &errComponents,
			})
		} else {
			_ = s.InteractionRespond(ic.Interaction, &discordgo.InteractionResponse{
				Type: discordgo.InteractionResponseChannelMessageWithSource,
				Data: &discordgo.InteractionResponseData{
					Content:    errContent,
					Components: errComponents,
					Flags:      discordgo.MessageFlagsEphemeral,
				},
			})
		}
		return
	}

	content, embeds, components := buildGoogleConnectCardPayload(out)
	components = c.withUIBack(ic, filterNonEmptyRows(components...))
	if deferred {
		if _, err := s.InteractionResponseEdit(ic.Interaction, &discordgo.WebhookEdit{
			Content:    &content,
			Embeds:     &embeds,
			Components: &components,
		}); err != nil {
			logger.WarnCF("discord", "Failed to edit google-connect card", map[string]any{"error": err.Error()})
		}
		return
	}
	_ = s.InteractionRespond(ic.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content:    content,
			Embeds:     embeds,
			Components: components,
			Flags:      discordgo.MessageFlagsEphemeral,
		},
	})
}

func (c *DiscordChannel) handleComponentInteraction(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User) {
	cid := ic.MessageComponentData().CustomID
	switch {
	case strings.HasPrefix(cid, uiBackPrefix):
		c.restoreUIView(s, ic, user, strings.TrimPrefix(cid, uiBackPrefix))
	case strings.HasPrefix(cid, uiTransferPrefix):
		c.transferUICommand(s, ic, user, strings.TrimPrefix(cid, uiTransferPrefix), ic.MessageComponentData().Values)
	case strings.HasPrefix(cid, uiResumePrefix):
		c.resumeUICommand(s, ic, user, strings.TrimPrefix(cid, uiResumePrefix))
	case strings.HasPrefix(cid, commandButtonPrefix):
		c.handleCommandButton(s, ic, user, strings.TrimPrefix(cid, commandButtonPrefix))
	case strings.HasPrefix(cid, "ui:"):
		c.handleUIComponent(s, ic, user)
	case strings.HasPrefix(cid, "yt-watch:"):
		c.handleYouTubeWatchComponent(s, ic, user)
	case cid == btnGoogleCustomClient:
		customID, title, rows, ok := fxzModalSpec("google-custom-client")
		if ok {
			c.respondModal(s, ic, customID, title, rows)
		}
	case cid == btnGoogleUseDefault:
		deferred := s.InteractionRespond(ic.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseDeferredMessageUpdate,
		}) == nil
		out, err := callVaultInternalAPI("/internal/vault/google/oauth-start", map[string]any{
			"guild_id":    ic.GuildID,
			"channel_id":  ic.ChannelID,
			"use_default": true,
		})
		c.finishGoogleConnectCard(s, ic, out, err, deferred)
	case strings.HasPrefix(cid, btnGooglePasteCodePrefix):
		sid := strings.TrimPrefix(cid, btnGooglePasteCodePrefix)
		_, title, rows, ok := fxzModalSpec("google-paste-code")
		if ok {
			c.respondModal(s, ic, modalGooglePasteCodePrefix+sid, title, rows)
		}
	default:
		c.sendInteractionCard(s, ic, uiErrorEmbed("Thao tác đã cũ", "Nút bấm này không còn hiệu lực. Hãy mở lại Bảng điều khiển."), true, false,
			uiActionRow(uiButton("ui:go:fxz", "Mở Bảng điều khiển", discordgo.PrimaryButton)))
	}
}
