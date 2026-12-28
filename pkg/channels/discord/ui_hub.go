package discord

import (
	"fmt"
	"strings"

	"github.com/bwmarrin/discordgo"
)

type hubCategoryDef struct {
	Key     string
	Title   string
	Summary string
	Buttons []discordgo.Button
	Extra   []discordgo.Button
}

func hubCategories() []hubCategoryDef {
	return []hubCategoryDef{
		{
			Key:     "infra",
			Title:   "🖥️ Hạ tầng & Máy chủ VPS",
			Summary: "Kiểm tra tài nguyên, dịch vụ, ứng dụng Docker, đường dẫn truy cập và điều khiển từ xa.",
			Buttons: []discordgo.Button{
				uiButton("ui:go:check-server", "Kiểm tra máy chủ", discordgo.PrimaryButton),
				uiButton("ui:go:ram", "RAM & CPU", discordgo.SecondaryButton),
				uiButton("ui:go:services", "Dịch vụ hệ thống", discordgo.SecondaryButton),
				uiButton("ui:go:docker", "Docker", discordgo.SecondaryButton),
				uiButton("ui:go:tunnels", "Đường dẫn", discordgo.SecondaryButton),
			},
			Extra: []discordgo.Button{
				uiButton("ui:go:np-status", "NodePilot", discordgo.SecondaryButton),
				uiButton("ui:go:np-logs", "Xem nhật ký", discordgo.SecondaryButton),
				uiButton("ui:go:vps-start", "Khởi động VPS", discordgo.SuccessButton),
				uiButton("ui:go:vps-restart", "Khởi động lại", discordgo.SecondaryButton),
				uiButton("ui:go:vps-boot-history", "Lịch sử khởi động", discordgo.SecondaryButton),
			},
		},
		{
			Key:     "media",
			Title:   "🎵 YouTube & WaveLink",
			Summary: "Theo dõi danh sách phát YouTube, đồng bộ tự động và quản lý thư viện âm thanh WaveLink.",
			Buttons: []discordgo.Button{
				uiButton("ui:go:yt-watch", "Theo dõi YouTube", discordgo.PrimaryButton),
				uiButton("ui:go:yt-list", "Nguồn đang theo dõi", discordgo.SecondaryButton),
				uiButton("ui:go:yt-sync", "Đồng bộ ngay", discordgo.SuccessButton),
				uiButton("ui:go:yt-unwatch", "Ngừng theo dõi", discordgo.SecondaryButton),
			},
			Extra: []discordgo.Button{
				uiButton("ui:go:wl-stats", "Thống kê WaveLink", discordgo.SecondaryButton),
				uiButton("ui:go:wl-list", "Thư viện âm thanh", discordgo.SecondaryButton),
				uiButton("ui:modal:wl-import", "Nhập bài YouTube", discordgo.PrimaryButton),
				uiButton("ui:modal:wl-connect", "Kết nối WaveLink", discordgo.SecondaryButton),
			},
		},
		{
			Key:     "memo",
			Title:   "📝 Ghi chú MemoStack",
			Summary: "Xem, tìm kiếm, tạo mới và chỉnh sửa ghi chú MemoStack trực tiếp qua biểu mẫu an toàn.",
			Buttons: []discordgo.Button{
				uiButton("ui:go:memo-list", "Ghi chú gần đây", discordgo.PrimaryButton),
				uiButton("ui:modal:memo-add", "Tạo ghi chú mới", discordgo.SuccessButton),
				uiButton("ui:modal:memo-search", "Tìm ghi chú", discordgo.SecondaryButton),
				uiButton("ui:go:memo-read", "Chọn ghi chú đọc", discordgo.SecondaryButton),
			},
			Extra: []discordgo.Button{
				uiButton("ui:go:memo-accounts", "Tài khoản MemoStack", discordgo.SecondaryButton),
				uiButton("ui:modal:memo-connect", "Thêm tài khoản", discordgo.SecondaryButton),
			},
		},
		{
			Key:     "storage",
			Title:   "☁️ Kho tài liệu Cloudreve",
			Summary: "Quản lý tài liệu, file, folder công việc và dự án (ảnh và video cá nhân giữ ở MediaVault). Tải nhanh qua Tailscale HTTPS.",
			Buttons: []discordgo.Button{
				uiButton("ui:cr:status", "Dung lượng & Trạng thái", discordgo.PrimaryButton),
				uiButton("ui:cr:list", "Xem thư mục gốc", discordgo.SecondaryButton),
				uiButton("ui:modal:cr-search", "Tìm tệp", discordgo.SecondaryButton),
				uiButton("ui:modal:cr-mkdir", "Tạo thư mục", discordgo.SuccessButton),
			},
			Extra: []discordgo.Button{
				uiButton("ui:cr:shares", "Link chia sẻ", discordgo.SecondaryButton),
				uiButton("ui:modal:cr-share", "Tạo link share", discordgo.SecondaryButton),
				uiButton("ui:cr:connect", "Đăng nhập Cloudreve", discordgo.PrimaryButton),
			},
		},
		{
			Key:     "work",
			Title:   "☀️ Báo cáo, Thời tiết & Công việc",
			Summary: "Xem bản tin hằng ngày, thời tiết, bảng công việc Jira và lịch học trên Lark Base.",
			Buttons: []discordgo.Button{
				uiButton("ui:ai:daily-report", "Báo cáo hôm nay", discordgo.PrimaryButton),
				uiButton("ui:ai:morning", "Bản tin sáng", discordgo.SecondaryButton),
				uiButton("ui:ai:evening", "Bản tin tối", discordgo.SecondaryButton),
				uiButton("ui:go:weather", "Thời tiết", discordgo.SecondaryButton),
				uiButton("ui:go:set-weather", "Đổi khu vực", discordgo.SecondaryButton),
			},
			Extra: []discordgo.Button{
				uiButton("ui:go:jira", "Công việc Jira", discordgo.PrimaryButton),
				uiButton("ui:go:lark", "Lịch học", discordgo.SecondaryButton),
			},
		},
		{
			Key:     "github",
			Title:   "🔀 Theo dõi GitHub & Pull Request",
			Summary: "Quản lý danh sách kho mã nguồn, Pull Request đang theo dõi và giới hạn thông báo hằng ngày.",
			Buttons: []discordgo.Button{
				uiButton("ui:go:list-watch", "Danh sách theo dõi", discordgo.PrimaryButton),
				uiButton("ui:modal:watch-repo", "Theo dõi Repo", discordgo.SuccessButton),
				uiButton("ui:modal:watch-pr", "Theo dõi PR", discordgo.SecondaryButton),
				uiButton("ui:go:pr-review", "Xem chi tiết PR", discordgo.SecondaryButton),
			},
			Extra: []discordgo.Button{
				uiButton("ui:go:unwatch-repo", "Bỏ theo dõi Repo", discordgo.SecondaryButton),
				uiButton("ui:go:unwatch-pr", "Bỏ theo dõi PR", discordgo.SecondaryButton),
				uiButton("ui:go:pr-limit", "Đổi giới hạn/ngày", discordgo.SecondaryButton),
			},
		},
		{
			Key:     "memory",
			Title:   "🧠 Trí nhớ tự học & Ghi chú nhanh",
			Summary: "Xem những thói quen trợ lý đã ghi nhớ, xóa mục cũ hoặc lưu ghi chú nhanh vào hệ thống.",
			Buttons: []discordgo.Button{
				uiButton("ui:go:memory", "Trí nhớ tự học", discordgo.PrimaryButton),
				uiButton("ui:go:forget", "Xóa mục trí nhớ", discordgo.SecondaryButton),
				uiButton("ui:ai:reflect", "Đúc kết gần đây", discordgo.SecondaryButton),
				uiButton("ui:go:notes", "Ghi chú đã lưu", discordgo.SecondaryButton),
				uiButton("ui:modal:save-note", "Lưu ghi chú mới", discordgo.SuccessButton),
			},
		},
		{
			Key:     "ai",
			Title:   "⚡ 9Router AI & Google",
			Summary: "Theo dõi hạn mức mô hình AI, kết nối tài khoản OAuth, thêm API Key và liên kết Google.",
			Buttons: []discordgo.Button{
				uiButton("ui:go:quota", "Xem hạn mức AI", discordgo.PrimaryButton),
				uiButton("ui:go:router-oauth", "Kết nối OAuth AI", discordgo.SecondaryButton),
				uiButton("ui:modal:router-add-key", "Thêm API Key", discordgo.SecondaryButton),
				uiButton("ui:go:google-connect", "Kết nối Google", discordgo.SuccessButton),
			},
		},
		{
			Key:     "security",
			Title:   "🔐 Bảo mật, Sao lưu & Phòng thoại",
			Summary: "Quản lý mã PIN Root, mã OTP Gmail, khôi phục bản sao lưu Google Drive và phòng thoại JARVIS.",
			Buttons: []discordgo.Button{
				uiButton("ui:modal:np-unlock", "Mở khóa Root", discordgo.PrimaryButton),
				uiButton("ui:go:np-lock", "Khóa phiên Root", discordgo.SecondaryButton),
				uiButton("ui:modal:sec-verify-pin", "Xác thực PIN 5p", discordgo.SecondaryButton),
				uiButton("ui:go:sec-otp-request", "Gửi OTP Gmail", discordgo.SecondaryButton),
				uiButton("ui:modal:np-set-pin", "Đặt / Đổi PIN", discordgo.SecondaryButton),
			},
			Extra: []discordgo.Button{
				uiButton("ui:go:backup-list", "Danh sách sao lưu", discordgo.PrimaryButton),
				uiButton("ui:go:backup-restore", "Khôi phục sao lưu", discordgo.DangerButton),
				uiButton("ui:modal:backup-set-key", "Lưu khóa Age", discordgo.SecondaryButton),
				uiButton("ui:go:vc-join", "Vào phòng thoại", discordgo.SuccessButton),
				uiButton("ui:go:clear-chat", "Làm mới chat", discordgo.SecondaryButton),
			},
		},
	}
}

func buildControlHubCard(activeCategory string) (*discordgo.MessageEmbed, []discordgo.MessageComponent) {
	cats := hubCategories()
	selected := cats[0]
	for _, cat := range cats {
		if cat.Key == activeCategory {
			selected = cat
			break
		}
	}

	opts := make([]discordgo.SelectMenuOption, 0, len(cats))
	for _, cat := range cats {
		opts = append(opts, discordgo.SelectMenuOption{
			Label:       cat.Title,
			Value:       cat.Key,
			Description: uiTruncate(cat.Summary, 95),
			Default:     cat.Key == selected.Key,
		})
	}

	embed := uiEmbed(
		"🎛️ Bảng điều khiển trung tâm",
		fmt.Sprintf("**%s**\n%s\n\nChọn nhóm chức năng từ menu thả xuống hoặc bấm trực tiếp nút thao tác bên dưới.", selected.Title, selected.Summary),
		uiColorPrimary,
		nil,
		"Mọi thao tác đều chọn trực tiếp bằng nút & danh sách",
	)

	var rows []discordgo.MessageComponent
	rows = append(rows, uiSelectMenuRow("ui:hub:cat", "Chọn nhóm chức năng...", opts))
	if len(selected.Buttons) > 0 {
		items := make([]discordgo.MessageComponent, 0, len(selected.Buttons))
		for _, b := range selected.Buttons {
			items = append(items, b)
		}
		rows = append(rows, uiActionRow(items...))
	}
	if len(selected.Extra) > 0 {
		items := make([]discordgo.MessageComponent, 0, len(selected.Extra))
		for _, b := range selected.Extra {
			items = append(items, b)
		}
		rows = append(rows, uiActionRow(items...))
	}
	return embed, rows
}

func buildSecretRedactedAlertCard() (*discordgo.MessageEmbed, []discordgo.MessageComponent) {
	embed := uiEmbed(
		"🔒 Đã tự động ẩn thông tin nhạy cảm",
		"Tin nhắn chứa mã PIN, mật khẩu hoặc khóa bí mật đã được xóa khỏi kênh chat để bảo vệ tài khoản của bạn.\nHãy chọn biểu mẫu bảo mật ẩn bên dưới để nhập an toàn:",
		uiColorWarn,
		nil,
		"Mọi dữ liệu nhập qua biểu mẫu ẩn đều được mã hóa trên máy chủ",
	)
	rows := []discordgo.MessageComponent{
		uiActionRow(
			uiButton("ui:modal:np-unlock", "Mở khóa Root", discordgo.PrimaryButton),
			uiButton("ui:modal:np-set-pin", "Đặt / Đổi PIN", discordgo.SecondaryButton),
			uiButton("ui:modal:memo-connect", "Kết nối MemoStack", discordgo.SecondaryButton),
			uiButton("ui:modal:wl-connect", "Kết nối WaveLink", discordgo.SecondaryButton),
			uiButton("ui:go:google-connect", "Kết nối Google", discordgo.SecondaryButton),
		),
	}
	return embed, rows
}

func (c *DiscordChannel) sendClearChatCard(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, deferred bool) {
	embed := uiSuccessEmbed(
		"Đã làm mới cuộc trò chuyện",
		"Ngữ cảnh hội thoại của kênh này đã được đặt lại về trạng thái sạch. Trí nhớ dài hạn và ghi chú đã lưu vẫn được giữ nguyên.",
		"Sẵn sàng cho yêu cầu mới",
	)
	rows := []discordgo.MessageComponent{
		uiActionRow(
			uiButton("ui:go:fxz", "Mở Bảng điều khiển", discordgo.PrimaryButton),
			uiButton("ui:go:check-server", "Kiểm tra máy chủ", discordgo.SecondaryButton),
			uiButton("ui:ai:daily-report", "Báo cáo hôm nay", discordgo.SecondaryButton),
		),
	}
	c.sendInteractionCard(s, ic, embed, false, deferred, rows...)
	c.dispatchSlashCommand(ic, user, "/clear")
}

// handleUIComponent routes all "ui:*" button clicks and dropdown selections.
func (c *DiscordChannel) handleUIComponent(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User) {
	data := ic.MessageComponentData()
	cid := data.CustomID
	parts := strings.Split(strings.TrimPrefix(cid, "ui:"), ":")
	if len(parts) == 0 {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Thao tác không hợp lệ", "Nút bấm này không còn hợp lệ."), true, false)
		return
	}

	switch parts[0] {
	case "hub":
		if len(parts) >= 2 && parts[1] == "cat" && len(data.Values) == 1 {
			if !c.deferComponentUpdate(s, ic) {
				return
			}
			embed, rows := buildControlHubCard(data.Values[0])
			c.sendInteractionCard(s, ic, embed, false, true, rows...)
			return
		}

	case "modal":
		if len(parts) < 2 {
			return
		}
		modal := parts[1]
		if c.requiresCommandChannel(ic.GuildID, ic.ChannelID, modal) {
			c.offerCommandChannel(s, ic, user, modal, "", func(s *discordgo.Session, ic *discordgo.InteractionCreate, _ *discordgo.User) {
				c.openUIModal(s, ic, modal, parts[2:]...)
			}, false)
			return
		}
		c.openUIModal(s, ic, modal, parts[2:]...)
		return

	case "go":
		if len(parts) < 2 {
			return
		}
		targetCmd := parts[1]
		forceEphemeral := c.requiresCommandChannel(ic.GuildID, ic.ChannelID, targetCmd)
		if forceEphemeral && targetCmd == "clear-chat" {
			c.offerCommandChannel(s, ic, user, targetCmd, "/clear", nil, false)
			return
		}
		if forceEphemeral && !canPreviewCommand(targetCmd) {
			c.offerCommandChannel(s, ic, user, targetCmd, "", func(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User) {
				c.handleUIGoCommand(s, ic, user, targetCmd, false, true, parts[2:]...)
			}, false)
			return
		}
		inPlace := !forceEphemeral || isEphemeralUIMessage(ic)
		c.handleUIGoCommand(s, ic, user, targetCmd, forceEphemeral, inPlace, parts[2:]...)
		return

	case "ai":
		if len(parts) < 2 {
			return
		}
		targetCmd := parts[1]
		if c.requiresCommandChannel(ic.GuildID, ic.ChannelID, targetCmd) {
			c.offerCommandChannel(s, ic, user, targetCmd, "/"+targetCmd, nil, false)
			return
		}
		c.ensureUIStore().setPendingCommand(ic.ChannelID, targetCmd)
		embed := uiEmbed(
			"⏳ "+friendlyCommandName(targetCmd),
			friendlyDispatchNotice(targetCmd),
			uiColorPrimary,
			nil,
			"Đang tổng hợp dữ liệu...",
		)
		c.sendInteractionCard(s, ic, embed, true, false)
		c.dispatchSlashCommand(ic, user, "/"+targetCmd)
		return

	case "infra":
		c.handleInfraComponent(s, ic, user, parts[1:], data.Values)
		return

	case "media":
		c.handleMediaComponent(s, ic, user, parts[1:], data.Values)
		return

	case "memo":
		c.handleMemoComponent(s, ic, user, parts[1:], data.Values)
		return

	case "cr":
		c.handleCloudreveComponent(s, ic, user, parts[1:], data.Values)
		return

	case "mv":
		c.handleMemoVoteComponent(s, ic, user, parts[1:])
		return

	case "work":
		c.handleWorkComponent(s, ic, user, parts[1:], data.Values)
		return

	case "jira":
		filter := "active"
		if len(parts) >= 2 {
			filter = parts[1]
		}
		if filter == "detail" && len(data.Values) == 1 {
			c.showJiraDetailCard(s, ic, data.Values[0], true)
			return
		}
		c.showJiraCard(s, ic, user, filter, true, false)
		return

	case "lark":
		days := 1
		if len(parts) >= 2 {
			fmt.Sscanf(parts[1], "%d", &days)
		}
		c.showLarkCard(s, ic, user, "", days, true, false)
		return

	case "backup":
		c.handleBackupComponent(s, ic, user, parts[1:], data.Values)
		return

	case "sec":
		c.handleSecurityComponent(s, ic, user, parts[1:], data.Values)
		return

	case "router":
		c.handleRouterComponent(s, ic, user, parts[1:], data.Values)
		return

	case "vc":
		if len(parts) >= 2 {
			c.handleVoiceSlashCommand(s, ic, user, "vc-"+parts[1])
			return
		}
	}

	c.sendInteractionCard(s, ic, uiErrorEmbed("Thao tác đã cũ", "Nút bấm này không còn hiệu lực. Hãy mở lại Bảng điều khiển để tiếp tục."), true, false,
		uiActionRow(uiButton("ui:go:fxz", "Mở Bảng điều khiển", discordgo.PrimaryButton)))
}

func (c *DiscordChannel) defaultHubCategoryForChannel(channelID string) string {
	if c == nil || c.policy == nil || strings.TrimSpace(channelID) == "" {
		return "infra"
	}
	hasInfra := c.policy.isCommandAllowed(channelID, "vps-restart") || c.policy.isCommandAllowed(channelID, "np-status")
	if hasInfra {
		return "infra"
	}
	switch {
	case c.policy.isCommandAllowed(channelID, "memo-list"):
		return "memo"
	case c.policy.isCommandAllowed(channelID, "cr-ls") || c.policy.isCommandAllowed(channelID, "cr-status"):
		return "storage"
	case c.policy.isCommandAllowed(channelID, "yt-watch") || c.policy.isCommandAllowed(channelID, "wl-list"):
		return "media"
	case c.policy.isCommandAllowed(channelID, "watch-pr") || c.policy.isCommandAllowed(channelID, "list-watch"):
		return "github"
	case c.policy.isCommandAllowed(channelID, "daily-report") || c.policy.isCommandAllowed(channelID, "jira") || c.policy.isCommandAllowed(channelID, "lark"):
		return "work"
	case c.policy.isCommandAllowed(channelID, "memory"):
		return "memory"
	default:
		return "infra"
	}
}

// These cards already support private previews from the dashboard.
func canPreviewCommand(cmd string) bool {
	switch cmd {
	case "check-server", "ram", "services", "docker", "tunnels", "np-status", "np-metrics", "np-audit",
		"np-logs", "vps-boot-history", "quota", "yt-list", "wl-stats", "wl-list", "memo-accounts",
		"memo-list", "memo-read", "cr-status", "cr-ls", "cr-search", "cr-shares", "list-watch", "pr-review", "memory", "notes", "weather", "jira", "lark":
		return true
	default:
		return false
	}
}

func (c *DiscordChannel) handleUIGoCommand(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, cmd string, forceEphemeral, fromComponent bool, args ...string) {
	eph := forceEphemeral
	fromComp := fromComponent
	switch cmd {
	case "fxz":
		cat := c.defaultHubCategoryForChannel(ic.ChannelID)
		if len(args) > 0 && args[0] != "" {
			cat = args[0]
		}
		embed, rows := buildControlHubCard(cat)
		if fromComp && ic.Message != nil {
			c.updateUIView(s, ic, "", []*discordgo.MessageEmbed{embed}, rows)
			return
		}
		c.sendInteractionCard(s, ic, embed, true, false, rows...)
	case "clear-chat":
		c.sendClearChatCard(s, ic, user, false)
	case "vc-join", "vc-leave":
		c.handleVoiceSlashCommand(s, ic, user, cmd)
	case "check-server":
		c.showServerVitalsCard(s, ic, "all", fromComp, eph)
	case "ram":
		c.showServerVitalsCard(s, ic, "ram", fromComp, eph)
	case "services":
		c.showServerVitalsCard(s, ic, "services", fromComp, eph)
	case "docker":
		c.showServerVitalsCard(s, ic, "docker", fromComp, eph)
	case "tunnels":
		c.showTunnelsCard(s, ic, fromComp, eph)
	case "np-status":
		c.showNPStatusCard(s, ic, fromComp, eph)
	case "np-metrics":
		c.showNPMetricsCard(s, ic, fromComp, eph)
	case "np-audit":
		c.showNPAuditCard(s, ic, fromComp, eph)
	case "np-logs":
		target := ""
		if len(args) > 0 {
			target = args[0]
		}
		c.showNPLogsView(s, ic, target, 35, fromComp, eph)
	case "vps-start":
		c.showVPSControlPicker(s, ic, "start", fromComp, eph)
	case "vps-restart":
		c.showVPSControlPicker(s, ic, "restart", fromComp, eph)
	case "vps-boot-history":
		c.showBootHistoryCard(s, ic, fromComp, eph)
	case "np-lock":
		c.handleNPLockCard(s, ic, user)
	case "sec-otp-request":
		c.showOTPRequestPicker(s, ic, fromComp)
	case "backup-list":
		c.showBackupListCard(s, ic, "all", "daily", fromComp, true)
	case "backup-restore":
		c.showBackupRestoreStudio(s, ic, "wavelink", "daily", "verify_only", fromComp, false)
	case "google-connect":
		var deferred bool
		if fromComp {
			deferred = c.deferComponentUpdate(s, ic)
		} else {
			deferred = c.deferInteractionResponse(s, ic, true)
		}
		out, err := callVaultInternalAPI("/internal/vault/google/oauth-start", map[string]any{
			"guild_id":   ic.GuildID,
			"channel_id": ic.ChannelID,
		})
		c.finishGoogleConnectCard(s, ic, out, err, deferred)
	case "quota":
		c.showQuotaCard(s, ic, fromComp, eph)
	case "router-oauth":
		c.showRouterOAuthPicker(s, ic, fromComp)
	case "yt-watch", "yt-my-playlists":
		if fromComp {
			if !c.deferComponentUpdate(s, ic) {
				return
			}
		} else if !c.deferInteractionResponse(s, ic, true) {
			return
		}
		c.showYouTubeWatchAccounts(s, ic, 0)
	case "yt-unwatch":
		c.showYouTubeUnwatchPicker(s, ic, fromComp, eph)
	case "yt-list":
		c.showYouTubeListCard(s, ic, fromComp, eph)
	case "yt-sync":
		c.showYouTubeSyncCard(s, ic, "", false, fromComp, eph)
	case "wl-stats":
		c.showWaveLinkStatsCard(s, ic, fromComp, eph)
	case "wl-list":
		c.showWaveLinkListCard(s, ic, "", fromComp, eph)
	case "memo-accounts":
		c.showMemoAccountsCard(s, ic, fromComp, eph)
	case "memo-list":
		c.showMemoListCard(s, ic, "", "", fromComp, eph)
	case "memo-read":
		c.showMemoReadPicker(s, ic, "", fromComp, eph)
	case "cr-status":
		c.showCloudreveStatusCard(s, ic, fromComp, eph)
	case "cr-ls":
		p := "/"
		if len(args) > 0 && args[0] != "" {
			p = args[0]
		}
		c.showCloudreveListCard(s, ic, p, fromComp, eph)
	case "cr-shares":
		c.showCloudreveSharesCard(s, ic, fromComp, eph)
	case "list-watch":
		c.showWatchListCard(s, ic, fromComp, eph)
	case "unwatch-repo":
		c.showUnwatchRepoPicker(s, ic, fromComp, eph)
	case "unwatch-pr":
		c.showUnwatchPRPicker(s, ic, fromComp, eph)
	case "pr-review":
		c.showPRReviewPicker(s, ic, fromComp, eph)
	case "pr-limit":
		c.showPRLimitCard(s, ic, fromComp, eph)
	case "memory":
		c.showMemoryCard(s, ic, "", fromComp, eph)
	case "forget":
		c.showForgetMemoryPicker(s, ic, fromComp, eph)
	case "notes":
		c.showNotesCard(s, ic, "", "", fromComp, eph)
	case "weather":
		c.showWeatherCard(s, ic, "", fromComp, eph)
	case "set-weather":
		c.showSetWeatherPicker(s, ic, fromComp)
	case "jira":
		c.showJiraCard(s, ic, user, "active", fromComp, eph)
	case "lark":
		c.showLarkCard(s, ic, user, "", 1, fromComp, eph)
	default:
		embed, rows := buildControlHubCard(c.defaultHubCategoryForChannel(ic.ChannelID))
		if fromComp && ic.Message != nil {
			c.updateUIView(s, ic, "", []*discordgo.MessageEmbed{embed}, rows)
			return
		}
		c.sendInteractionCard(s, ic, embed, true, false, rows...)
	}
}

func uiExtraModalSpec(modalName string, args ...string) (customID, title string, rows []discordgo.MessageComponent, ok bool) {
	switch modalName {
	case "cr-search":
		return "ui_modal:cr_search", "Tìm tệp trên Cloudreve", []discordgo.MessageComponent{
			modalInputRow("query", "Từ khóa tên tệp / thư mục", "vd: bao-cao, pdf, Slide", true, 120),
		}, true
	case "cr-mkdir":
		return "ui_modal:cr_mkdir", "Tạo thư mục trên Cloudreve", []discordgo.MessageComponent{
			modalInputRow("path", "Đường dẫn thư mục mới", "vd: /01-Tai-Lieu/Hoc-Tap/Mon-A", true, 200),
		}, true
	case "cr-share":
		return "ui_modal:cr_share", "Tạo link chia sẻ Cloudreve", []discordgo.MessageComponent{
			modalInputRow("path", "Đường dẫn tệp/thư mục", "vd: /01-Tai-Lieu/bao-cao.pdf", true, 200),
			modalInputRow("password", "Mật khẩu (tùy chọn, chỉ chữ/số)", "Để trống nếu không đặt mật khẩu", false, 32),
			modalInputRow("expire_hours", "Hết hạn sau (giờ, tùy chọn)", "vd: 24 (để trống = không hết hạn)", false, 8),
		}, true
	case "cr-up-custom":
		tok := ""
		if len(args) > 0 {
			tok = args[0]
		}
		return "ui_modal:cr_up_custom:" + tok, "Lưu vào thư mục tùy chỉnh", []discordgo.MessageComponent{
			modalInputRow("dst", "Đường dẫn thư mục đích", "vd: /02-Du-An/Ten-Du-An", true, 200),
		}, true
	case "yt-public-url":
		return "ui_modal:yt_public", "Theo dõi Playlist YouTube công khai", []discordgo.MessageComponent{
			modalInputRow("playlist", "Đường dẫn danh sách phát YouTube", "https://www.youtube.com/playlist?list=...", true, 300),
			modalInputRow("title", "Tên gợi nhớ (tùy chọn)", "Ví dụ: Nhạc tập trung làm việc", false, 100),
		}, true
	case "wl-import":
		return "ui_modal:wl_import", "Nhập bài hát YouTube vào WaveLink", []discordgo.MessageComponent{
			modalInputRow("url", "Đường dẫn video YouTube", "https://www.youtube.com/watch?v=...", true, 300),
		}, true
	case "wl-search":
		return "ui_modal:wl_search", "Tìm kiếm trong WaveLink", []discordgo.MessageComponent{
			modalInputRow("search", "Tên bài hát, tác giả hoặc chủ đề", "Ví dụ: Lo-fi, Piano, Podcast...", true, 120),
		}, true
	case "memo-search":
		acct := ""
		if len(args) > 0 {
			acct = args[0]
		}
		return "ui_modal:memo_search:" + acct, "Tìm kiếm ghi chú MemoStack", []discordgo.MessageComponent{
			modalInputRow("query", "Nội dung hoặc tiêu đề cần tìm", "Nhập từ khóa tìm kiếm...", true, 160),
		}, true
	case "memo-add":
		acct := ""
		if len(args) > 0 {
			acct = args[0]
		}
		return "ui_modal:memo_add:" + acct, "Tạo ghi chú mới trên MemoStack", []discordgo.MessageComponent{
			modalInputRow("title", "Tiêu đề ghi chú", "Ví dụ: Kế hoạch tuần tới", true, 140),
			modalParagraphRow("content", "Nội dung ghi chú", "Nhập nội dung chi tiết...", "", true, 3000),
			modalInputRow("tags", "Nhãn phân loại (cách nhau dấu phẩy)", "ví dụ: cong-viec, hoc-tap", false, 120),
		}, true
	case "watch-repo":
		return "ui_modal:watch_repo", "Theo dõi kho mã nguồn GitHub", []discordgo.MessageComponent{
			modalInputRow("repo", "Link GitHub hoặc tên kho (owner/repo)", "Ví dụ: TranDucAnh3103/fxz-harness", true, 200),
		}, true
	case "watch-pr":
		return "ui_modal:watch_pr", "Theo dõi Pull Request trên GitHub", []discordgo.MessageComponent{
			modalInputRow("repo", "Link PR hoặc tên kho (owner/repo)", "Ví dụ: https://github.com/owner/repo/pull/12", true, 240),
			modalInputRow("number", "Số Pull Request (bỏ trống nếu dán link)", "Ví dụ: 12", false, 10),
		}, true
	case "pr-review":
		return "ui_modal:pr_review", "Xem thông tin Pull Request", []discordgo.MessageComponent{
			modalInputRow("repo", "Link PR hoặc tên kho (owner/repo)", "Ví dụ: https://github.com/owner/repo/pull/12", true, 240),
			modalInputRow("number", "Số Pull Request (bỏ trống nếu dán link)", "Ví dụ: 12", false, 10),
		}, true
	case "save-note":
		cat := "general"
		if len(args) > 0 && args[0] != "" {
			cat = args[0]
		}
		return "ui_modal:save_note:" + cat, "Lưu ghi chú hệ thống", []discordgo.MessageComponent{
			modalInputRow("title", "Tiêu đề ghi chú", "Tiêu đề ngắn gọn", true, 120),
			modalParagraphRow("content", "Nội dung chi tiết", "Nhập nội dung ghi chú...", "", true, 2000),
		}, true
	case "notes-search":
		return "ui_modal:notes_search", "Tìm kiếm ghi chú đã lưu", []discordgo.MessageComponent{
			modalInputRow("query", "Từ khóa cần tìm", "Nhập tiêu đề hoặc nội dung...", true, 120),
		}, true
	case "weather-custom":
		return "ui_modal:weather_custom", "Xem thời tiết khu vực khác", []discordgo.MessageComponent{
			modalInputRow("locations", "Tên khu vực (cách nhau bởi dấu phẩy)", "Ví dụ: Đà Lạt, Hà Nội", true, 160),
		}, true
	case "weather-set":
		return "ui_modal:weather_set", "Cài đặt khu vực thời tiết mặc định", []discordgo.MessageComponent{
			modalInputRow("locations", "Danh sách khu vực mặc định", "Ví dụ: Thủ Đức, Quận 1", true, 160),
		}, true
	case "router-paste":
		sid := ""
		if len(args) > 0 {
			sid = args[0]
		}
		return "ui_modal:router_paste:" + sid, "Hoàn tất kết nối 9Router AI", []discordgo.MessageComponent{
			modalInputRow("callback_url", "Dán URL callback hoặc mã code", "http://localhost:20128/callback?code=...", true, 1500),
		}, true
	default:
		return "", "", nil, false
	}
}

func (c *DiscordChannel) openUIModal(s *discordgo.Session, ic *discordgo.InteractionCreate, modalName string, args ...string) {
	if customID, title, rows, ok := fxzModalSpec(modalName); ok {
		c.respondModal(s, ic, customID, title, rows)
		return
	}
	if customID, title, rows, ok := uiExtraModalSpec(modalName, args...); ok {
		c.respondModal(s, ic, customID, title, rows)
		return
	}
	switch modalName {
	case "memo-edit":
		token := ""
		if len(args) > 0 {
			token = args[0]
		}
		entry, ok := c.ensureUIStore().getDraft(token)
		if !ok {
			c.sendInteractionCard(s, ic, uiErrorEmbed("Biểu mẫu đã hết hạn", "Hãy mở lại ghi chú rồi bấm nút Sửa ghi chú."), true, false)
			return
		}
		c.respondModal(s, ic, "ui_modal:memo_edit:"+token, "Cập nhật ghi chú MemoStack", []discordgo.MessageComponent{
			modalInputRowWithValue("title", "Tiêu đề ghi chú", "Tiêu đề ghi chú", uiStr(entry.Data, "title"), true, 140),
			modalParagraphRow("content", "Nội dung ghi chú", "Nội dung ghi chú...", uiTruncate(uiStr(entry.Data, "content"), 3800), true, 3800),
		})
	case "backup-restore-open":
		if len(args) >= 3 {
			target, tier, mode := args[0], args[1], args[2]
			drop := len(args) >= 4 && args[3] == "1"
			cid, title, rows := buildBackupRestoreModal(target, tier, "latest", mode, drop)
			c.respondModal(s, ic, cid, title, rows)
		}
	default:
		c.sendInteractionCard(s, ic, uiErrorEmbed("Biểu mẫu chưa sẵn sàng", "Không thể mở biểu mẫu này lúc này."), true, false)
	}
}

func (c *DiscordChannel) handleUIModalSubmit(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User) {
	data := ic.ModalSubmitData()
	vals := modalValuesMap(data)
	parts := strings.Split(strings.TrimPrefix(data.CustomID, "ui_modal:"), ":")
	if len(parts) == 0 {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Biểu mẫu không hợp lệ", "Vui lòng thử lại."), true, false)
		return
	}
	switch parts[0] {
	case "yt_public":
		if !c.deferInteractionResponse(s, ic, true) {
			return
		}
		c.saveYouTubeWatch(s, ic, "", vals["playlist"], vals["title"])
	case "wl_import":
		c.runWaveLinkImportCard(s, ic, vals["url"])
	case "wl_search":
		c.showWaveLinkListCard(s, ic, vals["search"], false, false)
	case "memo_search":
		acct := ""
		if len(parts) >= 2 {
			acct = parts[1]
		}
		c.showMemoSearchCard(s, ic, acct, vals["query"], false, false)
	case "memo_add":
		acct := ""
		if len(parts) >= 2 {
			acct = parts[1]
		}
		var tags []string
		for _, t := range strings.Split(vals["tags"], ",") {
			if tr := strings.TrimSpace(t); tr != "" {
				tags = append(tags, tr)
			}
		}
		c.runMemoCreateCard(s, ic, acct, vals["title"], vals["content"], tags, false)
	case "memo_edit":
		token := ""
		if len(parts) >= 2 {
			token = parts[1]
		}
		c.runMemoEditSubmit(s, ic, token, vals["title"], vals["content"])
	case "cr_search":
		c.showCloudreveSearchCard(s, ic, vals["query"], false, false)
	case "cr_mkdir":
		deferred := c.deferInteractionResponse(s, ic, true)
		if _, err := callUIAPI("cr_mkdir", map[string]any{"path": vals["path"]}); err != nil {
			c.sendInteractionCard(s, ic, uiErrorEmbed("Tạo thư mục thất bại", err.Error()), true, deferred)
			return
		}
		c.sendInteractionCard(s, ic, uiSuccessEmbed("Đã tạo thư mục", fmt.Sprintf("Thư mục **`%s`** đã sẵn sàng trên Cloudreve.", vals["path"]), "Hoàn tất"), true, deferred,
			uiActionRow(uiLinkButton("Mở Web Cloudreve", cloudreveWebURL)))
	case "cr_share":
		deferred := c.deferInteractionResponse(s, ic, true)
		var expHrs int
		fmt.Sscanf(vals["expire_hours"], "%d", &expHrs)
		out, err := callUIAPI("cr_share_create", map[string]any{
			"path":           vals["path"],
			"password":       vals["password"],
			"expire_seconds": expHrs * 3600,
		})
		if err != nil {
			c.sendInteractionCard(s, ic, uiErrorEmbed("Tạo link chia sẻ thất bại", err.Error()), true, deferred)
			return
		}
		c.sendInteractionCard(s, ic, uiSuccessEmbed("Đã tạo link chia sẻ", fmt.Sprintf("• **Đường dẫn:** `%s`\n• **Link:** %s", vals["path"], uiStr(out, "url")), "Link chỉ chia sẻ đúng tệp đã chọn"), true, deferred)
	case "cr_up_custom":
		tok := ""
		if len(parts) >= 2 {
			tok = parts[1]
		}
		c.confirmCloudreveUploadDraft(s, ic, tok, vals["dst"])
	case "watch_repo":
		c.runWatchRepoCard(s, ic, vals["repo"])
	case "watch_pr":
		var num int
		fmt.Sscanf(vals["number"], "%d", &num)
		c.runWatchPRCard(s, ic, vals["repo"], num)
	case "pr_review":
		var num int
		fmt.Sscanf(vals["number"], "%d", &num)
		c.showPRReviewCard(s, ic, vals["repo"], num, false, false)
	case "save_note":
		cat := "general"
		if len(parts) >= 2 && parts[1] != "" {
			cat = parts[1]
		}
		c.runSaveNoteCard(s, ic, cat, vals["title"], vals["content"])
	case "notes_search":
		c.showNotesCard(s, ic, vals["query"], "", false, false)
	case "weather_custom":
		c.showWeatherCard(s, ic, vals["locations"], false, false)
	case "weather_set":
		c.runSetWeatherCard(s, ic, vals["locations"])
	case "router_paste":
		sid := ""
		if len(parts) >= 2 {
			sid = parts[1]
		}
		c.runRouterOAuthFinishCard(s, ic, sid, vals["callback_url"])
	default:
		c.sendInteractionCard(s, ic, uiErrorEmbed("Biểu mẫu không hợp lệ", "Vui lòng mở lại từ Bảng điều khiển."), true, false)
	}
}
