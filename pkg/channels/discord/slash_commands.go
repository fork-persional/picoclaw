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
		{Name: "check-server", Description: "Kiểm tra tổng quan máy chủ (CPU, RAM, Ổ đĩa, Dịch vụ & Docker)"},
		{Name: "ram", Description: "Xem nhanh tình trạng RAM, CPU, Swap và dung lượng ổ đĩa"},
		{Name: "services", Description: "Xem trạng thái các dịch vụ đang chạy trên máy chủ"},
		{Name: "docker", Description: "Xem trạng thái các ứng dụng Docker đang hoạt động"},
		{Name: "tunnels", Description: "Mở nhanh danh sách đường dẫn truy cập các ứng dụng"},
		{Name: "daily-report", Description: "Xem báo cáo tổng hợp hôm nay (thời tiết, công việc, lịch học)"},
		{Name: "morning", Description: "Xem bản tin buổi sáng kèm nút chuyển nhanh các mục"},
		{Name: "evening", Description: "Xem bản tin tổng kết cuối ngày"},
		{
			Name:        "weather",
			Description: "Xem dự báo thời tiết hôm nay và ngày mai",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "locations",
					Description: "Khu vực muốn xem (bỏ trống để dùng mặc định)",
					Required:    false,
				},
			},
		},
		{
			Name:        "jira",
			Description: "Xem bảng công việc Jira kèm nút lọc và xem chi tiết",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "filter",
					Description: "Lọc theo trạng thái công việc",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Đang xử lý", Value: "active"},
						{Name: "Cần làm", Value: "todo"},
						{Name: "Đang thực hiện", Value: "in_progress"},
						{Name: "Tất cả", Value: "all"},
					},
				},
			},
		},
		{
			Name:        "lark",
			Description: "Xem lịch học trên Lark Base kèm nút chuyển ngày",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "date",
					Description: "Ngày bắt đầu YYYY-MM-DD (bỏ trống là hôm nay)",
					Required:    false,
				},
				{
					Type:        discordgo.ApplicationCommandOptionInteger,
					Name:        "days",
					Description: "Số ngày cần xem (1-7, mặc định hôm nay)",
					Required:    false,
				},
			},
		},
		{
			Name:        "watch-repo",
			Description: "Thêm kho mã nguồn GitHub vào danh sách tự động theo dõi",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "repo",
					Description: "Link GitHub hoặc tên kho (bỏ trống để nhập qua biểu mẫu)",
					Required:    false,
				},
			},
		},
		{
			Name:        "unwatch-repo",
			Description: "Chọn kho mã nguồn GitHub cần ngừng theo dõi",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "repo",
					Description: "Bỏ trống để chọn trực tiếp từ danh sách",
					Required:    false,
				},
			},
		},
		{
			Name:        "watch-pr",
			Description: "Theo dõi một Pull Request cụ thể trên GitHub",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "repo",
					Description: "Link PR hoặc tên kho (bỏ trống để nhập qua biểu mẫu)",
					Required:    false,
				},
				{
					Type:        discordgo.ApplicationCommandOptionInteger,
					Name:        "number",
					Description: "Số thứ tự Pull Request",
					Required:    false,
				},
			},
		},
		{
			Name:        "unwatch-pr",
			Description: "Chọn Pull Request cần ngừng theo dõi",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "repo",
					Description: "Bỏ trống để chọn trực tiếp từ danh sách",
					Required:    false,
				},
				{
					Type:        discordgo.ApplicationCommandOptionInteger,
					Name:        "number",
					Description: "Số thứ tự Pull Request",
					Required:    false,
				},
			},
		},
		{Name: "list-watch", Description: "Quản lý danh sách kho và Pull Request đang theo dõi"},
		{
			Name:        "pr-review",
			Description: "Xem nhanh trạng thái, nhánh và thay đổi của Pull Request",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "repo",
					Description: "Bỏ trống để chọn từ danh sách hoặc nhập link",
					Required:    false,
				},
				{
					Type:        discordgo.ApplicationCommandOptionInteger,
					Name:        "number",
					Description: "Số thứ tự Pull Request",
					Required:    false,
				},
			},
		},
		{
			Name:        "pr-limit",
			Description: "Chọn giới hạn số lần thông báo mỗi ngày cho từng Pull Request",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionInteger,
					Name:        "limit",
					Description: "Giới hạn mỗi ngày (bỏ trống để bấm chọn nhanh)",
					Required:    false,
				},
			},
		},
		{
			Name:        "save-note",
			Description: "Lưu nhanh ghi chú hoặc quy tắc vào hệ thống qua biểu mẫu",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "category",
					Description: "Nhóm ghi chú (bỏ trống để chọn trên giao diện)",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Học tập", Value: "study"},
						{Name: "Kho mã nguồn", Value: "repo"},
						{Name: "Quy tắc", Value: "rule"},
						{Name: "Ghi chú chung", Value: "general"},
					},
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "title",
					Description: "Tiêu đề ngắn",
					Required:    false,
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "content",
					Description: "Nội dung chi tiết",
					Required:    false,
				},
			},
		},
		{
			Name:        "notes",
			Description: "Xem và lọc các ghi chú hệ thống đã lưu",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "query",
					Description: "Từ khóa cần tìm (bỏ trống để xem tất cả)",
					Required:    false,
				},
			},
		},
		{
			Name:        "set-weather",
			Description: "Chọn hoặc nhập khu vực xem thời tiết mặc định",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "locations",
					Description: "Bỏ trống để chọn nhanh trên giao diện",
					Required:    false,
				},
			},
		},
		{
			Name:        "memory",
			Description: "Xem và quản lý những thói quen trợ lý đã ghi nhớ về bạn",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "category",
					Description: "Lọc theo nhóm trí nhớ",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Công việc", Value: "work"},
						{Name: "Học tập", Value: "study"},
						{Name: "Kỹ thuật", Value: "tech"},
						{Name: "Thói quen", Value: "habit"},
						{Name: "Mục tiêu", Value: "goal"},
						{Name: "Sở thích", Value: "preference"},
					},
				},
			},
		},
		{
			Name:        "forget",
			Description: "Chọn mục trí nhớ muốn trợ lý quên đi từ danh sách",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionInteger,
					Name:        "id",
					Description: "Bỏ trống để chọn theo tên nội dung",
					Required:    false,
				},
			},
		},
		{Name: "reflect", Description: "Đúc kết những thói quen và mục tiêu gần đây của bạn"},
		{Name: "np-set-pin", Description: "Đặt hoặc đổi mã PIN Root 6 số qua biểu mẫu ẩn"},
		{Name: "np-unlock", Description: "Mở khóa quyền quản trị Root (30 ngày) qua biểu mẫu ẩn"},
		{Name: "np-lock", Description: "Khóa ngay phiên quyền quản trị Root đang mở"},
		{Name: "np-status", Description: "Xem bảng tổng quan NodePilot, dịch vụ và Docker"},
		{Name: "np-metrics", Description: "Xem lịch sử tải CPU, RAM và ổ đĩa từ NodePilot"},
		{Name: "np-audit", Description: "Xem nhật ký vận hành và sự cố hệ thống"},
		{
			Name:        "np-logs",
			Description: "Chọn dịch vụ hoặc ứng dụng để xem nhật ký hoạt động",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "target", Description: "Bỏ trống để chọn trực tiếp từ danh sách", Required: false},
				{Type: discordgo.ApplicationCommandOptionInteger, Name: "lines", Description: "Số dòng hiển thị (10-100)", Required: false},
			},
		},
		{
			Name:        "vps-start",
			Description: "Chọn hệ thống cần khởi động trên máy chủ",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "stack", Description: "Bỏ trống để chọn từ danh sách", Required: false},
				{Type: discordgo.ApplicationCommandOptionString, Name: "pin", Description: "Tùy chọn (khuyên mở khóa qua nút ẩn)", Required: false},
			},
		},
		{
			Name:        "vps-restart",
			Description: "Chọn hệ thống hoặc dịch vụ cần khởi động lại",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "target", Description: "Bỏ trống để chọn từ danh sách", Required: false},
				{Type: discordgo.ApplicationCommandOptionString, Name: "pin", Description: "Tùy chọn (khuyên mở khóa qua nút ẩn)", Required: false},
			},
		},
		{Name: "vps-boot-history", Description: "Xem lịch sử các lần máy chủ khởi động lại"},
		{Name: "quota", Description: "Xem hạn mức còn lại của các tài khoản AI trên 9Router"},
		{Name: "yt-my-playlists", Description: "Duyệt danh sách phát YouTube của bạn và bấm chọn theo dõi"},
		{
			Name:        "yt-watch",
			Description: "Chọn tài khoản và nguồn YouTube để đồng bộ vào WaveLink",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "playlist", Description: "Bỏ trống để chọn trực tiếp từ danh sách", Required: false},
				{Type: discordgo.ApplicationCommandOptionString, Name: "title", Description: "Tên gợi nhớ tùy chọn", Required: false},
			},
		},
		{
			Name:        "yt-unwatch",
			Description: "Chọn nguồn YouTube muốn ngừng theo dõi từ danh sách",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "playlist", Description: "Bỏ trống để chọn trực tiếp theo tên", Required: false},
			},
		},
		{Name: "yt-list", Description: "Quản lý các nguồn YouTube đang theo dõi và lịch sử đồng bộ"},
		{Name: "yt-sync", Description: "Quét và đồng bộ ngay các video mới vào WaveLink"},
		{Name: "wl-connect", Description: "Kết nối hoặc cập nhật tài khoản WaveLink qua biểu mẫu ẩn"},
		{
			Name:        "wl-import",
			Description: "Nhập nhanh một video YouTube vào thư viện WaveLink",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "url", Description: "Bỏ trống để dán link qua biểu mẫu", Required: false},
			},
		},
		{
			Name:        "wl-list",
			Description: "Duyệt hoặc tìm kiếm bài hát trong thư viện WaveLink",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "search", Description: "Từ khóa tên bài hoặc tác giả", Required: false},
			},
		},
		{Name: "wl-stats", Description: "Xem thống kê thư viện âm thanh WaveLink"},
		{Name: "memo-connect", Description: "Kết nối tài khoản MemoStack qua biểu mẫu ẩn"},
		{Name: "memo-accounts", Description: "Xem và chuyển đổi các tài khoản MemoStack đã kết nối"},
		{
			Name:        "memo-search",
			Description: "Tìm kiếm ghi chú trong MemoStack (tự động che thông tin nhạy cảm)",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "query", Description: "Bỏ trống để nhập từ khóa qua biểu mẫu", Required: false},
				{Type: discordgo.ApplicationCommandOptionString, Name: "account", Description: "Tài khoản MemoStack (tùy chọn)", Required: false},
			},
		},
		{
			Name:        "memo-list",
			Description: "Xem danh sách ghi chú gần đây và bấm chọn đọc trên MemoStack",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "account", Description: "Tài khoản MemoStack (tùy chọn)", Required: false},
				{Type: discordgo.ApplicationCommandOptionString, Name: "tag", Description: "Lọc theo nhãn", Required: false},
			},
		},
		{
			Name:        "memo-read",
			Description: "Chọn ghi chú MemoStack để đọc chi tiết, sửa hoặc xóa",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "id", Description: "Tên ghi chú cần đọc (bỏ trống để chọn từ danh sách)", Required: false},
				{Type: discordgo.ApplicationCommandOptionString, Name: "account", Description: "Tài khoản MemoStack (tùy chọn)", Required: false},
			},
		},
		{
			Name:        "memo-add",
			Description: "Tạo ghi chú mới vào MemoStack qua biểu mẫu nhiều dòng",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "title", Description: "Bỏ trống để nhập qua biểu mẫu", Required: false},
				{Type: discordgo.ApplicationCommandOptionString, Name: "content", Description: "Bỏ trống để nhập qua biểu mẫu", Required: false},
				{Type: discordgo.ApplicationCommandOptionString, Name: "account", Description: "Tài khoản MemoStack (tùy chọn)", Required: false},
			},
		},
		{
			Name:        "router-oauth",
			Description: "Chọn nhà cung cấp AI để kết nối vào 9Router bằng OAuth",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "provider",
					Description: "Bỏ trống để chọn trực tiếp trên giao diện",
					Required:    false,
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
		{Name: "router-add-key", Description: "Thêm API Key nhà cung cấp AI qua biểu mẫu bảo mật"},
		{Name: "google-connect", Description: "Kết nối Google (Gmail, Lịch & YouTube) với thẻ 1 chạm"},
		{Name: "sec-verify-pin", Description: "Xác thực mã PIN bảo mật (mở khóa 5 phút) qua biểu mẫu ẩn"},
		{
			Name:        "sec-otp-request",
			Description: "Gửi mã xác nhận OTP 6 số về Gmail liên kết",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "purpose",
					Description: "Bỏ trống để chọn mục đích trên giao diện",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Khôi phục mã PIN Root", Value: "reset_pin"},
						{Name: "Đổi mã PIN Root 2 lớp", Value: "change_pin"},
						{Name: "Đổi mật khẩu tài khoản", Value: "change_password"},
						{Name: "Khôi phục bản sao lưu", Value: "restore_backup"},
					},
				},
			},
		},
		{Name: "sec-reset-pin", Description: "Khôi phục mã PIN Root bằng OTP Gmail qua biểu mẫu ẩn"},
		{Name: "sec-change-pin", Description: "Đổi mã PIN Root 2 lớp qua biểu mẫu ẩn"},
		{
			Name:        "backup-list",
			Description: "Xem danh sách bản sao lưu mã hóa trên Google Drive",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "target",
					Description: "Hệ thống cần xem",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Tất cả hệ thống", Value: "all"},
						{Name: "WaveLink (Âm thanh)", Value: "wavelink"},
						{Name: "MemoStack (Ghi chú)", Value: "memostack"},
						{Name: "Hạ tầng máy chủ", Value: "infra"},
					},
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "tier",
					Description: "Chu kỳ lưu trữ",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Hằng ngày", Value: "daily"},
						{Name: "Hằng tuần", Value: "weekly"},
						{Name: "Hằng tháng", Value: "monthly"},
					},
				},
			},
		},
		{Name: "backup-set-key", Description: "Lưu khóa giải mã sao lưu Age an toàn vào Vault"},
		{
			Name:        "backup-restore",
			Description: "Mở bảng khôi phục hoặc kiểm tra bản sao lưu Google Drive",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "target",
					Description: "Bỏ trống để chọn trên giao diện",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "WaveLink (Âm thanh)", Value: "wavelink"},
						{Name: "MemoStack (Ghi chú)", Value: "memostack"},
						{Name: "Hạ tầng máy chủ", Value: "infra"},
					},
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "tier",
					Description: "Chu kỳ lưu trữ",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Hằng ngày", Value: "daily"},
						{Name: "Hằng tuần", Value: "weekly"},
						{Name: "Hằng tháng", Value: "monthly"},
					},
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "file",
					Description: "Bản sao lưu cụ thể (mặc định mới nhất)",
					Required:    false,
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "mode",
					Description: "Chế độ kiểm tra an toàn hoặc khôi phục thật",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{Name: "Khôi phục dữ liệu thật", Value: "restore"},
						{Name: "Chỉ kiểm tra giải mã an toàn", Value: "verify_only"},
					},
				},
				{
					Type:        discordgo.ApplicationCommandOptionBoolean,
					Name:        "drop",
					Description: "Chỉ MemoStack: dọn dữ liệu cũ trước khi nạp",
					Required:    false,
				},
				{
					Type:        discordgo.ApplicationCommandOptionBoolean,
					Name:        "send_otp",
					Description: "Gửi mã OTP 6 số về Gmail trước",
					Required:    false,
				},
			},
		},
		{Name: "cr-connect", Description: "Đăng nhập Cloudreve 1 chạm (tự quay lại Discord)"},
		{Name: "cr-status", Description: "Xem trạng thái kết nối và dung lượng Cloudreve"},
		{
			Name:        "cr-ls",
			Description: "Liệt kê thư mục và tệp trên Cloudreve",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "path", Description: "Đường dẫn (mặc định '/')", Required: false},
			},
		},
		{
			Name:        "cr-search",
			Description: "Tìm kiếm tệp trên Cloudreve",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "query", Description: "Từ khóa tìm kiếm", Required: false},
			},
		},
		{
			Name:        "cr-mkdir",
			Description: "Tạo thư mục mới trên Cloudreve",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "path", Description: "Đường dẫn thư mục mới", Required: false},
			},
		},
		{Name: "cr-share", Description: "Tạo link chia sẻ tệp/thư mục trên Cloudreve"},
		{Name: "cr-shares", Description: "Xem danh sách link chia sẻ Cloudreve đang hoạt động"},
		{Name: "vc-join", Description: "Mời JARVIS vào phòng thoại bạn đang tham gia"},
		{Name: "vc-leave", Description: "Cho JARVIS rời khỏi phòng thoại hiện tại"},
		{Name: "clear-chat", Description: "Làm mới cuộc trò chuyện của kênh hiện tại"},
		{Name: "fxz", Description: "Mở Bảng điều khiển trung tâm với toàn bộ nút chọn nhanh"},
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

func slashOptionString(data discordgo.ApplicationCommandInteractionData, name string) string {
	for _, opt := range data.Options {
		if opt.Name == name && opt.Type == discordgo.ApplicationCommandOptionString {
			return strings.TrimSpace(opt.StringValue())
		}
	}
	return ""
}

func slashOptionInt(data discordgo.ApplicationCommandInteractionData, name string) (int, bool) {
	for _, opt := range data.Options {
		if opt.Name == name && opt.Type == discordgo.ApplicationCommandOptionInteger {
			return int(opt.IntValue()), true
		}
	}
	return 0, false
}

func slashOptionBool(data discordgo.ApplicationCommandInteractionData, name string) (bool, bool) {
	for _, opt := range data.Options {
		if opt.Name == name && opt.Type == discordgo.ApplicationCommandOptionBoolean {
			return opt.BoolValue(), true
		}
	}
	return false, false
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
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không có quyền truy cập", "Bạn không có quyền sử dụng trợ lý này."), true, false)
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

	if c.requiresCommandChannel(ic.GuildID, ic.ChannelID, cmdName) {
		switch cmdName {
		case "daily-report", "morning", "evening", "reflect":
			c.offerCommandChannel(s, ic, user, cmdName, buildSlashCommandText(data), nil, false)
		case "clear-chat":
			c.offerCommandChannel(s, ic, user, cmdName, "/clear", nil, false)
		default:
			c.offerCommandChannel(s, ic, user, cmdName, "", func(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User) {
				c.runSlashInteraction(s, ic, user, cmdName, data)
			}, false)
		}
		return
	}
	c.runSlashInteraction(s, ic, user, cmdName, data)
}

func (c *DiscordChannel) runSlashInteraction(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, cmdName string, data discordgo.ApplicationCommandInteractionData) {
	switch cmdName {
	case "fxz":
		embed, rows := buildControlHubCard(c.defaultHubCategoryForChannel(ic.ChannelID))
		c.sendInteractionCard(s, ic, embed, true, false, rows...)
		return
	case "cr-connect":
		c.showCloudreveConnectCard(s, ic, false, true)
		return
	case "cr-status":
		c.showCloudreveStatusCard(s, ic, false, false)
		return
	case "cr-ls":
		c.showCloudreveListCard(s, ic, slashOptionString(data, "path"), false, false)
		return
	case "cr-search":
		q := slashOptionString(data, "query")
		if q == "" {
			c.openUIModal(s, ic, "cr-search")
			return
		}
		c.showCloudreveSearchCard(s, ic, q, false, false)
		return
	case "cr-mkdir":
		p := slashOptionString(data, "path")
		if p == "" {
			c.openUIModal(s, ic, "cr-mkdir")
			return
		}
		deferred := c.deferInteractionResponse(s, ic, true)
		if _, err := callUIAPI("cr_mkdir", map[string]any{"path": p}); err != nil {
			c.sendInteractionCard(s, ic, uiErrorEmbed("Tạo thư mục thất bại", err.Error()), true, deferred)
			return
		}
		c.sendInteractionCard(s, ic, uiSuccessEmbed("Đã tạo thư mục", fmt.Sprintf("Thư mục **`%s`** đã sẵn sàng trên Cloudreve.", p), "Hoàn tất"), true, deferred)
		return
	case "cr-share":
		c.openUIModal(s, ic, "cr-share")
		return
	case "cr-shares":
		c.showCloudreveSharesCard(s, ic, false, false)
		return
	case "clear-chat":
		c.sendClearChatCard(s, ic, user, false)
		return
	case "vc-join", "vc-leave":
		c.handleVoiceSlashCommand(s, ic, user, cmdName)
		return

	// --- Infrastructure & NodePilot ---
	case "check-server":
		c.showServerVitalsCard(s, ic, "all", false, false)
		return
	case "ram":
		c.showServerVitalsCard(s, ic, "ram", false, false)
		return
	case "services":
		c.showServerVitalsCard(s, ic, "services", false, false)
		return
	case "docker":
		c.showServerVitalsCard(s, ic, "docker", false, false)
		return
	case "tunnels":
		c.showTunnelsCard(s, ic, false, false)
		return
	case "np-status":
		c.showNPStatusCard(s, ic, false, false)
		return
	case "np-metrics":
		c.showNPMetricsCard(s, ic, false, false)
		return
	case "np-audit":
		c.showNPAuditCard(s, ic, false, false)
		return
	case "vps-boot-history":
		c.showBootHistoryCard(s, ic, false, false)
		return
	case "np-logs":
		target := slashOptionString(data, "target")
		lines, _ := slashOptionInt(data, "lines")
		c.showNPLogsView(s, ic, target, lines, false, false)
		return
	case "vps-start":
		stack := slashOptionString(data, "stack")
		if stack == "" {
			c.showVPSControlPicker(s, ic, "start", false, false)
		} else {
			c.runVPSControlCard(s, ic, user, "start", stack, false)
		}
		return
	case "vps-restart":
		target := slashOptionString(data, "target")
		if target == "" {
			c.showVPSControlPicker(s, ic, "restart", false, false)
		} else {
			c.runVPSControlCard(s, ic, user, "restart", target, false)
		}
		return

	// --- YouTube & WaveLink ---
	case "yt-watch", "yt-my-playlists":
		c.handleYouTubeWatchSlash(s, ic, data)
		return
	case "yt-unwatch":
		pl := slashOptionString(data, "playlist")
		if pl == "" {
			c.showYouTubeUnwatchPicker(s, ic, false, false)
		} else {
			c.runYouTubeUnwatchCard(s, ic, pl, false)
		}
		return
	case "yt-list":
		c.showYouTubeListCard(s, ic, false, false)
		return
	case "yt-sync":
		c.showYouTubeSyncCard(s, ic, "", false, false, false)
		return
	case "wl-stats":
		c.showWaveLinkStatsCard(s, ic, false, false)
		return
	case "wl-list":
		c.showWaveLinkListCard(s, ic, slashOptionString(data, "search"), false, false)
		return
	case "wl-import":
		u := slashOptionString(data, "url")
		if u == "" {
			c.openUIModal(s, ic, "wl-import")
		} else {
			c.runWaveLinkImportCard(s, ic, u)
		}
		return

	// --- MemoStack ---
	case "memo-accounts":
		c.showMemoAccountsCard(s, ic, false, false)
		return
	case "memo-list":
		c.showMemoListCard(s, ic, slashOptionString(data, "account"), slashOptionString(data, "tag"), false, false)
		return
	case "memo-search":
		q := slashOptionString(data, "query")
		acct := slashOptionString(data, "account")
		if q == "" {
			c.openUIModal(s, ic, "memo-search", acct)
		} else {
			c.showMemoSearchCard(s, ic, acct, q, false, false)
		}
		return
	case "memo-read":
		id := slashOptionString(data, "id")
		acct := slashOptionString(data, "account")
		if id == "" {
			c.showMemoReadPicker(s, ic, acct, false, false)
		} else {
			c.showMemoDetailCard(s, ic, acct, id, false)
		}
		return
	case "memo-add":
		title := slashOptionString(data, "title")
		content := slashOptionString(data, "content")
		acct := slashOptionString(data, "account")
		if title == "" || content == "" {
			c.openUIModal(s, ic, "memo-add", acct)
		} else {
			c.runMemoCreateCard(s, ic, acct, title, content, nil, false)
		}
		return

	// --- 9Router & Weather ---
	case "quota":
		c.showQuotaCard(s, ic, false, false)
		return
	case "weather":
		c.showWeatherCard(s, ic, slashOptionString(data, "locations"), false, false)
		return
	case "set-weather":
		locs := slashOptionString(data, "locations")
		if locs == "" {
			c.showSetWeatherPicker(s, ic, false)
		} else {
			c.runSetWeatherCard(s, ic, locs)
		}
		return

	// --- GitHub Watch & PR ---
	case "list-watch":
		c.showWatchListCard(s, ic, false, false)
		return
	case "watch-repo":
		repo := slashOptionString(data, "repo")
		if repo == "" {
			c.openUIModal(s, ic, "watch-repo")
		} else {
			c.runWatchRepoCard(s, ic, repo)
		}
		return
	case "unwatch-repo":
		repo := slashOptionString(data, "repo")
		if repo == "" {
			c.showUnwatchRepoPicker(s, ic, false, false)
		} else {
			c.runUnwatchRepoCard(s, ic, repo, false)
		}
		return
	case "watch-pr":
		repo := slashOptionString(data, "repo")
		num, _ := slashOptionInt(data, "number")
		if repo == "" {
			c.openUIModal(s, ic, "watch-pr")
		} else {
			c.runWatchPRCard(s, ic, repo, num)
		}
		return
	case "unwatch-pr":
		repo := slashOptionString(data, "repo")
		num, hasNum := slashOptionInt(data, "number")
		if repo == "" || !hasNum {
			c.showUnwatchPRPicker(s, ic, false, false)
		} else {
			c.runUnwatchPRCard(s, ic, repo, num, false)
		}
		return
	case "pr-review":
		repo := slashOptionString(data, "repo")
		num, _ := slashOptionInt(data, "number")
		if repo == "" {
			c.showPRReviewPicker(s, ic, false, false)
		} else {
			c.showPRReviewCard(s, ic, repo, num, false, false)
		}
		return
	case "pr-limit":
		lim, hasLim := slashOptionInt(data, "limit")
		if !hasLim || lim <= 0 {
			c.showPRLimitCard(s, ic, false, false)
		} else {
			c.runPRLimitCard(s, ic, lim, false)
		}
		return

	// --- Memory & System Notes ---
	case "memory":
		c.showMemoryCard(s, ic, slashOptionString(data, "category"), false, false)
		return
	case "forget":
		id, hasID := slashOptionInt(data, "id")
		if !hasID || id <= 0 {
			c.showForgetMemoryPicker(s, ic, false, false)
		} else {
			c.runForgetMemoryCard(s, ic, fmt.Sprintf("%d", id), false)
		}
		return
	case "notes":
		c.showNotesCard(s, ic, slashOptionString(data, "query"), "", false, false)
		return
	case "save-note":
		cat := slashOptionString(data, "category")
		title := slashOptionString(data, "title")
		content := slashOptionString(data, "content")
		if title == "" || content == "" {
			if cat != "" {
				c.openUIModal(s, ic, "save-note", cat)
			} else {
				c.showSaveNotePicker(s, ic)
			}
		} else {
			c.runSaveNoteCard(s, ic, cat, title, content)
		}
		return

	// --- Jira & Lark ---
	case "jira":
		c.showJiraCard(s, ic, user, slashOptionString(data, "filter"), false, false)
		return
	case "lark":
		days, hasDays := slashOptionInt(data, "days")
		if !hasDays {
			days = 1
		}
		c.showLarkCard(s, ic, user, slashOptionString(data, "date"), days, false, false)
		return
	}

	if c.maybeHandleSecretSlashCommand(s, ic, user, cmdName, data) {
		return
	}

	// AI-synthesized commands (/daily-report, /morning, /evening, /reflect):
	// Friendly human-oriented acknowledgment (zero raw command syntax) + attach interactive buttons on final reply!
	cmdText := buildSlashCommandText(data)
	c.ensureUIStore().setPendingCommand(ic.ChannelID, cmdName)
	embed := uiEmbed(
		"⏳ "+friendlyCommandName(cmdName),
		friendlyDispatchNotice(cmdName),
		uiColorPrimary,
		nil,
		"Đang tổng hợp dữ liệu...",
	)
	c.sendInteractionCard(s, ic, embed, true, false)
	c.dispatchSlashCommand(ic, user, cmdText)
}

func (c *DiscordChannel) dispatchSlashCommand(ic *discordgo.InteractionCreate, user *discordgo.User, cmdText string) error {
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
	return c.HandleInboundContext(c.ctx, ic.ChannelID, cmdText, nil, inboundCtx, sender)
}

func (c *DiscordChannel) respondInteractionText(s *discordgo.Session, ic *discordgo.InteractionCreate, content string, ephemeral bool) {
	var flags discordgo.MessageFlags
	if ephemeral || isEphemeralUIMessage(ic) {
		flags = discordgo.MessageFlagsEphemeral
	}
	err := s.InteractionRespond(ic.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content:         content,
			Flags:           flags,
			Components:      c.withUIBack(ic, nil),
			AllowedMentions: &discordgo.MessageAllowedMentions{},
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
