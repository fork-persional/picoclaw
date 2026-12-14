package discord

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/bwmarrin/discordgo"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/identity"
	"github.com/sipeed/picoclaw/pkg/logger"
)

type discordChannelPolicy struct {
	GuildID                  string              `json:"guild_id"`
	ProtectedChannels        map[string]string   `json:"protected_channels"`
	AllowedCommandsByChannel map[string][]string `json:"allowed_commands_by_channel"`

	allowedSet map[string]map[string]bool
	cmdToChans map[string][]string
}

func loadDiscordChannelPolicy(path string) (*discordChannelPolicy, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read discord policy %s: %w", path, err)
	}
	var p discordChannelPolicy
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("parse discord policy %s: %w", path, err)
	}
	p.buildIndex()
	return &p, nil
}

func (p *discordChannelPolicy) buildIndex() {
	p.allowedSet = make(map[string]map[string]bool, len(p.AllowedCommandsByChannel))
	p.cmdToChans = make(map[string][]string)
	for chID, cmds := range p.AllowedCommandsByChannel {
		m := make(map[string]bool, len(cmds))
		for _, c := range cmds {
			norm := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(c), "/"))
			if norm == "" {
				continue
			}
			m[norm] = true
			p.cmdToChans[norm] = append(p.cmdToChans[norm], chID)
		}
		p.allowedSet[chID] = m
	}
	for cmd, chans := range p.cmdToChans {
		sort.Strings(chans)
		p.cmdToChans[cmd] = chans
	}
}

func (p *discordChannelPolicy) isManagedCommand(cmd string) bool {
	if p == nil {
		return false
	}
	norm := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(cmd), "/"))
	_, ok := p.cmdToChans[norm]
	return ok
}

func (p *discordChannelPolicy) isCommandAllowed(channelID, cmd string) bool {
	if p == nil || len(p.allowedSet) == 0 {
		return true
	}
	norm := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(cmd), "/"))
	if !p.isManagedCommand(norm) {
		return true
	}
	allowed, hasChannel := p.allowedSet[channelID]
	if !hasChannel {
		return false
	}
	return allowed[norm]
}

func (p *discordChannelPolicy) allowedChannelsHint(cmd string) string {
	norm := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(cmd), "/"))
	chans := p.cmdToChans[norm]
	if len(chans) == 0 {
		return "kênh được cấu hình"
	}
	mentions := make([]string, 0, len(chans))
	for _, id := range chans {
		mentions = append(mentions, "<#"+id+">")
	}
	return strings.Join(mentions, ", ")
}

func fxzGuildSlashCommands() []*discordgo.ApplicationCommand {
	return []*discordgo.ApplicationCommand{
		{Name: "check-server", Description: "Kiểm tra toàn diện CPU, RAM, Swap, Disk, systemd & Docker"},
		{Name: "ram", Description: "Xem nhanh RAM, Swap, CPU Load và dung lượng ổ /"},
		{Name: "services", Description: "Xem trạng thái các dịch vụ systemd trên homeserver"},
		{Name: "docker", Description: "Xem trạng thái các Docker containers đang chạy"},
		{Name: "tunnels", Description: "Lấy danh sách URL Cloudflare Quick Tunnels mới nhất"},
		{Name: "daily-report", Description: "Xuất ngay báo cáo tổng hợp hôm nay (thời tiết, Jira, Lark, server)"},
		{Name: "morning", Description: "Xuất bản tin buổi sáng (thời tiết Thủ Đức & Q1, bảng Jira/Lark)"},
		{Name: "evening", Description: "Xuất bản tin tổng kết cuối ngày"},
		{
			Name:        "weather",
			Description: "Xem thời tiết hôm nay (mặc định Thủ Đức & Quận 1, TP.HCM)",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "locations",
					Description: "Khu vực tùy chọn (vd: Thủ Đức, Quận 1)",
					Required:    false,
				},
			},
		},
		{
			Name:        "jira",
			Description: "Xem bảng công việc Jira hiện tại của bạn",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "filter",
					Description: "Bộ lọc trạng thái (active, todo, in_progress, all)",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Đang xử lý (active)", Value: "active"},
						{Name: "Cần làm (todo)", Value: "todo"},
						{Name: "Đang làm (in_progress)", Value: "in_progress"},
						{Name: "Tất cả (all)", Value: "all"},
					},
				},
			},
		},
		{
			Name:        "lark",
			Description: "Xem bảng lịch học trên Lark Base (Học kỳ IV)",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "date",
					Description: "Ngày bắt đầu YYYY-MM-DD (mặc định hôm nay)",
					Required:    false,
				},
				{
					Type:        discordgo.ApplicationCommandOptionInteger,
					Name:        "days",
					Description: "Số ngày cần xem (1-7, mặc định 1)",
					Required:    false,
				},
			},
		},
		{
			Name:        "watch-repo",
			Description: "Thêm repo GitHub vào danh sách tự động theo dõi PR & commit mới",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "repo",
					Description: "Link GitHub hoặc owner/repo (vd: TranDucAnh3103/fxz-harness)",
					Required:    true,
				},
			},
		},
		{
			Name:        "unwatch-repo",
			Description: "Xóa repo GitHub khỏi danh sách theo dõi PR",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "repo",
					Description: "Link GitHub hoặc owner/repo",
					Required:    true,
				},
			},
		},
		{
			Name:        "watch-pr",
			Description: "Theo dõi riêng một Pull Request cụ thể trên GitHub",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "repo",
					Description: "Link GitHub hoặc owner/repo",
					Required:    true,
				},
				{
					Type:        discordgo.ApplicationCommandOptionInteger,
					Name:        "number",
					Description: "Số thứ tự PR",
					Required:    true,
				},
			},
		},
		{
			Name:        "unwatch-pr",
			Description: "Bỏ theo dõi một Pull Request cụ thể",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "repo",
					Description: "Link GitHub hoặc owner/repo",
					Required:    true,
				},
				{
					Type:        discordgo.ApplicationCommandOptionInteger,
					Name:        "number",
					Description: "Số thứ tự PR",
					Required:    true,
				},
			},
		},
		{Name: "list-watch", Description: "Xem danh sách repo, PR đang theo dõi và lượt thông báo hôm nay"},
		{
			Name:        "pr-review",
			Description: "Xem thông tin trạng thái, nhánh & commit của 1 PR (chỉ thông báo, không review code)",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "repo",
					Description: "Link GitHub hoặc owner/repo",
					Required:    true,
				},
				{
					Type:        discordgo.ApplicationCommandOptionInteger,
					Name:        "number",
					Description: "Số thứ tự PR",
					Required:    true,
				},
			},
		},
		{
			Name:        "pr-limit",
			Description: "Đặt giới hạn số lần thông báo mỗi ngày cho 1 PR (mặc định 5)",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionInteger,
					Name:        "limit",
					Description: "Giới hạn mỗi ngày (1-20)",
					Required:    true,
				},
			},
		},
		{
			Name:        "save-note",
			Description: "Lưu thông tin, lịch bổ sung hoặc ghi chú từ Discord vào SQLite",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "category",
					Description: "Nhóm (study, repo, rule, general)",
					Required:    true,
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "title",
					Description: "Tiêu đề ngắn",
					Required:    true,
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "content",
					Description: "Nội dung chi tiết",
					Required:    true,
				},
			},
		},
		{
			Name:        "notes",
			Description: "Tra cứu các thông tin, ghi chú đã lưu trong SQLite",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "query",
					Description: "Từ khóa hoặc nhóm cần tìm",
					Required:    false,
				},
			},
		},
		{
			Name:        "set-weather",
			Description: "Cập nhật danh sách khu vực xem thời tiết hằng ngày vào SQLite",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "locations",
					Description: "Danh sách khu vực cách nhau bởi dấu phẩy (vd: Thủ Đức, Quận 1)",
					Required:    true,
				},
			},
		},
		{
			Name:        "memory",
			Description: "Xem những thói quen, mục tiêu và ngữ cảnh FXZ harness đã tự học về bạn",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "category",
					Description: "Lọc theo nhóm (work, study, tech, habit, goal, preference)",
					Required:    false,
				},
			},
		},
		{
			Name:        "forget",
			Description: "Xóa một mục trí nhớ tự học theo ID nếu bot hiểu sai hoặc lỗi thời",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionInteger,
					Name:        "id",
					Description: "Mã số (#ID) mục trí nhớ cần xóa",
					Required:    true,
				},
			},
		},
		{Name: "reflect", Description: "Đúc kết ngay những gì FXZ harness học được về bạn gần đây"},
		{Name: "np-set-pin", Description: "Đặt hoặc đổi mã PIN Root 6 số qua popup ẩn để bảo vệ quyền VPS"},
		{Name: "np-unlock", Description: "Mở khóa quyền Root NodePilot (phiên 30 ngày) qua popup ẩn"},
		{Name: "np-lock", Description: "Khóa ngay phiên Root NodePilot đang mở"},
		{Name: "np-status", Description: "Xem tổng quan NodePilot, systemd, Docker containers, images & tunnel URLs"},
		{Name: "np-metrics", Description: "Xem lịch sử CPU/RAM/Disk do NodePilot thu thập"},
		{Name: "np-audit", Description: "Xem nhật ký audit NodePilot và lịch sử sự cố / boot VPS"},
		{
			Name:        "np-logs",
			Description: "Xem log gần nhất của một service systemd hoặc Docker container",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "target", Description: "Tên service hoặc container (vd: wavelink-backend, memostack-api, hscc-api)", Required: true},
				{Type: discordgo.ApplicationCommandOptionInteger, Name: "lines", Description: "Số dòng log (10-100)", Required: false},
			},
		},
		{
			Name:        "vps-start",
			Description: "Khởi động một stack hoặc toàn bộ dịch vụ VPS sau mất điện (cần mở PIN Root)",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "stack", Description: "memostack, wavelink, nodepilot, tunnels hoặc all", Required: true},
				{Type: discordgo.ApplicationCommandOptionString, Name: "pin", Description: "PIN 6 số (bỏ trống nếu đã mở phiên 30 ngày)", Required: false},
			},
		},
		{
			Name:        "vps-restart",
			Description: "Khởi động lại một stack hoặc service cụ thể trên VPS (cần mở PIN Root)",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "target", Description: "memostack, wavelink, nodepilot, tunnels hoặc tên service/container", Required: true},
				{Type: discordgo.ApplicationCommandOptionString, Name: "pin", Description: "PIN 6 số (bỏ trống nếu đã mở phiên 30 ngày)", Required: false},
			},
		},
		{Name: "vps-boot-history", Description: "Xem lịch sử khởi động lại VPS, lỗi phát hiện & link tunnel các lần boot"},
		{Name: "quota", Description: "Kiểm tra % quota còn lại của 9Router (Antigravity, gemini-4-hydrogen...)"},
		{Name: "yt-my-playlists", Description: "Liệt kê playlist cá nhân (công khai & riêng tư) từ tài khoản YouTube đã nối"},
		{
			Name:        "yt-watch",
			Description: "Theo dõi một playlist YouTube để tự động import video mới vào WaveLink",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "playlist", Description: "Link playlist YouTube hoặc Playlist ID (PL...)", Required: true},
				{Type: discordgo.ApplicationCommandOptionString, Name: "title", Description: "Tên gợi nhớ cho playlist", Required: false},
			},
		},
		{
			Name:        "yt-unwatch",
			Description: "Ngừng theo dõi một playlist YouTube",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "playlist", Description: "Link hoặc ID playlist YouTube", Required: true},
			},
		},
		{Name: "yt-list", Description: "Xem các playlist YouTube đang theo dõi và video mới import vào WaveLink"},
		{Name: "yt-sync", Description: "Quét và import ngay video mới từ các playlist YouTube đang theo dõi"},
		{Name: "wl-connect", Description: "Kết nối/cập nhật tài khoản WaveLink (lưu mã hóa trên server)"},
		{
			Name:        "wl-import",
			Description: "Import nhanh 1 video YouTube bất kỳ vào WaveLink Audio App",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "url", Description: "Link video YouTube", Required: true},
			},
		},
		{
			Name:        "wl-list",
			Description: "Tìm hoặc liệt kê danh sách audio đang có trên WaveLink",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "search", Description: "Từ khóa tên audio", Required: false},
			},
		},
		{Name: "wl-stats", Description: "Xem thống kê thư viện WaveLink Audio App"},
		{Name: "memo-connect", Description: "Thêm/cập nhật tài khoản MemoStack qua popup ẩn (hỗ trợ nhiều tài khoản)"},
		{Name: "memo-accounts", Description: "Xem danh sách các tài khoản MemoStack đã kết nối"},
		{
			Name:        "memo-search",
			Description: "Tìm kiếm ghi chú trong MemoStack (dữ liệu nhạy cảm tự động ẩn)",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "query", Description: "Từ khóa hoặc nội dung cần tìm", Required: true},
				{Type: discordgo.ApplicationCommandOptionString, Name: "account", Description: "Alias tài khoản MemoStack (tùy chọn)", Required: false},
			},
		},
		{
			Name:        "memo-list",
			Description: "Liệt kê các ghi chú gần đây trên MemoStack",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "account", Description: "Alias tài khoản MemoStack (tùy chọn)", Required: false},
				{Type: discordgo.ApplicationCommandOptionString, Name: "tag", Description: "Lọc theo tag", Required: false},
			},
		},
		{
			Name:        "memo-read",
			Description: "Đọc chi tiết 1 ghi chú MemoStack (tự che mật khẩu + kèm link web)",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "id", Description: "ID ghi chú MemoStack", Required: true},
				{Type: discordgo.ApplicationCommandOptionString, Name: "account", Description: "Alias tài khoản MemoStack (tùy chọn)", Required: false},
			},
		},
		{
			Name:        "memo-add",
			Description: "Tạo ghi chú mới trực tiếp vào MemoStack từ Discord",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "title", Description: "Tiêu đề ghi chú", Required: true},
				{Type: discordgo.ApplicationCommandOptionString, Name: "content", Description: "Nội dung ghi chú", Required: true},
				{Type: discordgo.ApplicationCommandOptionString, Name: "account", Description: "Alias tài khoản MemoStack (tùy chọn)", Required: false},
			},
		},
		{
			Name:        "router-oauth",
			Description: "Thêm nhà cung cấp OAuth vào 9Router-Go (antigravity, claude, codex, gemini-cli, github, kiro...)",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "provider",
					Description: "Chọn hoặc gõ tên nhà cung cấp OAuth",
					Required:    true,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Antigravity (Google AI)", Value: "antigravity"},
						{Name: "Gemini CLI (Google)", Value: "gemini-cli"},
						{Name: "Claude (Anthropic)", Value: "claude"},
						{Name: "Codex (OpenAI ChatGPT)", Value: "codex"},
						{Name: "GitHub Copilot", Value: "github"},
						{Name: "Kiro", Value: "kiro"},
						{Name: "Kimi", Value: "kimi"},
						{Name: "Qoder", Value: "qoder"},
						{Name: "MiniMax Code", Value: "minimax-code"},
						{Name: "GLM (Z.ai)", Value: "glm"},
					},
				},
			},
		},
		{Name: "router-add-key", Description: "Popup ẩn thêm API Key (Groq, OpenRouter, Gemini, OpenAI...) vào 9Router-Go"},
		{Name: "google-connect", Description: "Kết nối Google (Gmail, Calendar & YouTube) qua OAuth 2.0 (chống tràn 100 token)"},
		{Name: "sec-verify-pin", Description: "Popup ẩn xác thực mã PIN Root 6 số (mở khóa 5 phút thao tác tắt/xóa VPS)"},
		{
			Name:        "sec-otp-request",
			Description: "Gửi mã OTP 6 số về Gmail liên kết (quên PIN, đổi PIN hoặc đổi mật khẩu)",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "purpose",
					Description: "Mục đích gửi OTP",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Quên PIN Root (reset_pin)", Value: "reset_pin"},
						{Name: "Đổi PIN Root (change_pin)", Value: "change_pin"},
						{Name: "Đổi mật khẩu (change_password)", Value: "change_password"},
						{Name: "Khôi phục Backup (restore_backup)", Value: "restore_backup"},
					},
				},
			},
		},
		{Name: "sec-reset-pin", Description: "Popup ẩn khôi phục mã PIN Root bằng OTP Gmail"},
		{Name: "sec-change-pin", Description: "Popup ẩn đổi mã PIN Root 2 lớp (PIN cũ + OTP Gmail)"},
		{
			Name:        "backup-list",
			Description: "Liệt kê nhanh các bản backup mã hóa trên Google Drive (WaveLink, MemoStack, Infra)",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "target",
					Description: "Hệ thống cần xem",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Tất cả (all)", Value: "all"},
						{Name: "WaveLink MySQL (wavelink)", Value: "wavelink"},
						{Name: "MemoStack MongoDB (memostack)", Value: "memostack"},
						{Name: "Homeserver Infra (infra)", Value: "infra"},
					},
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "tier",
					Description: "Nhóm lưu trữ GFS",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Hằng ngày (daily)", Value: "daily"},
						{Name: "Hằng tuần (weekly)", Value: "weekly"},
						{Name: "Hằng tháng (monthly)", Value: "monthly"},
					},
				},
			},
		},
		{Name: "backup-set-key", Description: "Popup ẩn lưu khóa giải mã Age vào Vault (cần PIN Root 6 số)"},
		{
			Name:        "backup-restore",
			Description: "Khôi phục / kiểm tra Backup từ Google Drive qua popup ẩn (bắt buộc OTP Gmail)",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "target",
					Description: "Chọn hệ thống cần khôi phục hoặc kiểm tra",
					Required:    true,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "WaveLink MySQL (wavelink)", Value: "wavelink"},
						{Name: "MemoStack MongoDB (memostack)", Value: "memostack"},
						{Name: "Homeserver Infra (infra)", Value: "infra"},
					},
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "tier",
					Description: "Nhóm lưu trữ trên Google Drive (mặc định: daily)",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Hằng ngày (daily)", Value: "daily"},
						{Name: "Hằng tuần (weekly)", Value: "weekly"},
						{Name: "Hằng tháng (monthly)", Value: "monthly"},
					},
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "file",
					Description: "latest hoặc tên file cụ thể trên Drive",
					Required:    false,
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "mode",
					Description: "Chế độ khôi phục thật hay chỉ kiểm tra giải mã an toàn",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Khôi phục dữ liệu thật (restore)", Value: "restore"},
						{Name: "Chỉ kiểm tra giải mã an toàn (verify_only)", Value: "verify_only"},
					},
				},
				{
					Type:        discordgo.ApplicationCommandOptionBoolean,
					Name:        "drop",
					Description: "Chỉ MemoStack: xóa collection cũ trước khi nạp (--drop)",
					Required:    false,
				},
				{
					Type:        discordgo.ApplicationCommandOptionBoolean,
					Name:        "send_otp",
					Description: "Chọn True để gửi mã OTP 6 số về Gmail trước rồi chạy lại để nhập",
					Required:    false,
				},
			},
		},
		{Name: "vc-join", Description: "Gọi JARVIS vào kênh Voice bạn đang ngồi để nói chuyện trực tiếp"},
		{Name: "vc-leave", Description: "Cho JARVIS rời khỏi kênh Voice hiện tại"},
		{Name: "clear-chat", Description: "Xóa ngữ cảnh hội thoại hiện tại của FXZ harness về lúc ban đầu"},
		{Name: "fxz", Description: "Xem danh sách toàn bộ lệnh nhanh và phân quyền theo từng kênh"},
	}
}

func (c *DiscordChannel) registerGuildSlashCommands(appID string) {
	if c.policy == nil || strings.TrimSpace(c.policy.GuildID) == "" {
		return
	}
	cmds := fxzGuildSlashCommands()
	registered, err := c.session.ApplicationCommandBulkOverwrite(appID, c.policy.GuildID, cmds)
	if err != nil {
		logger.WarnCF("discord", "Failed to register guild slash commands", map[string]any{
			"guild_id": c.policy.GuildID,
			"error":    err.Error(),
		})
		return
	}
	logger.InfoCF("discord", "Registered Discord guild slash commands", map[string]any{
		"guild_id": c.policy.GuildID,
		"count":    len(registered),
	})
}

func (c *DiscordChannel) handleInteraction(s *discordgo.Session, ic *discordgo.InteractionCreate) {
	if ic == nil {
		return
	}
	if ic.Type != discordgo.InteractionApplicationCommand &&
		ic.Type != discordgo.InteractionModalSubmit &&
		ic.Type != discordgo.InteractionMessageComponent {
		return
	}

	var user *discordgo.User
	if ic.Member != nil && ic.Member.User != nil {
		user = ic.Member.User
	} else {
		user = ic.User
	}
	if user == nil || user.ID == c.botUserID {
		return
	}

	displayName := user.Username
	if user.Discriminator != "" && user.Discriminator != "0" {
		displayName += "#" + user.Discriminator
	}
	sender := bus.SenderInfo{
		Platform:    "discord",
		PlatformID:  user.ID,
		CanonicalID: identity.BuildCanonicalID("discord", user.ID),
		Username:    user.Username,
		DisplayName: displayName,
	}
	if !c.IsAllowedSender(sender) {
		c.respondInteractionText(s, ic, "Bạn không có quyền sử dụng lệnh trên bot này.", true)
		return
	}

	if ic.Type == discordgo.InteractionModalSubmit {
		c.handleModalSubmit(s, ic, user)
		return
	}
	if ic.Type == discordgo.InteractionMessageComponent {
		c.handleComponentInteraction(s, ic, user)
		return
	}

	data := ic.ApplicationCommandData()
	cmdName := strings.ToLower(strings.TrimSpace(data.Name))

	if ic.GuildID != "" && c.policy != nil && !c.policy.isCommandAllowed(ic.ChannelID, cmdName) {
		msg := fmt.Sprintf("Lệnh `/%s` không được phép dùng ở kênh này. Vui lòng chạy tại: %s",
			cmdName, c.policy.allowedChannelsHint(cmdName))
		c.respondInteractionText(s, ic, msg, true)
		return
	}

	if c.maybeHandleSecretSlashCommand(s, ic, user, cmdName) {
		return
	}

	if cmdName == "vc-join" || cmdName == "vc-leave" {
		c.handleVoiceSlashCommand(s, ic, user, cmdName)
		return
	}

	if cmdName == "clear-chat" {
		c.respondInteractionText(s, ic, "Đã đặt lại ngữ cảnh hội thoại của kênh này về trạng thái ban đầu (dữ liệu SQLite vẫn được giữ nguyên).", false)
		c.dispatchSlashCommand(ic, user, "/clear")
		return
	}

	cmdText := buildSlashCommandText(data)
	c.respondInteractionText(s, ic, fmt.Sprintf("Đang xử lý `%s`...", cmdText), true)
	c.dispatchSlashCommand(ic, user, cmdText)
}

func (c *DiscordChannel) dispatchSlashCommand(ic *discordgo.InteractionCreate, user *discordgo.User, cmdText string) {
	peerKind := "channel"
	if ic.GuildID == "" {
		peerKind = "direct"
	}
	metadata := map[string]string{
		"user_id":        user.ID,
		"username":       user.Username,
		"display_name":   user.Username,
		"guild_id":       ic.GuildID,
		"channel_id":     ic.ChannelID,
		"interaction_id": ic.ID,
		"is_dm":          fmt.Sprintf("%t", ic.GuildID == ""),
	}
	inboundCtx := bus.InboundContext{
		Channel:   c.Name(),
		ChatID:    ic.ChannelID,
		ChatType:  peerKind,
		SenderID:  user.ID,
		Mentioned: true,
		Raw:       metadata,
	}
	if ic.GuildID != "" {
		inboundCtx.SpaceID = ic.GuildID
		inboundCtx.SpaceType = "guild"
	}
	sender := bus.SenderInfo{
		Platform:    "discord",
		PlatformID:  user.ID,
		CanonicalID: identity.BuildCanonicalID("discord", user.ID),
		Username:    user.Username,
		DisplayName: user.Username,
	}
	c.HandleInboundContext(c.ctx, ic.ChannelID, cmdText, nil, inboundCtx, sender)
}

func (c *DiscordChannel) respondInteractionText(s *discordgo.Session, ic *discordgo.InteractionCreate, content string, ephemeral bool) {
	var flags discordgo.MessageFlags
	if ephemeral {
		flags = discordgo.MessageFlagsEphemeral
	}
	err := s.InteractionRespond(ic.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: content,
			Flags:   flags,
		},
	})
	if err != nil {
		logger.WarnCF("discord", "Failed to respond to interaction", map[string]any{
			"error": err.Error(),
		})
	}
}

func buildSlashCommandText(data discordgo.ApplicationCommandInteractionData) string {
	parts := []string{"/" + strings.TrimSpace(data.Name)}
	for _, opt := range data.Options {
		switch opt.Type {
		case discordgo.ApplicationCommandOptionString:
			val := strings.TrimSpace(opt.StringValue())
			if val != "" {
				parts = append(parts, fmt.Sprintf("%s=%q", opt.Name, val))
			}
		case discordgo.ApplicationCommandOptionInteger:
			parts = append(parts, fmt.Sprintf("%s=%d", opt.Name, opt.IntValue()))
		case discordgo.ApplicationCommandOptionBoolean:
			parts = append(parts, fmt.Sprintf("%s=%t", opt.Name, opt.BoolValue()))
		}
	}
	return strings.Join(parts, " ")
}

func extractLeadingSlashCommand(content string) (string, bool) {
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, "/") {
		return "", false
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return "", false
	}
	name := strings.TrimPrefix(fields[0], "/")
	if idx := strings.Index(name, "@"); idx > 0 {
		name = name[:idx]
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return "", false
	}
	return name, true
}
