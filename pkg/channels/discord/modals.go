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
	modalNPSetPIN    = "fxz_modal_np_set_pin"
	modalNPUnlock    = "fxz_modal_np_unlock"
	modalMemoConnect = "fxz_modal_memo_connect"
	modalWLConnect   = "fxz_modal_wl_connect"
	modalYTConnect   = "fxz_modal_yt_connect"
)

var (
	secretPairRegex   = regexp.MustCompile(`(?i)\b(pin|password|passwd|pwd|mật\s*khẩu|mat\s*khau|matkhau|client_secret|secret|reset_key)\s*[:=]\s*\S+`)
	secretPrefixRegex = regexp.MustCompile(`(GOCSPX-[A-Za-z0-9_-]{8,}|gho_[A-Za-z0-9]{12,}|ghp_[A-Za-z0-9]{12,}|ATATT3[A-Za-z0-9_=:-]{12,}|sk-[A-Za-z0-9]{16,})`)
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
	base, tok := vaultAPIBaseAndToken()
	if tok == "" {
		return nil, fmt.Errorf("chưa cấu hình VAULT_INTERNAL_TOKEN trên picoclaw")
	}
	b, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-FXZ-Internal-Token", tok)
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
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
	return discordgo.ActionsRow{
		Components: []discordgo.MessageComponent{
			discordgo.TextInput{
				CustomID:    customID,
				Label:       label,
				Style:       discordgo.TextInputShort,
				Placeholder: placeholder,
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

	default:
		return "", "", nil, false
	}
}

func (c *DiscordChannel) maybeHandleSecretSlashCommand(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, cmdName string) bool {
	if cmdName == "np-lock" {
		out, err := callVaultInternalAPI("/internal/vault/pin/lock", map[string]string{"user_id": user.ID})
		if err != nil {
			c.respondInteractionText(s, ic, fmt.Sprintf("**[FXZ harness]** Lỗi khóa phiên Root: %s", err.Error()), true)
			return true
		}
		msg, _ := out["message"].(string)
		c.respondInteractionText(s, ic, "**[FXZ harness]** "+msg, true)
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
	default:
		c.respondInteractionText(s, ic, "**[FXZ harness]** Form xác thực không hợp lệ.", true)
		return
	}

	if err != nil {
		c.respondInteractionText(s, ic, fmt.Sprintf("**[FXZ harness]** Thao tác bảo mật thất bại: %s", err.Error()), true)
		return
	}
	msg, _ := out["message"].(string)
	if msg == "" {
		msg = "Đã xác nhận và lưu mã hóa thành công trên server."
	}
	c.respondInteractionText(s, ic, "**[FXZ harness]** "+msg, true)
}
