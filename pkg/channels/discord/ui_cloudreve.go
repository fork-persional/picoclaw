package discord

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/sipeed/picoclaw/pkg/logger"
)

const (
	cloudreveWebURL          = "https://cloudreve.stephen.id.vn"
	cloudreveTailscaleURL    = "https://homeserver310306.tail0c1b53.ts.net"
	cloudreveDefaultLoginURL = "http://100.123.94.61:8091/link/cloudreve/start"
	cloudreveStageTTL        = 15 * time.Minute
	cloudreveStageMaxSize    = int64(50 * 1024 * 1024)
)

func cloudreveLoginURLFromStatus(out map[string]any) string {
	if out != nil {
		if u := strings.TrimSpace(uiStr(out, "login_url")); u != "" {
			return u
		}
	}
	if envURL := strings.TrimRight(strings.TrimSpace(os.Getenv("LINK_PORTAL_PUBLIC_URL")), "/"); envURL != "" {
		return envURL + "/link/cloudreve/start"
	}
	return cloudreveDefaultLoginURL
}

func isCloudreveAuthError(err error) bool {
	if err == nil {
		return false
	}
	l := strings.ToLower(err.Error())
	return strings.Contains(l, "chưa kết nối cloudreve") ||
		strings.Contains(l, "token cloudreve") ||
		strings.Contains(l, "unauthorized") ||
		strings.Contains(l, "http 401")
}

// cloudreveStageDir returns a staging directory shared between picoclaw and webhook-bridge
// (bypassing systemd PrivateTmp=true on Linux while remaining temp-backed on dev machines).
func cloudreveStageDir() string {
	if envDir := strings.TrimSpace(os.Getenv("FXZ_CLOUDREVE_SHARED_STAGE_DIR")); envDir != "" {
		return envDir
	}
	if st, err := os.Stat("/opt/harness-agent/data"); err == nil && st.IsDir() {
		return "/opt/harness-agent/data/media/cloudreve-staging"
	}
	return filepath.Join(os.TempDir(), "fxz-staging")
}

// isCloudreveSaveIntent returns true when the message attached to a file (or replying to one)
// clearly instructs saving/uploading/retrying rather than asking the AI to inspect, OCR, or summarize it.
func isCloudreveSaveIntent(text string) bool {
	l := strings.ToLower(strings.TrimSpace(text))
	if l == "" {
		return true
	}
	for _, ask := range []string{"?", "đọc", "doc ", "ocr", "tóm tắt", "tom tat", "giải thích", "giai thich", "là gì", "la gi", "kiểm tra", "kiem tra", "phân tích", "phan tich", "so sánh", "so sanh", "dịch", "dich "} {
		if strings.Contains(l, ask) {
			return false
		}
	}
	for _, kw := range []string{
		"lưu", "luu", "save", "upload", "tải lên", "tai len",
		"cất vào", "cat vao", "bỏ vào kho", "bo vao kho", "đưa vào kho", "dua vao kho",
		"làm lại", "lam lai", "thử lại", "thu lai", "retry", "tải lại", "tai lai",
		"lưu cái này", "luu cai nay", "cất cái này", "lưu tệp này", "lưu file này",
	} {
		if strings.Contains(l, kw) {
			return true
		}
	}
	return false
}

// parseCloudreveTargetDirHint extracts an optional destination path hint from caption text.
// Defaults to "/" (root) so explicit save actions finish in 1 tap.
func parseCloudreveTargetDirHint(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "/"
	}
	l := strings.ToLower(trimmed)
	for _, kw := range []string{"root", "thư mục gốc", "thu muc goc", "gốc", "tự động lưu", "tu dong luu"} {
		if strings.Contains(l, kw) {
			return "/"
		}
	}
	for _, tok := range strings.Fields(trimmed) {
		if strings.HasPrefix(tok, "/") && len(tok) > 1 && !strings.Contains(tok, "..") {
			clean := filepath.ToSlash(filepath.Clean(tok))
			if strings.HasPrefix(clean, "/") {
				return clean
			}
		}
	}
	return "/"
}

func cloudrevePresetFolders() []discordgo.SelectMenuOption {
	monthDir := "/03-Discord-Uploads/" + time.Now().Format("2006-01")
	return []discordgo.SelectMenuOption{
		{Label: "🏠 Thư mục gốc (/)", Value: "/", Description: "Lưu thẳng ở ngoài cùng Cloudreve"},
		{Label: "📥 Hộp thư đến (/00-Inbox)", Value: "/00-Inbox", Description: "Tạm lưu để phân loại sau"},
		{Label: "📚 Học tập (/01-Tai-Lieu/Hoc-Tap)", Value: "/01-Tai-Lieu/Hoc-Tap", Description: "Giáo trình, slide, bài tập"},
		{Label: "💼 Công việc (/01-Tai-Lieu/Cong-Viec)", Value: "/01-Tai-Lieu/Cong-Viec", Description: "Tài liệu, báo cáo, hợp đồng"},
		{Label: "🗂️ Cá nhân (/01-Tai-Lieu/Ca-Nhan)", Value: "/01-Tai-Lieu/Ca-Nhan", Description: "Giấy tờ cá nhân thường"},
		{Label: "🤖 Dự án Harness (/02-Du-An/Harness-Agent)", Value: "/02-Du-An/Harness-Agent", Description: "Tài liệu, build FXZ Harness"},
		{Label: "🎵 Dự án WaveLink (/02-Du-An/WaveLink)", Value: "/02-Du-An/WaveLink", Description: "Tài liệu đi kèm WaveLink"},
		{Label: "📝 Dự án MemoStack (/02-Du-An/MemoStack)", Value: "/02-Du-An/MemoStack", Description: "Tài liệu đi kèm MemoStack"},
		{Label: "💬 Tải từ Discord (" + monthDir + ")", Value: monthDir, Description: "Lưu theo tháng hiện tại"},
		{Label: "🧰 Phần mềm & Backup (/04-Phan-Mem-Backup)", Value: "/04-Phan-Mem-Backup", Description: "Bộ cài, file cấu hình"},
	}
}

func formatBytesHuman(b int64) string {
	switch {
	case b >= 1024*1024*1024:
		return fmt.Sprintf("%.2f GB", float64(b)/(1024*1024*1024))
	case b >= 1024*1024:
		return fmt.Sprintf("%.2f MB", float64(b)/(1024*1024))
	case b >= 1024:
		return fmt.Sprintf("%.1f KB", float64(b)/1024)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func (c *DiscordChannel) handleCloudreveComponent(s *discordgo.Session, ic *discordgo.InteractionCreate, _ *discordgo.User, parts []string, values []string) {
	if len(parts) == 0 {
		return
	}
	switch parts[0] {
	case "connect":
		c.showCloudreveConnectCard(s, ic, true, true)
	case "status":
		c.showCloudreveStatusCard(s, ic, true, false)
	case "list":
		targetPath := "/"
		if len(parts) >= 2 && parts[1] != "" {
			if entry, ok := c.ensureUIStore().getDraft(parts[1]); ok {
				targetPath = uiStr(entry.Data, "path")
			}
		}
		c.showCloudreveListCard(s, ic, targetPath, true, false)
	case "open_pick":
		if len(values) == 1 {
			c.showCloudreveListCard(s, ic, values[0], true, false)
		}
	case "shares":
		c.showCloudreveSharesCard(s, ic, true, false)
	case "del_ask":
		if len(parts) < 2 {
			return
		}
		token := parts[1]
		entry, ok := c.ensureUIStore().getDraft(token)
		if !ok {
			c.sendInteractionCard(s, ic, uiErrorEmbed("Phiên đã hết hạn", "Hãy mở lại danh sách tệp Cloudreve rồi thử lại."), true, false)
			return
		}
		if !c.deferComponentUpdate(s, ic) {
			return
		}
		p := uiStr(entry.Data, "path")
		embed := uiEmbed(
			"🗑️ Xác nhận chuyển vào Thùng rác Cloudreve",
			fmt.Sprintf("Chuyển **`%s`** vào Thùng rác?\nBạn có thể khôi phục sau bằng lệnh khôi phục.", p),
			uiColorWarn,
			nil,
			"Xóa mềm an toàn — xóa vĩnh viễn cần Root PIN 6 số",
		)
		c.sendInteractionCard(s, ic, embed, true, true, uiActionRow(
			uiButton("ui:cr:del_ok:"+token, "Xác nhận xóa mềm", discordgo.DangerButton),
			uiButton("ui:cr:list", "Quay lại", discordgo.SecondaryButton),
		))
	case "del_ok":
		if len(parts) < 2 {
			return
		}
		c.runCloudreveDeleteConfirm(s, ic, parts[1])
	case "restore":
		if len(parts) < 2 {
			return
		}
		c.runCloudreveRestore(s, ic, parts[1])
	case "up_pick":
		if len(parts) < 2 || len(values) != 1 {
			return
		}
		c.updateCloudreveUploadDraftDir(s, ic, parts[1], values[0])
	case "up_save":
		if len(parts) < 2 {
			return
		}
		c.confirmCloudreveUploadDraft(s, ic, parts[1], "")
	case "up_save_root":
		if len(parts) < 2 {
			return
		}
		c.confirmCloudreveUploadDraft(s, ic, parts[1], "/")
	case "up_cancel":
		if len(parts) < 2 {
			return
		}
		c.cancelCloudreveUploadDraft(s, ic, parts[1])
	}
}

func (c *DiscordChannel) showCloudreveConnectCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, _ := callUIAPI("cr_status", nil)
	loginURL := cloudreveLoginURLFromStatus(out)
	oauthOK := uiBool(out, "oauth_configured")
	connected := uiBool(out, "connected")

	desc := "Bấm nút **Đăng nhập Cloudreve** bên dưới để mở trực tiếp trang đăng nhập trên trình duyệt.\n\n" +
		"• Đăng nhập xong hệ thống **tự động lưu token mã hóa** vào Vault và **gửi xác nhận về Discord** — không cần copy/dán token.\n" +
		"• Nếu đang có tệp chờ lưu ở kênh `#kho-tai-lieu`, đăng nhập xong chỉ cần quay lại bấm **Lưu ngay (/)**."
	if connected {
		if acc, ok := out["account"].(map[string]any); ok && uiStr(acc, "email") != "" {
			desc = fmt.Sprintf("✅ Hiện đã kết nối tài khoản **`%s`**.\n\n%s", uiStr(acc, "email"), desc)
		}
	}
	if !oauthOK {
		desc = "Chưa bật OAuth client tự động trên server — bấm nút bên dưới để mở cổng liên kết Tailscale hoặc dán token thủ công."
	}
	embed := uiEmbed("🔐 Đăng nhập Cloudreve", desc, uiColorSky, nil, "Kết nối an toàn qua mạng Tailscale riêng")
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred,
		uiActionRow(
			uiLinkButton("Đăng nhập Cloudreve", loginURL),
			uiButton("ui:modal:cr-connect", "Dán token thủ công", discordgo.SecondaryButton),
			uiButton("ui:cr:status", "Kiểm tra trạng thái", discordgo.SecondaryButton),
		),
	)
}

func (c *DiscordChannel) showCloudreveStatusCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("cr_status", nil)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể kết nối Cloudreve", err.Error()), ephemeral, deferred,
			uiActionRow(
				uiLinkButton("Đăng nhập Cloudreve", cloudreveLoginURLFromStatus(nil)),
				uiButton("ui:modal:cr-connect", "Dán token thủ công", discordgo.SecondaryButton),
				uiLinkButton("Mở Web Cloudreve", cloudreveWebURL),
			))
		return
	}
	loginURL := cloudreveLoginURLFromStatus(out)
	webURL := uiStr(out, "web_url")
	if webURL == "" {
		webURL = cloudreveWebURL
	}
	tsURL := uiStr(out, "tailscale_url")
	if tsURL == "" {
		tsURL = cloudreveTailscaleURL
	}
	ver := uiStr(out, "version")
	reachable := uiBool(out, "reachable")
	connected := uiBool(out, "connected")

	statusLine := "🔴 Không phản hồi"
	if reachable {
		statusLine = fmt.Sprintf("🟢 Đang hoạt động (v%s)", ver)
	}
	authLine := "⚠️ Chưa liên kết tài khoản API"
	if connected {
		if acc, ok := out["account"].(map[string]any); ok {
			authLine = fmt.Sprintf("✅ Đã kết nối (`%s`)", uiStr(acc, "email"))
		} else {
			authLine = "✅ Đã kết nối"
		}
	}
	capLine := "_Kết nối tài khoản để xem dung lượng chi tiết_"
	if capMap, ok := out["capacity"].(map[string]any); ok {
		used := int64(uiInt(capMap, "used"))
		total := int64(uiInt(capMap, "total"))
		if total > 0 {
			pct := float64(used) * 100.0 / float64(total)
			capLine = fmt.Sprintf("**%s / %s** (%.1f%%)", formatBytesHuman(used), formatBytesHuman(total), pct)
		} else {
			capLine = fmt.Sprintf("Đã dùng: **%s**", formatBytesHuman(used))
		}
	}

	embed := uiEmbed(
		"☁️ Trạng thái Cloudreve",
		fmt.Sprintf(
			"**Vai trò:** Kho lưu trữ tài liệu, file, folder công việc & dự án *(ảnh/video cá nhân giữ ở MediaVault)*\n\n"+
				"• **Dịch vụ:** %s\n• **Xác thực:** %s\n• **Dung lượng:** %s\n• **Web (CF Access OTP):** %s\n• **Tailscale HTTPS (>100MB):** %s",
			statusLine, authLine, capLine, webURL, tsURL,
		),
		uiColorSky,
		nil,
		"Vùng lưu trữ cô lập 30 GB · cảnh báo ở 80% / 90%",
	)
	primaryRow := []discordgo.MessageComponent{
		uiButton("ui:cr:list", "Xem thư mục gốc", discordgo.PrimaryButton),
		uiButton("ui:modal:cr-search", "Tìm tệp", discordgo.SecondaryButton),
		uiButton("ui:cr:shares", "Link chia sẻ", discordgo.SecondaryButton),
	}
	if !connected {
		primaryRow = []discordgo.MessageComponent{
			uiLinkButton("Đăng nhập Cloudreve", loginURL),
			uiButton("ui:modal:cr-connect", "Dán token thủ công", discordgo.SecondaryButton),
			uiButton("ui:cr:status", "Làm mới", discordgo.SecondaryButton),
		}
	}
	linkRow := []discordgo.MessageComponent{
		uiLinkButton("Mở Web Cloudreve", webURL),
		uiLinkButton("Mở qua Tailscale", tsURL),
	}
	if connected {
		linkRow = append(linkRow, uiLinkButton("Đăng nhập lại", loginURL))
	}
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred,
		uiActionRow(primaryRow...),
		uiActionRow(linkRow...),
	)
}

func (c *DiscordChannel) showCloudreveListCard(s *discordgo.Session, ic *discordgo.InteractionCreate, dirPath string, fromComponent, ephemeral bool) {
	if strings.TrimSpace(dirPath) == "" {
		dirPath = "/"
	}
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("cr_list", map[string]any{"path": dirPath, "limit": 20})
	if err != nil {
		loginURL := cloudreveLoginURLFromStatus(nil)
		if st, serr := callUIAPI("cr_status", nil); serr == nil {
			loginURL = cloudreveLoginURLFromStatus(st)
		}
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể mở thư mục Cloudreve", err.Error()), ephemeral, deferred,
			uiActionRow(
				uiLinkButton("Đăng nhập Cloudreve", loginURL),
				uiButton("ui:modal:cr-connect", "Dán token thủ công", discordgo.SecondaryButton),
				uiButton("ui:cr:status", "Trạng thái", discordgo.SecondaryButton),
			))
		return
	}
	curPath := uiStr(out, "path")
	if curPath == "" {
		curPath = dirPath
	}
	webURL := uiStr(out, "web_url")
	if webURL == "" {
		webURL = cloudreveWebURL
	}
	tsURL := uiStr(out, "tailscale_url")
	if tsURL == "" {
		tsURL = cloudreveTailscaleURL
	}
	items := uiSlice(out, "items")

	var lines []string
	var openOpts []discordgo.SelectMenuOption
	for _, raw := range items {
		m, _ := raw.(map[string]any)
		name := uiStr(m, "name")
		p := uiStr(m, "path")
		typ := uiStr(m, "type")
		sz := int64(uiInt(m, "size"))
		sens := uiBool(m, "sensitive")
		icon := "📄"
		extra := " · " + formatBytesHuman(sz)
		if typ == "folder" {
			icon = "📁"
			extra = ""
		}
		if sens {
			icon = "🔒"
		}
		lines = append(lines, fmt.Sprintf("%s **%s**%s", icon, uiOneLine(name, 80), extra))
		if typ == "folder" && !sens && len(p) <= 100 && len(openOpts) < 25 {
			openOpts = append(openOpts, discordgo.SelectMenuOption{
				Label: uiOneLine("📁 "+name, 95),
				Value: p,
			})
		}
	}
	desc := "_Thư mục này hiện đang trống._"
	if len(lines) > 0 {
		desc = strings.Join(lines, "\n")
	}
	embed := uiEmbed("📁 Cloudreve · "+curPath, desc, uiColorPrimary, nil, fmt.Sprintf("%d mục hiển thị · Thả file vào #kho-tai-lieu để tải lên", len(items)))

	var rows []discordgo.MessageComponent
	if len(openOpts) > 0 {
		rows = append(rows, uiSelectMenuRow("ui:cr:open_pick", "Mở thư mục con...", openOpts))
	}
	btnRow := []discordgo.MessageComponent{
		uiButton("ui:modal:cr-mkdir", "Tạo thư mục", discordgo.SuccessButton),
		uiButton("ui:modal:cr-search", "Tìm tệp", discordgo.SecondaryButton),
		uiButton("ui:cr:status", "Dung lượng", discordgo.SecondaryButton),
	}
	if curPath != "/" {
		parent := filepath.ToSlash(filepath.Dir(curPath))
		if parent == "." {
			parent = "/"
		}
		tok := c.ensureUIStore().putDraft("cr-dir", map[string]any{"path": parent})
		btnRow = append([]discordgo.MessageComponent{uiButton("ui:cr:list:"+tok, "⬆️ Thư mục cha", discordgo.SecondaryButton)}, btnRow...)
	}
	rows = append(rows, uiActionRow(btnRow...))
	rows = append(rows, uiActionRow(
		uiLinkButton("Mở trên Web", webURL),
		uiLinkButton("Mở qua Tailscale", tsURL),
	))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, rows...)
}

func (c *DiscordChannel) showCloudreveSearchCard(s *discordgo.Session, ic *discordgo.InteractionCreate, query string, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("cr_search", map[string]any{"query": query})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Tìm kiếm Cloudreve thất bại", err.Error()), ephemeral, deferred)
		return
	}
	items := uiSlice(out, "items")
	mode := uiStr(out, "mode")
	var lines []string
	var folderOpts []discordgo.SelectMenuOption
	for _, raw := range items {
		m, _ := raw.(map[string]any)
		name := uiStr(m, "name")
		p := uiStr(m, "path")
		typ := uiStr(m, "type")
		sens := uiBool(m, "sensitive")
		icon := "📄"
		if typ == "folder" {
			icon = "📁"
		}
		if sens {
			icon = "🔒"
		}
		lines = append(lines, fmt.Sprintf("%s **`%s`**", icon, uiOneLine(p, 110)))
		if typ == "folder" && !sens && len(p) <= 100 && len(folderOpts) < 25 {
			folderOpts = append(folderOpts, discordgo.SelectMenuOption{Label: uiOneLine(name, 95), Value: p})
		}
	}
	desc := fmt.Sprintf("Không tìm thấy tệp nào khớp với **%s**.", query)
	if len(lines) > 0 {
		desc = strings.Join(lines, "\n")
	}
	embed := uiEmbed("🔍 Kết quả tìm kiếm Cloudreve: "+uiOneLine(query, 60), desc, uiColorSky, nil, fmt.Sprintf("Chế độ: %s · %d kết quả", mode, len(items)))
	var rows []discordgo.MessageComponent
	if len(folderOpts) > 0 {
		rows = append(rows, uiSelectMenuRow("ui:cr:open_pick", "Mở thư mục kết quả...", folderOpts))
	}
	rows = append(rows, uiActionRow(
		uiButton("ui:cr:list", "Thư mục gốc", discordgo.SecondaryButton),
		uiLinkButton("Mở Web Cloudreve", cloudreveWebURL),
	))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, rows...)
}

func (c *DiscordChannel) showCloudreveSharesCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("cr_shares", map[string]any{"limit": 15})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải link chia sẻ", err.Error()), ephemeral, deferred)
		return
	}
	shares := uiSlice(out, "shares")
	var lines []string
	for _, raw := range shares {
		m, _ := raw.(map[string]any)
		name := uiStr(m, "source_name")
		if name == "" {
			name = "(Link chia sẻ)"
		}
		u := uiStr(m, "url")
		priv := ""
		if uiBool(m, "is_private") {
			priv = " 🔒"
		}
		lines = append(lines, fmt.Sprintf("• **%s**%s — %s", uiOneLine(name, 70), priv, u))
	}
	desc := "Chưa có liên kết chia sẻ nào."
	if len(lines) > 0 {
		desc = strings.Join(lines, "\n")
	}
	embed := uiEmbed("🔗 Liên kết chia sẻ Cloudreve", desc, uiColorSky, nil, fmt.Sprintf("%d liên kết đang hoạt động", len(shares)))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, uiActionRow(
		uiButton("ui:modal:cr-share", "Tạo link chia sẻ", discordgo.PrimaryButton),
		uiButton("ui:cr:list", "Quay lại thư mục", discordgo.SecondaryButton),
		uiLinkButton("Mở Web Cloudreve", cloudreveWebURL),
	))
}

func (c *DiscordChannel) runCloudreveDeleteConfirm(s *discordgo.Session, ic *discordgo.InteractionCreate, token string) {
	entry, ok := c.ensureUIStore().getDraft(token)
	if !ok {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Phiên đã hết hạn", "Vui lòng thực hiện lại."), true, false)
		return
	}
	deferred := c.deferComponentUpdate(s, ic)
	p := uiStr(entry.Data, "path")
	if _, err := callUIAPI("cr_delete", map[string]any{"path": p, "skip_soft_delete": false}); err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Xóa tệp thất bại", err.Error()), true, deferred)
		return
	}
	c.sendInteractionCard(s, ic, uiSuccessEmbed("Đã chuyển vào Thùng rác", fmt.Sprintf("Đã xóa mềm **`%s`** trên Cloudreve.", p), "Có thể khôi phục bằng nút bên dưới"), true, deferred, uiActionRow(
		uiButton("ui:cr:restore:"+token, "Khôi phục ngay", discordgo.SuccessButton),
		uiButton("ui:cr:list", "Xem thư mục", discordgo.SecondaryButton),
	))
}

func (c *DiscordChannel) runCloudreveRestore(s *discordgo.Session, ic *discordgo.InteractionCreate, token string) {
	entry, ok := c.ensureUIStore().getDraft(token)
	if !ok {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Phiên đã hết hạn", "Vui lòng thực hiện lại."), true, false)
		return
	}
	deferred := c.deferComponentUpdate(s, ic)
	p := uiStr(entry.Data, "path")
	if _, err := callUIAPI("cr_restore", map[string]any{"path": p}); err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Khôi phục thất bại", err.Error()), true, deferred)
		return
	}
	c.sendInteractionCard(s, ic, uiSuccessEmbed("Đã khôi phục", fmt.Sprintf("Tệp **`%s`** đã được khôi phục từ Thùng rác Cloudreve.", p), "Hoàn tất"), true, deferred, uiActionRow(
		uiButton("ui:cr:list", "Xem thư mục", discordgo.SecondaryButton),
	))
}

// stageDiscordAttachmentsForCloudreve downloads attachments (from current message or replied-to message)
// into the shared staging dir (bypassing PrivateTmp=true) and posts a 1-click confirmation card (TTL 15m).
// When replying with save/retry intent to a text/embed-only message, it stages the message as Markdown.
func (c *DiscordChannel) stageDiscordAttachmentsForCloudreve(m *discordgo.MessageCreate, refMsg *discordgo.Message) {
	crChan := strings.TrimSpace(os.Getenv("DISCORD_CLOUDREVE_CHANNEL_ID"))
	if crChan == "" || m.ChannelID != crChan || c.session == nil {
		return
	}
	sourceMsg := m.Message
	atts := m.Attachments
	if len(atts) == 0 && refMsg != nil && len(refMsg.Attachments) > 0 {
		sourceMsg = refMsg
		atts = refMsg.Attachments
	}
	if len(atts) == 0 {
		if refMsg == nil || !isCloudreveSaveIntent(m.Content) || (strings.TrimSpace(refMsg.Content) == "" && len(refMsg.Embeds) == 0) {
			return
		}
		c.stageDiscordMessageTextForCloudreve(m, refMsg)
		return
	}
	stageDir := cloudreveStageDir()
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		logger.WarnCF("discord", "Cannot create cloudreve staging dir", map[string]any{"dir": stageDir, "error": err.Error()})
		return
	}
	connected := false
	loginURL := cloudreveLoginURLFromStatus(nil)
	if st, err := callUIAPI("cr_status", nil); err == nil {
		connected = uiBool(st, "connected")
		loginURL = cloudreveLoginURLFromStatus(st)
	}
	defaultDir := parseCloudreveTargetDirHint(m.Content)
	for idx, att := range atts {
		if int64(att.Size) > cloudreveStageMaxSize {
			_, _ = c.session.ChannelMessageSendEmbed(m.ChannelID, uiErrorEmbed(
				"Tệp vượt giới hạn tải qua Discord",
				fmt.Sprintf("`%s` (%s) lớn hơn giới hạn 50 MB. Hãy tải trực tiếp qua Tailscale HTTPS: %s", att.Filename, formatBytesHuman(int64(att.Size)), cloudreveTailscaleURL),
			))
			continue
		}
		safeName := sanitizeStagingFilename(att.Filename)
		tmpFile, err := os.CreateTemp(stageDir, "cr-*-"+safeName)
		if err != nil {
			logger.WarnCF("discord", "Failed creating cloudreve staging temp file", map[string]any{"dir": stageDir, "error": err.Error()})
			continue
		}
		tmpPath := tmpFile.Name()
		if err := downloadURLToFile(att.URL, tmpFile, cloudreveStageMaxSize); err != nil {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
			logger.WarnCF("discord", "Failed staging attachment for Cloudreve", map[string]any{"file": att.Filename, "error": err.Error()})
			continue
		}
		_ = tmpFile.Close()

		// Ensure abandoned staging files are removed after TTL.
		time.AfterFunc(cloudreveStageTTL+1*time.Minute, func() {
			_ = os.Remove(tmpPath)
		})

		tok := c.ensureUIStore().putDraft("cr-upload", map[string]any{
			"local_path":        tmpPath,
			"name":              att.Filename,
			"size":              att.Size,
			"dst":               defaultDir,
			"connected":         connected,
			"login_url":         loginURL,
			"source_channel_id": sourceMsg.ChannelID,
			"source_message_id": sourceMsg.ID,
			"attachment_index":  idx,
		})
		embed, rows := buildCloudreveUploadConfirmCard(tok, att.Filename, int64(att.Size), defaultDir, connected, loginURL)
		if _, err := c.session.ChannelMessageSendComplex(m.ChannelID, &discordgo.MessageSend{
			Embeds:     []*discordgo.MessageEmbed{embed},
			Components: rows,
			Reference:  m.Reference(),
		}); err != nil {
			logger.WarnCF("discord", "Failed sending cloudreve confirm card", map[string]any{"error": err.Error()})
		}
	}
}

func (c *DiscordChannel) stageDiscordMessageTextForCloudreve(m *discordgo.MessageCreate, refMsg *discordgo.Message) {
	stageDir := cloudreveStageDir()
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		logger.WarnCF("discord", "Cannot create cloudreve staging dir", map[string]any{"dir": stageDir, "error": err.Error()})
		return
	}
	md := formatQuotedDiscordMessageMarkdown(refMsg)
	fileName := fmt.Sprintf("discord-note-%s.md", refMsg.ID)
	tmpFile, err := os.CreateTemp(stageDir, "cr-msg-*-"+fileName)
	if err != nil {
		return
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.WriteString(md); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return
	}
	_ = tmpFile.Close()
	time.AfterFunc(cloudreveStageTTL+1*time.Minute, func() { _ = os.Remove(tmpPath) })

	connected := false
	loginURL := cloudreveLoginURLFromStatus(nil)
	if st, err := callUIAPI("cr_status", nil); err == nil {
		connected = uiBool(st, "connected")
		loginURL = cloudreveLoginURLFromStatus(st)
	}
	defaultDir := parseCloudreveTargetDirHint(m.Content)
	tok := c.ensureUIStore().putDraft("cr-upload", map[string]any{
		"local_path":        tmpPath,
		"name":              fileName,
		"size":              len(md),
		"dst":               defaultDir,
		"connected":         connected,
		"login_url":         loginURL,
		"source_channel_id": refMsg.ChannelID,
		"source_message_id": refMsg.ID,
		"save_text_as_md":   true,
	})
	embed, rows := buildCloudreveUploadConfirmCard(tok, fileName, int64(len(md)), defaultDir, connected, loginURL)
	_, _ = c.session.ChannelMessageSendComplex(m.ChannelID, &discordgo.MessageSend{
		Embeds:     []*discordgo.MessageEmbed{embed},
		Components: rows,
		Reference:  m.Reference(),
	})
}

func formatQuotedDiscordMessageMarkdown(ref *discordgo.Message) string {
	var b strings.Builder
	author := "unknown"
	if ref.Author != nil && ref.Author.Username != "" {
		author = ref.Author.Username
	}
	b.WriteString("# Tin nhắn Discord\n\n")
	fmt.Fprintf(&b, "- **Tác giả:** %s\n", author)
	fmt.Fprintf(&b, "- **Thời gian:** %s\n", ref.Timestamp.Format(time.RFC3339))
	fmt.Fprintf(&b, "- **Message ID:** `%s`\n\n", ref.ID)
	if strings.TrimSpace(ref.Content) != "" {
		b.WriteString("## Nội dung\n\n")
		b.WriteString(strings.TrimSpace(ref.Content))
		b.WriteString("\n\n")
	}
	if len(ref.Embeds) > 0 {
		b.WriteString("## Embeds\n\n")
		for _, e := range ref.Embeds {
			if e.Title != "" {
				fmt.Fprintf(&b, "### %s\n", e.Title)
			}
			if e.Description != "" {
				b.WriteString(e.Description + "\n")
			}
			if e.URL != "" {
				fmt.Fprintf(&b, "Link: %s\n", e.URL)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// refetchDraftFromDiscord re-downloads a missing staged file directly from Discord's API
// using the stored source message coordinates so clicks keep working even after service restarts.
func (c *DiscordChannel) refetchDraftFromDiscord(entry *uiDraftEntry) (string, error) {
	if c.session == nil || entry == nil {
		return "", fmt.Errorf("không thể tải lại từ Discord")
	}
	srcChan := uiStr(entry.Data, "source_channel_id")
	srcMsg := uiStr(entry.Data, "source_message_id")
	if srcChan == "" || srcMsg == "" {
		return "", fmt.Errorf("không có thông tin tin nhắn gốc trên Discord")
	}
	msg, err := c.session.ChannelMessage(srcChan, srcMsg)
	if err != nil {
		return "", fmt.Errorf("đọc lại tin nhắn Discord thất bại: %w", err)
	}
	stageDir := cloudreveStageDir()
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		return "", err
	}
	if uiBool(entry.Data, "save_text_as_md") {
		md := formatQuotedDiscordMessageMarkdown(msg)
		fileName := uiStr(entry.Data, "name")
		tmpFile, err := os.CreateTemp(stageDir, "cr-msg-*-"+sanitizeStagingFilename(fileName))
		if err != nil {
			return "", err
		}
		tmpPath := tmpFile.Name()
		if _, err := tmpFile.WriteString(md); err != nil {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
			return "", err
		}
		_ = tmpFile.Close()
		return tmpPath, nil
	}
	idx := uiInt(entry.Data, "attachment_index")
	if idx < 0 || idx >= len(msg.Attachments) {
		return "", fmt.Errorf("tin nhắn gốc không còn tệp đính kèm thứ %d", idx)
	}
	att := msg.Attachments[idx]
	tmpFile, err := os.CreateTemp(stageDir, "cr-*-"+sanitizeStagingFilename(att.Filename))
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	if err := downloadURLToFile(att.URL, tmpFile, cloudreveStageMaxSize); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	_ = tmpFile.Close()
	return tmpPath, nil
}

func buildCloudreveUploadConfirmCard(token, filename string, size int64, selectedDir string, connected bool, loginURL string) (*discordgo.MessageEmbed, []discordgo.MessageComponent) {
	if strings.TrimSpace(selectedDir) == "" {
		selectedDir = "/"
	}
	if strings.TrimSpace(loginURL) == "" {
		loginURL = cloudreveDefaultLoginURL
	}
	opts := cloudrevePresetFolders()
	for i := range opts {
		opts[i].Default = (opts[i].Value == selectedDir)
	}
	saveLabel := "Lưu vào Cloudreve"
	if selectedDir == "/" {
		saveLabel = "Lưu ngay (/)"
	}

	if !connected {
		embed := uiEmbed(
			"🔐 Cần đăng nhập Cloudreve trước khi lưu",
			fmt.Sprintf(
				"• **Tệp đang chờ:** `%s` (%s)\n• **Đích lưu mặc định:** `%s`\n\nBấm **Đăng nhập Cloudreve** bên dưới để mở trang đăng nhập (tự quay lại Discord, không cần dán token). Xong rồi quay lại bấm **%s**.",
				uiOneLine(filename, 90), formatBytesHuman(size), selectedDir, saveLabel,
			),
			uiColorWarn,
			nil,
			"File tạm được giữ 15 phút để bạn đăng nhập xong lưu ngay",
		)
		rows := []discordgo.MessageComponent{
			uiSelectMenuRow("ui:cr:up_pick:"+token, "Đổi thư mục lưu...", opts),
			uiActionRow(
				uiLinkButton("Đăng nhập Cloudreve", loginURL),
				uiButton("ui:cr:up_save:"+token, saveLabel, discordgo.SuccessButton),
				uiButton("ui:modal:cr-up-custom:"+token, "Thư mục khác", discordgo.SecondaryButton),
				uiButton("ui:cr:up_cancel:"+token, "Bỏ qua", discordgo.DangerButton),
			),
		}
		return embed, rows
	}

	embed := uiEmbed(
		"☁️ Lưu tệp vào Cloudreve",
		fmt.Sprintf(
			"• **Tệp:** `%s` (%s)\n• **Thư mục đích:** `%s`\n\nBấm **%s** để lưu luôn hoặc chọn thư mục khác từ menu bên dưới.",
			uiOneLine(filename, 90), formatBytesHuman(size), selectedDir, saveLabel,
		),
		uiColorSky,
		nil,
		"File tạm sẽ tự xóa sau 15 phút nếu không xác nhận",
	)
	btnRow := []discordgo.MessageComponent{
		uiButton("ui:cr:up_save:"+token, saveLabel, discordgo.SuccessButton),
	}
	if selectedDir != "/" {
		btnRow = append(btnRow, uiButton("ui:cr:up_save_root:"+token, "Lưu ở root (/)", discordgo.PrimaryButton))
	}
	btnRow = append(btnRow,
		uiButton("ui:modal:cr-up-custom:"+token, "Thư mục khác", discordgo.SecondaryButton),
		uiButton("ui:cr:up_cancel:"+token, "Bỏ qua", discordgo.DangerButton),
	)
	rows := []discordgo.MessageComponent{
		uiSelectMenuRow("ui:cr:up_pick:"+token, "Chọn thư mục lưu...", opts),
		uiActionRow(btnRow...),
	}
	return embed, rows
}

func (c *DiscordChannel) updateCloudreveUploadDraftDir(s *discordgo.Session, ic *discordgo.InteractionCreate, token, dir string) {
	entry, ok := c.ensureUIStore().getDraft(token)
	if !ok {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Phiên đã hết hạn", "Hãy gửi lại tệp vào kênh."), true, false)
		return
	}
	entry.Data["dst"] = dir
	connected := uiBool(entry.Data, "connected")
	loginURL := uiStr(entry.Data, "login_url")
	if !connected {
		if st, err := callUIAPI("cr_status", nil); err == nil {
			connected = uiBool(st, "connected")
			loginURL = cloudreveLoginURLFromStatus(st)
			entry.Data["connected"] = connected
			entry.Data["login_url"] = loginURL
		}
	}
	c.ensureUIStore().putDraftWithToken(token, "cr-upload", entry.Data)
	deferred := c.deferComponentUpdate(s, ic)
	embed, rows := buildCloudreveUploadConfirmCard(token, uiStr(entry.Data, "name"), int64(uiInt(entry.Data, "size")), dir, connected, loginURL)
	c.sendInteractionCard(s, ic, embed, false, deferred, rows...)
}

func (c *DiscordChannel) confirmCloudreveUploadDraft(s *discordgo.Session, ic *discordgo.InteractionCreate, token, overrideDir string) {
	entry, ok := c.ensureUIStore().getDraft(token)
	if !ok {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Phiên tải lên đã hết hạn", "File tạm đã được dọn sau 15 phút. Hãy gửi lại tệp."), true, false)
		return
	}
	deferred := c.deferComponentUpdate(s, ic)
	localPath := uiStr(entry.Data, "local_path")
	fileName := uiStr(entry.Data, "name")
	dst := uiStr(entry.Data, "dst")
	if strings.TrimSpace(overrideDir) != "" {
		dst = strings.TrimSpace(overrideDir)
	}
	if strings.TrimSpace(dst) == "" {
		dst = "/"
	}
	if localPath == "" {
		if refetched, rerr := c.refetchDraftFromDiscord(&entry); rerr == nil {
			localPath = refetched
		}
	} else if _, serr := os.Stat(localPath); os.IsNotExist(serr) {
		if refetched, rerr := c.refetchDraftFromDiscord(&entry); rerr == nil {
			localPath = refetched
		}
	}

	out, err := callUIAPI("cr_upload_local", map[string]any{
		"local_path": localPath,
		"dst":        dst,
		"name":       fileName,
	})
	if err != nil {
		if isCloudreveAuthError(err) {
			loginURL := uiStr(entry.Data, "login_url")
			if st, serr := callUIAPI("cr_status", nil); serr == nil {
				loginURL = cloudreveLoginURLFromStatus(st)
			}
			entry.Data["dst"] = dst
			entry.Data["connected"] = false
			entry.Data["login_url"] = loginURL
			c.ensureUIStore().putDraftWithToken(token, "cr-upload", entry.Data)
			embed, rows := buildCloudreveUploadConfirmCard(token, fileName, int64(uiInt(entry.Data, "size")), dst, false, loginURL)
			c.sendInteractionCard(s, ic, embed, false, deferred, rows...)
			return
		}
		_ = os.Remove(localPath)
		c.sendInteractionCard(s, ic, uiErrorEmbed("Tải lên Cloudreve thất bại", err.Error()), false, deferred)
		return
	}
	_ = os.Remove(localPath)
	webURL := uiStr(out, "web_url")
	if webURL == "" {
		webURL = cloudreveWebURL
	}
	tsURL := uiStr(out, "tailscale_url")
	if tsURL == "" {
		tsURL = cloudreveTailscaleURL
	}
	fullPath := dst + "/" + fileName
	if dst == "/" {
		fullPath = "/" + fileName
	}
	dirTok := c.ensureUIStore().putDraft("cr-dir", map[string]any{"path": dst})
	fileTok := c.ensureUIStore().putDraft("cr-file", map[string]any{"path": fullPath})
	embed := uiSuccessEmbed(
		"Đã lưu vào Cloudreve",
		fmt.Sprintf("• **Tệp:** `%s`\n• **Đường dẫn:** `%s`\n• File tạm đã được dọn sạch.", uiOneLine(fileName, 90), fullPath),
		"Sẵn sàng mở trên Web hoặc qua Tailscale",
	)
	c.sendInteractionCard(s, ic, embed, false, deferred,
		uiActionRow(
			uiButton("ui:cr:list:"+dirTok, "Mở thư mục", discordgo.PrimaryButton),
			uiButton("ui:cr:del_ask:"+fileTok, "Xóa mềm", discordgo.DangerButton),
			uiLinkButton("Mở Web", webURL),
			uiLinkButton("Mở Tailscale", tsURL),
		),
	)
}

func (c *DiscordChannel) cancelCloudreveUploadDraft(s *discordgo.Session, ic *discordgo.InteractionCreate, token string) {
	if entry, ok := c.ensureUIStore().getDraft(token); ok {
		if lp := uiStr(entry.Data, "local_path"); lp != "" {
			_ = os.Remove(lp)
		}
	}
	deferred := c.deferComponentUpdate(s, ic)
	c.sendInteractionCard(s, ic, uiEmbed("⏭️ Đã bỏ qua tải lên", "Tệp tạm đã được xóa khỏi máy chủ, không lưu vào Cloudreve.", 0x64748B, nil, "Hoàn tất"), false, deferred)
}

func sanitizeStagingFilename(name string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"))
	base = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			return '_'
		}
		return r
	}, base)
	if base == "" || base == "." || base == ".." {
		return "file.bin"
	}
	return base
}

func downloadURLToFile(rawURL string, dst *os.File, maxBytes int64) error {
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(rawURL)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return err
	}
	if n > maxBytes {
		return fmt.Errorf("tệp vượt giới hạn %d bytes", maxBytes)
	}
	return nil
}
