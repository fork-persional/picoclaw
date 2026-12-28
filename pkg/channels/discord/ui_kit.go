package discord

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"

	"github.com/sipeed/picoclaw/pkg/logger"
)

const (
	uiAPIPath = "/internal/ui/action"

	uiColorPrimary = 0x4F46E5 // Indigo
	uiColorSuccess = 0x22C55E // Emerald
	uiColorWarn    = 0xF59E0B // Amber
	uiColorDanger  = 0xEF4444 // Rose
	uiColorPurple  = 0x8B5CF6 // Violet
	uiColorSky     = 0x0EA5E9 // Sky

	uiDraftTTL      = 15 * time.Minute
	uiPendingCmdTTL = 4 * time.Minute
)

type uiDraftEntry struct {
	Kind      string
	Data      map[string]any
	ExpiresAt time.Time
}

type pendingCommandAction struct {
	Command   string
	ExpiresAt time.Time
}

type discordUIStore struct {
	mu          sync.Mutex
	drafts      map[string]uiDraftEntry
	pendingCmds map[string]pendingCommandAction
}

func newDiscordUIStore() *discordUIStore {
	return &discordUIStore{
		drafts:      make(map[string]uiDraftEntry),
		pendingCmds: make(map[string]pendingCommandAction),
	}
}

func (s *discordUIStore) putDraft(kind string, data map[string]any) string {
	if s == nil {
		return ""
	}
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	token := hex.EncodeToString(b)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, v := range s.drafts {
		if now.After(v.ExpiresAt) {
			delete(s.drafts, k)
		}
	}
	if len(s.drafts) >= 64 {
		// Evict oldest entry to stay strictly memory-bounded.
		var oldestKey string
		var oldestTime time.Time
		for k, v := range s.drafts {
			if oldestKey == "" || v.ExpiresAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.ExpiresAt
			}
		}
		if oldestKey != "" {
			delete(s.drafts, oldestKey)
		}
	}
	s.drafts[token] = uiDraftEntry{
		Kind:      kind,
		Data:      data,
		ExpiresAt: now.Add(uiDraftTTL),
	}
	return token
}

func (s *discordUIStore) putDraftWithToken(token, kind string, data map[string]any) {
	if s == nil || strings.TrimSpace(token) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drafts[token] = uiDraftEntry{
		Kind:      kind,
		Data:      data,
		ExpiresAt: time.Now().Add(uiDraftTTL),
	}
}

func (s *discordUIStore) getDraft(token string) (uiDraftEntry, bool) {
	if s == nil || strings.TrimSpace(token) == "" {
		return uiDraftEntry{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.drafts[token]
	if !ok || time.Now().After(entry.ExpiresAt) {
		delete(s.drafts, token)
		return uiDraftEntry{}, false
	}
	return entry, true
}

func (s *discordUIStore) deleteDraft(token string) {
	if s == nil || token == "" {
		return
	}
	s.mu.Lock()
	delete(s.drafts, token)
	s.mu.Unlock()
}

func (s *discordUIStore) setPendingCommand(chatID, cmd string) {
	if s == nil || strings.TrimSpace(chatID) == "" || strings.TrimSpace(cmd) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, v := range s.pendingCmds {
		if now.After(v.ExpiresAt) {
			delete(s.pendingCmds, k)
		}
	}
	s.pendingCmds[chatID] = pendingCommandAction{
		Command:   strings.ToLower(strings.TrimSpace(cmd)),
		ExpiresAt: now.Add(uiPendingCmdTTL),
	}
}

func (s *discordUIStore) takePendingCommand(chatID string) string {
	if s == nil || strings.TrimSpace(chatID) == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.pendingCmds[chatID]
	if !ok {
		return ""
	}
	delete(s.pendingCmds, chatID)
	if time.Now().After(v.ExpiresAt) {
		return ""
	}
	return v.Command
}

func (c *DiscordChannel) ensureUIStore() *discordUIStore {
	if c.uiStore == nil {
		c.uiStore = newDiscordUIStore()
	}
	return c.uiStore
}

func uiTruncate(s string, maxRunes int) string {
	cleaned := strings.TrimSpace(s)
	if maxRunes <= 0 || cleaned == "" {
		return ""
	}
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	if maxRunes <= 1 {
		return string(runes[:maxRunes])
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

func uiOneLine(s string, maxRunes int) string {
	return uiTruncate(strings.Join(strings.Fields(s), " "), maxRunes)
}

func uiButton(customID, label string, style discordgo.ButtonStyle) discordgo.Button {
	return discordgo.Button{
		CustomID: uiTruncateBytes(customID, 100),
		Label:    uiOneLine(label, 80),
		Style:    style,
	}
}

func uiLinkButton(label, rawURL string) discordgo.Button {
	return discordgo.Button{
		Label: uiOneLine(label, 80),
		Style: discordgo.LinkButton,
		URL:   strings.TrimSpace(rawURL),
	}
}

func uiTruncateBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	out := s[:maxBytes]
	for len(out) > 0 && !utf8.ValidString(out) {
		out = out[:len(out)-1]
	}
	return out
}

func uiActionRow(items ...discordgo.MessageComponent) discordgo.ActionsRow {
	var clean []discordgo.MessageComponent
	for _, it := range items {
		if it == nil {
			continue
		}
		if btn, ok := it.(discordgo.Button); ok {
			if btn.Label == "" {
				continue
			}
			if btn.Style == discordgo.LinkButton {
				if btn.URL == "" {
					continue
				}
				btn.CustomID = ""
			} else if btn.CustomID == "" {
				continue
			}
			it = btn
		}
		clean = append(clean, it)
		if len(clean) >= 5 {
			break
		}
	}
	return discordgo.ActionsRow{Components: clean}
}

func uiSelectMenuRow(customID, placeholder string, options []discordgo.SelectMenuOption) discordgo.ActionsRow {
	seen := make(map[string]bool, len(options))
	hasDefault := false
	clean := make([]discordgo.SelectMenuOption, 0, min(len(options), 25))
	for _, opt := range options {
		val := strings.TrimSpace(opt.Value)
		lbl := uiOneLine(opt.Label, 100)
		if val == "" || lbl == "" || len(val) > 100 || seen[val] {
			continue
		}
		seen[val] = true
		opt.Value = val
		opt.Label = lbl
		if opt.Description != "" {
			opt.Description = uiOneLine(opt.Description, 100)
		}
		if opt.Default {
			if hasDefault {
				opt.Default = false
			} else {
				hasDefault = true
			}
		}
		clean = append(clean, opt)
		if len(clean) >= 25 {
			break
		}
	}
	return discordgo.ActionsRow{
		Components: []discordgo.MessageComponent{
			discordgo.SelectMenu{
				CustomID:    uiTruncateBytes(customID, 100),
				Placeholder: uiOneLine(placeholder, 150),
				Options:     clean,
				MaxValues:   1,
			},
		},
	}
}

func uiEmbed(title, desc string, color int, fields []*discordgo.MessageEmbedField, footer string) *discordgo.MessageEmbed {
	cleanFields := make([]*discordgo.MessageEmbedField, 0, min(len(fields), 25))
	for _, f := range fields {
		if f == nil {
			continue
		}
		name := uiTruncate(f.Name, 256)
		val := uiTruncate(f.Value, 1024)
		if name == "" {
			name = "\u200b"
		}
		if val == "" {
			val = "—"
		}
		cleanFields = append(cleanFields, &discordgo.MessageEmbedField{
			Name:   name,
			Value:  val,
			Inline: f.Inline,
		})
		if len(cleanFields) >= 25 {
			break
		}
	}
	e := &discordgo.MessageEmbed{
		Title:       uiTruncate(title, 256),
		Description: uiTruncate(desc, 3800),
		Color:       color,
		Fields:      cleanFields,
	}
	if ft := strings.TrimSpace(footer); ft != "" {
		e.Footer = &discordgo.MessageEmbedFooter{Text: uiTruncate(ft, 2048)}
	}
	return e
}

func uiSuccessEmbed(title, desc, footer string) *discordgo.MessageEmbed {
	return uiEmbed("✅ "+strings.TrimPrefix(title, "✅ "), desc, uiColorSuccess, nil, footer)
}

func uiErrorEmbed(title, desc string) *discordgo.MessageEmbed {
	return uiEmbed("⚠️ "+strings.TrimPrefix(title, "⚠️ "), desc, uiColorDanger, nil, "Bấm nút bên dưới để thử lại hoặc quay về bảng điều khiển")
}

func filterNonEmptyRows(rows ...discordgo.MessageComponent) []discordgo.MessageComponent {
	var out []discordgo.MessageComponent
	seenCustomIDs := make(map[string]bool)
	for _, r := range rows {
		if r == nil {
			continue
		}
		ar, ok := r.(discordgo.ActionsRow)
		if !ok {
			continue
		}
		if len(ar.Components) == 0 {
			continue
		}
		cleanChildren := make([]discordgo.MessageComponent, 0, len(ar.Components))
		for _, child := range ar.Components {
			switch item := child.(type) {
			case discordgo.Button:
				if item.Label == "" {
					continue
				}
				if item.Style == discordgo.LinkButton {
					if item.URL == "" {
						continue
					}
					item.CustomID = ""
				} else {
					if item.CustomID == "" {
						continue
					}
					if seenCustomIDs[item.CustomID] {
						logger.WarnCF("discord", "Dropped duplicate button CustomID in message", map[string]any{"custom_id": item.CustomID})
						continue
					}
					seenCustomIDs[item.CustomID] = true
				}
				cleanChildren = append(cleanChildren, item)
			case discordgo.SelectMenu:
				if item.CustomID == "" || len(item.Options) == 0 {
					continue
				}
				if seenCustomIDs[item.CustomID] {
					logger.WarnCF("discord", "Dropped duplicate select CustomID in message", map[string]any{"custom_id": item.CustomID})
					continue
				}
				seenCustomIDs[item.CustomID] = true
				cleanChildren = append(cleanChildren, item)
			default:
				cleanChildren = append(cleanChildren, child)
			}
			if len(cleanChildren) >= 5 {
				break
			}
		}
		if len(cleanChildren) == 0 {
			continue
		}
		out = append(out, discordgo.ActionsRow{Components: cleanChildren})
		if len(out) >= 5 {
			break
		}
	}
	return out
}

func (c *DiscordChannel) sendInteractionCard(s *discordgo.Session, ic *discordgo.InteractionCreate, embed *discordgo.MessageEmbed, ephemeral, deferred bool, rows ...discordgo.MessageComponent) {
	if s == nil || ic == nil || ic.Interaction == nil {
		return
	}
	embeds := []*discordgo.MessageEmbed{}
	if embed != nil {
		embeds = []*discordgo.MessageEmbed{embed}
	}
	components := c.withUIBack(ic, filterNonEmptyRows(rows...))
	empty := ""
	if deferred {
		if _, err := s.InteractionResponseEdit(ic.Interaction, &discordgo.WebhookEdit{
			Content:         &empty,
			Embeds:          &embeds,
			Components:      &components,
			AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
		}); err != nil {
			logger.WarnCF("discord", "Failed to edit interaction card; retrying without components", map[string]any{"error": err.Error()})
			noComps := []discordgo.MessageComponent{}
			_, _ = s.InteractionResponseEdit(ic.Interaction, &discordgo.WebhookEdit{
				Content:         &empty,
				Embeds:          &embeds,
				Components:      &noComps,
				AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
			})
		}
		return
	}
	var flags discordgo.MessageFlags
	if ephemeral || isEphemeralUIMessage(ic) {
		flags = discordgo.MessageFlagsEphemeral
	}
	if err := s.InteractionRespond(ic.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Embeds:          embeds,
			Components:      components,
			Flags:           flags,
			AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
		},
	}); err != nil {
		logger.WarnCF("discord", "Failed to respond interaction card", map[string]any{"error": err.Error()})
	}
}

func (c *DiscordChannel) deferComponentUpdate(s *discordgo.Session, ic *discordgo.InteractionCreate) bool {
	if s == nil || ic == nil || ic.Interaction == nil {
		return false
	}
	return s.InteractionRespond(ic.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredMessageUpdate,
	}) == nil
}

func callUIAPI(action string, extra map[string]any) (map[string]any, error) {
	return callUIAPIWithTimeout(action, extra, 25*time.Second)
}

func callUIAPIWithTimeout(action string, extra map[string]any, timeout time.Duration) (map[string]any, error) {
	payload := map[string]any{"action": action}
	for k, v := range extra {
		payload[k] = v
	}
	return callVaultInternalAPIWithTimeout(uiAPIPath, payload, timeout)
}

func modalParagraphRow(customID, label, placeholder, value string, required bool, maxLen int) discordgo.ActionsRow {
	return discordgo.ActionsRow{
		Components: []discordgo.MessageComponent{
			discordgo.TextInput{
				CustomID:    customID,
				Label:       uiTruncate(label, 45),
				Style:       discordgo.TextInputParagraph,
				Placeholder: uiTruncate(placeholder, 100),
				Value:       value,
				Required:    required,
				MaxLength:   maxLen,
			},
		},
	}
}

// --- Human-readable Vietnamese display maps (never expose raw codes or IDs) ---

func friendlyCommandName(cmd string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(cmd), "/")) {
	case "check-server":
		return "Kiểm tra máy chủ"
	case "ram":
		return "Tài nguyên CPU, RAM & Ổ đĩa"
	case "services":
		return "Dịch vụ hệ thống"
	case "docker":
		return "Ứng dụng Docker"
	case "tunnels":
		return "Đường dẫn truy cập nhanh"
	case "daily-report":
		return "Báo cáo tổng hợp hôm nay"
	case "morning":
		return "Bản tin buổi sáng"
	case "evening":
		return "Bản tin tổng kết cuối ngày"
	case "weather":
		return "Dự báo thời tiết"
	case "set-weather":
		return "Cài đặt khu vực thời tiết"
	case "jira":
		return "Công việc Jira"
	case "lark":
		return "Lịch học Lark Base"
	case "watch-repo":
		return "Theo dõi kho mã nguồn GitHub"
	case "unwatch-repo":
		return "Bỏ theo dõi kho mã nguồn"
	case "watch-pr":
		return "Theo dõi Pull Request"
	case "unwatch-pr":
		return "Bỏ theo dõi Pull Request"
	case "list-watch":
		return "Danh sách theo dõi GitHub"
	case "pr-review":
		return "Chi tiết Pull Request"
	case "pr-limit":
		return "Giới hạn thông báo PR mỗi ngày"
	case "save-note":
		return "Lưu ghi chú hệ thống"
	case "notes":
		return "Ghi chú hệ thống đã lưu"
	case "memory":
		return "Trí nhớ tự học"
	case "forget":
		return "Xóa mục trí nhớ"
	case "reflect":
		return "Đúc kết thói quen gần đây"
	case "np-set-pin":
		return "Đặt / Đổi mã PIN Root"
	case "np-unlock":
		return "Mở khóa quyền Root"
	case "np-lock":
		return "Khóa phiên quyền Root"
	case "np-status":
		return "Tổng quan NodePilot"
	case "np-metrics":
		return "Lịch sử tải hệ thống"
	case "np-audit":
		return "Nhật ký vận hành hệ thống"
	case "np-logs":
		return "Nhật ký hoạt động dịch vụ"
	case "vps-start":
		return "Khởi động dịch vụ VPS"
	case "vps-restart":
		return "Khởi động lại dịch vụ VPS"
	case "vps-boot-history":
		return "Lịch sử khởi động máy chủ"
	case "quota":
		return "Hạn mức AI 9Router"
	case "yt-my-playlists":
		return "Danh sách phát YouTube"
	case "yt-watch":
		return "Theo dõi nguồn YouTube"
	case "yt-unwatch":
		return "Ngừng theo dõi nguồn YouTube"
	case "yt-list":
		return "Nguồn YouTube đang theo dõi"
	case "yt-sync":
		return "Đồng bộ YouTube vào WaveLink"
	case "wl-connect":
		return "Kết nối tài khoản WaveLink"
	case "wl-import":
		return "Nhập bài hát từ YouTube"
	case "wl-list":
		return "Thư viện âm thanh WaveLink"
	case "wl-stats":
		return "Thống kê thư viện WaveLink"
	case "memo-connect":
		return "Kết nối tài khoản MemoStack"
	case "memo-accounts":
		return "Tài khoản MemoStack"
	case "memo-search":
		return "Tìm kiếm ghi chú MemoStack"
	case "memo-list":
		return "Danh sách ghi chú MemoStack"
	case "memo-read":
		return "Đọc ghi chú MemoStack"
	case "memo-add":
		return "Tạo ghi chú MemoStack"
	case "cr-connect":
		return "Kết nối Cloudreve"
	case "cr-status":
		return "Trạng thái và dung lượng Cloudreve"
	case "cr-ls":
		return "Duyệt thư mục Cloudreve"
	case "cr-search":
		return "Tìm kiếm tệp Cloudreve"
	case "cr-mkdir":
		return "Tạo thư mục Cloudreve"
	case "cr-share":
		return "Tạo link chia sẻ Cloudreve"
	case "cr-shares":
		return "Danh sách link chia sẻ Cloudreve"
	case "router-oauth":
		return "Kết nối nhà cung cấp AI"
	case "router-add-key":
		return "Thêm API Key AI"
	case "google-connect":
		return "Kết nối tài khoản Google"
	case "sec-verify-pin":
		return "Xác thực mã PIN bảo mật"
	case "sec-otp-request":
		return "Gửi mã xác nhận OTP Gmail"
	case "sec-reset-pin":
		return "Khôi phục mã PIN Root"
	case "sec-change-pin":
		return "Đổi mã PIN Root 2 lớp"
	case "backup-list":
		return "Danh sách bản sao lưu"
	case "backup-set-key":
		return "Lưu khóa giải mã sao lưu"
	case "backup-restore":
		return "Khôi phục / Kiểm tra sao lưu"
	case "vc-join":
		return "Tham gia phòng thoại JARVIS"
	case "vc-leave":
		return "Rời phòng thoại JARVIS"
	case "clear-chat":
		return "Làm mới cuộc trò chuyện"
	case "fxz":
		return "Bảng điều khiển trung tâm"
	default:
		return "Tính năng trợ lý"
	}
}

func friendlyServiceName(raw string) string {
	norm := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), ".service"))
	switch norm {
	case "9router":
		return "9Router · Cổng AI"
	case "picoclaw":
		return "Chronos · Trợ lý Discord"
	case "webhook-bridge":
		return "Cầu kết nối & Webhook"
	case "tailscaled":
		return "Mạng riêng Tailscale"
	case "nginx":
		return "Cổng định tuyến Nginx"
	case "cloudflared-homeserver":
		return "Đường hầm Cloudflare"
	case "hscc-api":
		return "NodePilot · Quản trị máy chủ"
	case "mysql":
		return "Cơ sở dữ liệu MySQL"
	case "docker":
		return "Nền tảng Docker"
	case "wavelink-backend":
		return "WaveLink · Ứng dụng âm thanh"
	case "memostack-api":
		return "MemoStack · Dịch vụ ghi chú"
	case "memostack-db":
		return "MemoStack DB · Dữ liệu ghi chú"
	case "cloudreve-backend":
		return "Cloudreve · Kho tài liệu"
	case "homeserver-watchtower":
		return "Watchtower · Tự động cập nhật"
	default:
		return strings.TrimSpace(raw)
	}
}

func friendlyStackName(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "all":
		return "Toàn bộ hệ thống"
	case "memostack":
		return "MemoStack · Ứng dụng ghi chú"
	case "cloudreve":
		return "Cloudreve · Kho tài liệu"
	case "wavelink":
		return "WaveLink · Ứng dụng âm thanh"
	case "nodepilot":
		return "NodePilot · Quản trị máy chủ"
	case "tunnels":
		return "Đường dẫn Cloudflare"
	default:
		return friendlyServiceName(raw)
	}
}

func friendlyMemoryCategory(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "work":
		return "Công việc"
	case "study":
		return "Học tập"
	case "tech":
		return "Kỹ thuật"
	case "habit":
		return "Thói quen"
	case "goal":
		return "Mục tiêu"
	case "preference":
		return "Sở thích"
	case "security":
		return "Bảo mật"
	case "vps-jarvis":
		return "Vận hành máy chủ"
	case "":
		return "Tất cả nhóm"
	default:
		return cat
	}
}

func friendlyNoteCategory(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "study":
		return "Học tập"
	case "repo":
		return "Kho mã nguồn"
	case "rule":
		return "Quy tắc"
	case "general":
		return "Ghi chú chung"
	case "":
		return "Tất cả"
	default:
		return cat
	}
}

func friendlyBackupTarget(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "wavelink":
		return "WaveLink (Âm thanh)"
	case "memostack":
		return "MemoStack (Ghi chú)"
	case "infra":
		return "Hạ tầng máy chủ"
	case "all", "":
		return "Tất cả hệ thống"
	default:
		return t
	}
}

func friendlyBackupTier(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "weekly":
		return "Hằng tuần"
	case "monthly":
		return "Hằng tháng"
	default:
		return "Hằng ngày"
	}
}

func friendlyOTPPurpose(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "reset_pin":
		return "Khôi phục mã PIN Root"
	case "change_pin":
		return "Đổi mã PIN Root 2 lớp"
	case "change_password":
		return "Đổi mật khẩu tài khoản"
	case "restore_backup":
		return "Khôi phục bản sao lưu"
	default:
		return "Xác thực bảo mật"
	}
}

func friendlyJiraFilter(f string) string {
	switch strings.ToLower(strings.TrimSpace(f)) {
	case "todo":
		return "Cần làm"
	case "in_progress":
		return "Đang thực hiện"
	case "all":
		return "Tất cả"
	default:
		return "Đang xử lý"
	}
}

func friendlyServiceState(st string) string {
	low := strings.ToLower(strings.TrimSpace(st))
	switch {
	case low == "active" || strings.HasPrefix(low, "active"):
		return "🟢 Đang chạy"
	case strings.HasPrefix(low, "up") && strings.Contains(low, "unhealthy"):
		return "🟠 Đang chạy (cảnh báo)"
	case strings.HasPrefix(low, "up"):
		return "🟢 Đang chạy"
	case low == "activating" || strings.Contains(low, "starting"):
		return "🟡 Đang khởi động"
	case low == "inactive" || low == "dead" || strings.HasPrefix(low, "exited"):
		return "⚪ Đã dừng"
	case low == "failed":
		return "🔴 Gặp lỗi"
	default:
		if st == "" {
			return "⚪ Không rõ"
		}
		return st
	}
}

func uiStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func uiFloat(m map[string]any, key string) float64 {
	if m == nil {
		return 0
	}
	if v, ok := m[key].(float64); ok {
		return v
	}
	return 0
}

func uiInt(m map[string]any, key string) int {
	return int(uiFloat(m, key))
}

func uiBool(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	v, _ := m[key].(bool)
	return v
}

func uiMap(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	v, _ := m[key].(map[string]any)
	return v
}

func uiSlice(m map[string]any, key string) []any {
	if m == nil {
		return nil
	}
	v, _ := m[key].([]any)
	return v
}

// friendlyAIActionRow builds real interactive Discord buttons attached beneath LLM-synthesized replies.
func friendlyAIActionRow(cmd string) []discordgo.MessageComponent {
	switch strings.ToLower(strings.TrimSpace(cmd)) {
	case "daily-report", "morning", "evening":
		return []discordgo.MessageComponent{
			uiActionRow(
				uiButton("ui:ai:morning", "Bản tin sáng", discordgo.PrimaryButton),
				uiButton("ui:ai:evening", "Bản tin tối", discordgo.SecondaryButton),
				uiButton("ui:go:weather", "Thời tiết", discordgo.SecondaryButton),
				uiButton("ui:go:jira", "Công việc Jira", discordgo.SecondaryButton),
				uiButton("ui:go:lark", "Lịch học", discordgo.SecondaryButton),
			),
		}
	case "jira":
		return []discordgo.MessageComponent{
			uiActionRow(
				uiButton("ui:jira:active", "Đang xử lý", discordgo.PrimaryButton),
				uiButton("ui:jira:todo", "Cần làm", discordgo.SecondaryButton),
				uiButton("ui:jira:in_progress", "Đang thực hiện", discordgo.SecondaryButton),
				uiButton("ui:jira:all", "Tất cả", discordgo.SecondaryButton),
			),
		}
	case "lark":
		return []discordgo.MessageComponent{
			uiActionRow(
				uiButton("ui:lark:1", "Hôm nay", discordgo.PrimaryButton),
				uiButton("ui:lark:3", "3 ngày tới", discordgo.SecondaryButton),
				uiButton("ui:lark:7", "7 ngày tới", discordgo.SecondaryButton),
			),
		}
	case "reflect":
		return []discordgo.MessageComponent{
			uiActionRow(
				uiButton("ui:go:memory", "Xem trí nhớ tự học", discordgo.PrimaryButton),
				uiButton("ui:go:forget", "Xóa mục trí nhớ", discordgo.SecondaryButton),
				uiButton("ui:ai:reflect", "Đúc kết lại", discordgo.SecondaryButton),
			),
		}
	default:
		return nil
	}
}

func friendlyDispatchNotice(cmd string) string {
	name := friendlyCommandName(cmd)
	return fmt.Sprintf("Đang chuẩn bị **%s**, kết quả sẽ hiển thị ngay tại kênh này.", name)
}
