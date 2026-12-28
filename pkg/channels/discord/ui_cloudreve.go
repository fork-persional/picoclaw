package discord

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/sipeed/picoclaw/pkg/logger"
)

type cloudreveBatchFile struct {
	LocalPath       string
	Name            string
	Size            int64
	SourceChannelID string
	SourceMessageID string
	AttachmentIndex int
	SaveTextAsMD    bool
}

type activeCRBatchRef struct {
	Token     string
	ChannelID string
	MessageID string
	ExpiresAt time.Time
}

var (
	activeCRBatchMu sync.Mutex
	activeCRBatches = map[string]activeCRBatchRef{}
)

func crBatchSessionKey(channelID, userID string) string {
	return channelID + ":" + userID
}

func getActiveCRBatch(key string) (activeCRBatchRef, bool) {
	activeCRBatchMu.Lock()
	defer activeCRBatchMu.Unlock()
	ref, ok := activeCRBatches[key]
	if !ok {
		return activeCRBatchRef{}, false
	}
	if time.Now().After(ref.ExpiresAt) {
		delete(activeCRBatches, key)
		return activeCRBatchRef{}, false
	}
	return ref, true
}

func setActiveCRBatch(key string, ref activeCRBatchRef) {
	activeCRBatchMu.Lock()
	defer activeCRBatchMu.Unlock()
	activeCRBatches[key] = ref
}

func clearActiveCRBatchByToken(token string) {
	activeCRBatchMu.Lock()
	defer activeCRBatchMu.Unlock()
	for k, v := range activeCRBatches {
		if v.Token == token {
			delete(activeCRBatches, k)
		}
	}
}

func uiAnyInt64(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case int32:
		return int64(v)
	case uint64:
		return int64(v)
	case uint:
		return int64(v)
	case float64:
		return int64(v)
	case float32:
		return int64(v)
	default:
		return 0
	}
}

func cloudreveBatchFilesFromMaps(raw any) []cloudreveBatchFile {
	slice, ok := raw.([]any)
	if !ok {
		typed, ok2 := raw.([]map[string]any)
		if !ok2 {
			return nil
		}
		out := make([]cloudreveBatchFile, 0, len(typed))
		for _, m := range typed {
			out = append(out, cloudreveBatchFile{
				LocalPath:       uiStr(m, "local_path"),
				Name:            uiStr(m, "name"),
				Size:            uiAnyInt64(m, "size"),
				SourceChannelID: uiStr(m, "source_channel_id"),
				SourceMessageID: uiStr(m, "source_message_id"),
				AttachmentIndex: int(uiAnyInt64(m, "attachment_index")),
				SaveTextAsMD:    uiBool(m, "save_text_as_md"),
			})
		}
		return out
	}
	out := make([]cloudreveBatchFile, 0, len(slice))
	for _, r := range slice {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, cloudreveBatchFile{
			LocalPath:       uiStr(m, "local_path"),
			Name:            uiStr(m, "name"),
			Size:            uiAnyInt64(m, "size"),
			SourceChannelID: uiStr(m, "source_channel_id"),
			SourceMessageID: uiStr(m, "source_message_id"),
			AttachmentIndex: int(uiAnyInt64(m, "attachment_index")),
			SaveTextAsMD:    uiBool(m, "save_text_as_md"),
		})
	}
	return out
}

func cloudreveBatchFilesToMaps(files []cloudreveBatchFile) []map[string]any {
	out := make([]map[string]any, 0, len(files))
	for _, f := range files {
		out = append(out, map[string]any{
			"local_path":        f.LocalPath,
			"name":              f.Name,
			"size":              f.Size,
			"source_channel_id": f.SourceChannelID,
			"source_message_id": f.SourceMessageID,
			"attachment_index":  f.AttachmentIndex,
			"save_text_as_md":   f.SaveTextAsMD,
		})
	}
	return out
}

func cloudreveDraftFiles(entry *uiDraftEntry) []cloudreveBatchFile {
	if entry == nil {
		return nil
	}
	if files := cloudreveBatchFilesFromMaps(entry.Data["files"]); len(files) > 0 {
		return files
	}
	// Backward compatibility for single-file drafts created before batch support.
	if name := uiStr(entry.Data, "name"); name != "" {
		return []cloudreveBatchFile{{
			LocalPath:       uiStr(entry.Data, "local_path"),
			Name:            name,
			Size:            uiAnyInt64(entry.Data, "size"),
			SourceChannelID: uiStr(entry.Data, "source_channel_id"),
			SourceMessageID: uiStr(entry.Data, "source_message_id"),
			AttachmentIndex: int(uiAnyInt64(entry.Data, "attachment_index")),
			SaveTextAsMD:    uiBool(entry.Data, "save_text_as_md"),
		}}
	}
	return nil
}

func totalBatchSize(files []cloudreveBatchFile) int64 {
	var total int64
	for _, f := range files {
		total += f.Size
	}
	return total
}

func formatBatchFileListLines(files []cloudreveBatchFile, maxShow int) string {
	if maxShow <= 0 {
		maxShow = 12
	}
	var b strings.Builder
	limit := len(files)
	if limit > maxShow {
		limit = maxShow
	}
	for i := 0; i < limit; i++ {
		f := files[i]
		fmt.Fprintf(&b, "%d. `%s` (%s)\n", i+1, uiOneLine(f.Name, 75), formatBytesHuman(f.Size))
	}
	if len(files) > maxShow {
		fmt.Fprintf(&b, "_... và %d tệp khác trong cùng phiên_\n", len(files)-maxShow)
	}
	return strings.TrimRight(b.String(), "\n")
}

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
	staged := make([]cloudreveBatchFile, 0, len(atts))
	var skipped []string
	for idx, att := range atts {
		if int64(att.Size) > cloudreveStageMaxSize {
			skipped = append(skipped, fmt.Sprintf("`%s` (%s > 50 MB)", uiOneLine(att.Filename, 60), formatBytesHuman(int64(att.Size))))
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

		staged = append(staged, cloudreveBatchFile{
			LocalPath:       tmpPath,
			Name:            att.Filename,
			Size:            int64(att.Size),
			SourceChannelID: sourceMsg.ChannelID,
			SourceMessageID: sourceMsg.ID,
			AttachmentIndex: idx,
		})
	}
	if len(skipped) > 0 {
		_, _ = c.session.ChannelMessageSendEmbed(m.ChannelID, uiErrorEmbed(
			"Một số tệp vượt giới hạn 50 MB qua Discord",
			strings.Join(skipped, "\n")+fmt.Sprintf("\n\nHãy tải trực tiếp qua Tailscale HTTPS: %s", cloudreveTailscaleURL),
		))
	}
	if len(staged) == 0 {
		return
	}

	userID := ""
	if m.Author != nil {
		userID = m.Author.ID
	}
	c.upsertCloudreveBatchConfirmCard(m, userID, staged, defaultDir, connected, loginURL)
}

func (c *DiscordChannel) upsertCloudreveBatchConfirmCard(m *discordgo.MessageCreate, userID string, newFiles []cloudreveBatchFile, defaultDir string, connected bool, loginURL string) {
	sessionKey := crBatchSessionKey(m.ChannelID, userID)
	store := c.ensureUIStore()

	// Merge into an active unconfirmed batch in the same channel for the same user (handles mobile Discord splitting >10 photos across messages).
	if userID != "" {
		if ref, ok := getActiveCRBatch(sessionKey); ok {
			if existing, dok := store.getDraft(ref.Token); dok {
				merged := append(cloudreveDraftFiles(&existing), newFiles...)
				dst := uiStr(existing.Data, "dst")
				if strings.TrimSpace(dst) == "" {
					dst = defaultDir
				}
				existing.Data["files"] = cloudreveBatchFilesToMaps(merged)
				existing.Data["name"] = merged[0].Name
				existing.Data["size"] = totalBatchSize(merged)
				existing.Data["local_path"] = merged[0].LocalPath
				existing.Data["dst"] = dst
				existing.Data["connected"] = connected
				existing.Data["login_url"] = loginURL
				store.putDraftWithToken(ref.Token, "cr-upload", existing.Data)

				embed, rows := buildCloudreveUploadBatchConfirmCard(ref.Token, merged, dst, connected, loginURL)
				if ref.MessageID != "" {
					if _, err := c.session.ChannelMessageEditComplex(&discordgo.MessageEdit{
						Channel:    ref.ChannelID,
						ID:         ref.MessageID,
						Embeds:     &[]*discordgo.MessageEmbed{embed},
						Components: &rows,
					}); err == nil {
						ref.ExpiresAt = time.Now().Add(cloudreveStageTTL)
						setActiveCRBatch(sessionKey, ref)
						return
					}
				}
				sent, err := c.session.ChannelMessageSendComplex(m.ChannelID, &discordgo.MessageSend{
					Embeds:     []*discordgo.MessageEmbed{embed},
					Components: rows,
					Reference:  m.Reference(),
				})
				if err != nil {
					logger.WarnCF("discord", "Failed sending merged cloudreve confirm card", map[string]any{"error": err.Error()})
					return
				}
				setActiveCRBatch(sessionKey, activeCRBatchRef{
					Token:     ref.Token,
					ChannelID: sent.ChannelID,
					MessageID: sent.ID,
					ExpiresAt: time.Now().Add(cloudreveStageTTL),
				})
				return
			}
		}
	}

	tok := store.putDraft("cr-upload", map[string]any{
		"files":             cloudreveBatchFilesToMaps(newFiles),
		"local_path":        newFiles[0].LocalPath,
		"name":              newFiles[0].Name,
		"size":              totalBatchSize(newFiles),
		"dst":               defaultDir,
		"connected":         connected,
		"login_url":         loginURL,
		"source_channel_id": newFiles[0].SourceChannelID,
		"source_message_id": newFiles[0].SourceMessageID,
		"attachment_index":  newFiles[0].AttachmentIndex,
	})
	embed, rows := buildCloudreveUploadBatchConfirmCard(tok, newFiles, defaultDir, connected, loginURL)
	sent, err := c.session.ChannelMessageSendComplex(m.ChannelID, &discordgo.MessageSend{
		Embeds:     []*discordgo.MessageEmbed{embed},
		Components: rows,
		Reference:  m.Reference(),
	})
	if err != nil {
		logger.WarnCF("discord", "Failed sending cloudreve confirm card", map[string]any{"error": err.Error()})
		return
	}
	if userID != "" {
		setActiveCRBatch(sessionKey, activeCRBatchRef{
			Token:     tok,
			ChannelID: sent.ChannelID,
			MessageID: sent.ID,
			ExpiresAt: time.Now().Add(cloudreveStageTTL),
		})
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
	userID := ""
	if m.Author != nil {
		userID = m.Author.ID
	}
	c.upsertCloudreveBatchConfirmCard(m, userID, []cloudreveBatchFile{{
		LocalPath:       tmpPath,
		Name:            fileName,
		Size:            int64(len(md)),
		SourceChannelID: refMsg.ChannelID,
		SourceMessageID: refMsg.ID,
		SaveTextAsMD:    true,
	}}, defaultDir, connected, loginURL)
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

// refetchBatchFileFromDiscord re-downloads a missing staged file directly from Discord's API
// using the stored source message coordinates so clicks keep working even after service restarts.
func (c *DiscordChannel) refetchBatchFileFromDiscord(bf cloudreveBatchFile) (string, error) {
	if c.session == nil {
		return "", fmt.Errorf("không thể tải lại từ Discord")
	}
	if bf.SourceChannelID == "" || bf.SourceMessageID == "" {
		return "", fmt.Errorf("không có thông tin tin nhắn gốc trên Discord")
	}
	msg, err := c.session.ChannelMessage(bf.SourceChannelID, bf.SourceMessageID)
	if err != nil {
		return "", fmt.Errorf("đọc lại tin nhắn Discord thất bại: %w", err)
	}
	stageDir := cloudreveStageDir()
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		return "", err
	}
	if bf.SaveTextAsMD {
		md := formatQuotedDiscordMessageMarkdown(msg)
		tmpFile, err := os.CreateTemp(stageDir, "cr-msg-*-"+sanitizeStagingFilename(bf.Name))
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
	if bf.AttachmentIndex < 0 || bf.AttachmentIndex >= len(msg.Attachments) {
		return "", fmt.Errorf("tin nhắn gốc không còn tệp đính kèm thứ %d", bf.AttachmentIndex)
	}
	att := msg.Attachments[bf.AttachmentIndex]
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
	return buildCloudreveUploadBatchConfirmCard(token, []cloudreveBatchFile{{Name: filename, Size: size}}, selectedDir, connected, loginURL)
}

func buildCloudreveUploadBatchConfirmCard(token string, files []cloudreveBatchFile, selectedDir string, connected bool, loginURL string) (*discordgo.MessageEmbed, []discordgo.MessageComponent) {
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
	count := len(files)
	total := totalBatchSize(files)

	saveLabel := "Lưu vào Cloudreve"
	if count > 1 {
		saveLabel = fmt.Sprintf("Lưu tất cả (%d tệp)", count)
		if selectedDir == "/" {
			saveLabel = fmt.Sprintf("Lưu tất cả %d tệp (/)", count)
		}
	} else if selectedDir == "/" {
		saveLabel = "Lưu ngay (/)"
	}

	var listSection string
	if count == 1 {
		listSection = fmt.Sprintf("• **Tệp:** `%s` (%s)", uiOneLine(files[0].Name, 90), formatBytesHuman(files[0].Size))
	} else {
		listSection = fmt.Sprintf("• **Phiên gồm:** **%d tệp** (%s)\n%s", count, formatBytesHuman(total), formatBatchFileListLines(files, 12))
	}

	if !connected {
		title := "🔐 Cần đăng nhập Cloudreve trước khi lưu"
		if count > 1 {
			title = fmt.Sprintf("🔐 Cần đăng nhập Cloudreve (%d tệp đang chờ)", count)
		}
		embed := uiEmbed(
			title,
			fmt.Sprintf(
				"%s\n• **Đích lưu chung:** `%s`\n\nBấm **Đăng nhập Cloudreve** bên dưới để mở trang đăng nhập (tự quay lại Discord, không cần dán token). Xong rồi quay lại bấm **%s**.",
				listSection, selectedDir, saveLabel,
			),
			uiColorWarn,
			nil,
			"Các tệp tạm được giữ chung 1 phiên trong 15 phút",
		)
		rows := []discordgo.MessageComponent{
			uiSelectMenuRow("ui:cr:up_pick:"+token, "Đổi thư mục lưu chung...", opts),
			uiActionRow(
				uiLinkButton("Đăng nhập Cloudreve", loginURL),
				uiButton("ui:cr:up_save:"+token, saveLabel, discordgo.SuccessButton),
				uiButton("ui:modal:cr-up-custom:"+token, "Thư mục khác", discordgo.SecondaryButton),
				uiButton("ui:cr:up_cancel:"+token, "Bỏ qua tất cả", discordgo.DangerButton),
			),
		}
		return embed, rows
	}

	title := "☁️ Lưu tệp vào Cloudreve"
	if count > 1 {
		title = fmt.Sprintf("☁️ Phiên tải lên Cloudreve (%d tệp)", count)
	}
	embed := uiEmbed(
		title,
		fmt.Sprintf(
			"%s\n• **Thư mục đích chung:** `%s`\n\nBấm **%s** để lưu cùng lúc tất cả tệp trong phiên, hoặc chọn thư mục khác từ menu bên dưới.",
			listSection, selectedDir, saveLabel,
		),
		uiColorSky,
		nil,
		"Gửi thêm tệp cùng lúc sẽ gộp vào phiên này · Tự xóa tạm sau 15 phút",
	)
	btnRow := []discordgo.MessageComponent{
		uiButton("ui:cr:up_save:"+token, saveLabel, discordgo.SuccessButton),
	}
	if selectedDir != "/" {
		btnRow = append(btnRow, uiButton("ui:cr:up_save_root:"+token, "Lưu ở root (/)", discordgo.PrimaryButton))
	}
	cancelLabel := "Bỏ qua"
	if count > 1 {
		cancelLabel = "Bỏ qua tất cả"
	}
	btnRow = append(btnRow,
		uiButton("ui:modal:cr-up-custom:"+token, "Thư mục khác", discordgo.SecondaryButton),
		uiButton("ui:cr:up_cancel:"+token, cancelLabel, discordgo.DangerButton),
	)
	rows := []discordgo.MessageComponent{
		uiSelectMenuRow("ui:cr:up_pick:"+token, "Chọn thư mục lưu chung...", opts),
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
	files := cloudreveDraftFiles(&entry)
	c.ensureUIStore().putDraftWithToken(token, "cr-upload", entry.Data)
	deferred := c.deferComponentUpdate(s, ic)
	embed, rows := buildCloudreveUploadBatchConfirmCard(token, files, dir, connected, loginURL)
	c.sendInteractionCard(s, ic, embed, false, deferred, rows...)
}

func (c *DiscordChannel) confirmCloudreveUploadDraft(s *discordgo.Session, ic *discordgo.InteractionCreate, token, overrideDir string) {
	entry, ok := c.ensureUIStore().getDraft(token)
	if !ok {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Phiên tải lên đã hết hạn", "File tạm đã được dọn sau 15 phút. Hãy gửi lại tệp."), true, false)
		return
	}
	deferred := c.deferComponentUpdate(s, ic)
	files := cloudreveDraftFiles(&entry)
	if len(files) == 0 {
		clearActiveCRBatchByToken(token)
		c.sendInteractionCard(s, ic, uiErrorEmbed("Phiên trống", "Không có tệp nào để lưu."), false, deferred)
		return
	}
	dst := uiStr(entry.Data, "dst")
	if strings.TrimSpace(overrideDir) != "" {
		dst = strings.TrimSpace(overrideDir)
	}
	if strings.TrimSpace(dst) == "" {
		dst = "/"
	}

	var succeeded []cloudreveBatchFile
	var failed []cloudreveBatchFile
	var failedMsgs []string
	var webURL, tsURL string

	for i, bf := range files {
		localPath := bf.LocalPath
		if localPath == "" {
			if refetched, rerr := c.refetchBatchFileFromDiscord(bf); rerr == nil {
				localPath = refetched
			}
		} else if _, serr := os.Stat(localPath); os.IsNotExist(serr) {
			if refetched, rerr := c.refetchBatchFileFromDiscord(bf); rerr == nil {
				localPath = refetched
			}
		}

		out, err := callUIAPI("cr_upload_local", map[string]any{
			"local_path": localPath,
			"dst":        dst,
			"name":       bf.Name,
		})
		if err != nil {
			if isCloudreveAuthError(err) {
				remaining := files[i:]
				loginURL := uiStr(entry.Data, "login_url")
				if st, serr := callUIAPI("cr_status", nil); serr == nil {
					loginURL = cloudreveLoginURLFromStatus(st)
				}
				entry.Data["files"] = cloudreveBatchFilesToMaps(remaining)
				entry.Data["dst"] = dst
				entry.Data["connected"] = false
				entry.Data["login_url"] = loginURL
				c.ensureUIStore().putDraftWithToken(token, "cr-upload", entry.Data)
				embed, rows := buildCloudreveUploadBatchConfirmCard(token, remaining, dst, false, loginURL)
				c.sendInteractionCard(s, ic, embed, false, deferred, rows...)
				return
			}
			_ = os.Remove(localPath)
			failed = append(failed, bf)
			failedMsgs = append(failedMsgs, fmt.Sprintf("• `%s`: %s", uiOneLine(bf.Name, 60), uiOneLine(err.Error(), 90)))
			continue
		}
		_ = os.Remove(localPath)
		succeeded = append(succeeded, bf)
		if webURL == "" {
			webURL = uiStr(out, "web_url")
		}
		if tsURL == "" {
			tsURL = uiStr(out, "tailscale_url")
		}
	}

	clearActiveCRBatchByToken(token)
	if webURL == "" {
		webURL = cloudreveWebURL
	}
	if tsURL == "" {
		tsURL = cloudreveTailscaleURL
	}

	if len(succeeded) == 0 {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Tải lên Cloudreve thất bại", strings.Join(failedMsgs, "\n")), false, deferred)
		return
	}

	dirTok := c.ensureUIStore().putDraft("cr-dir", map[string]any{"path": dst})
	if len(succeeded) == 1 && len(failed) == 0 {
		fileName := succeeded[0].Name
		fullPath := dst + "/" + fileName
		if dst == "/" {
			fullPath = "/" + fileName
		}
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
		return
	}

	desc := fmt.Sprintf(
		"• **Thư mục đích:** `%s`\n• **Thành công:** **%d/%d tệp** (%s)\n%s\n• Các file tạm đã được dọn sạch.",
		dst, len(succeeded), len(files), formatBytesHuman(totalBatchSize(succeeded)), formatBatchFileListLines(succeeded, 12),
	)
	if len(failed) > 0 {
		desc += fmt.Sprintf("\n\n**Thất bại (%d tệp):**\n%s", len(failed), strings.Join(failedMsgs, "\n"))
		c.sendInteractionCard(s, ic, uiEmbed(
			fmt.Sprintf("⚠️ Đã lưu %d/%d tệp vào Cloudreve", len(succeeded), len(files)),
			desc,
			uiColorWarn,
			nil,
			"Mở thư mục để kiểm tra các tệp đã lưu",
		), false, deferred,
			uiActionRow(
				uiButton("ui:cr:list:"+dirTok, "Mở thư mục", discordgo.PrimaryButton),
				uiLinkButton("Mở Web", webURL),
				uiLinkButton("Mở Tailscale", tsURL),
			),
		)
		return
	}
	c.sendInteractionCard(s, ic, uiSuccessEmbed(
		fmt.Sprintf("Đã lưu %d/%d tệp vào Cloudreve", len(succeeded), len(files)),
		desc,
		"Tất cả tệp đã được lưu trong cùng một phiên",
	), false, deferred,
		uiActionRow(
			uiButton("ui:cr:list:"+dirTok, "Mở thư mục", discordgo.PrimaryButton),
			uiLinkButton("Mở Web", webURL),
			uiLinkButton("Mở Tailscale", tsURL),
		),
	)
}

func (c *DiscordChannel) cancelCloudreveUploadDraft(s *discordgo.Session, ic *discordgo.InteractionCreate, token string) {
	if entry, ok := c.ensureUIStore().getDraft(token); ok {
		for _, bf := range cloudreveDraftFiles(&entry) {
			if bf.LocalPath != "" {
				_ = os.Remove(bf.LocalPath)
			}
		}
	}
	clearActiveCRBatchByToken(token)
	deferred := c.deferComponentUpdate(s, ic)
	c.sendInteractionCard(s, ic, uiEmbed("⏭️ Đã bỏ qua phiên tải lên", "Toàn bộ tệp tạm trong phiên đã được xóa khỏi máy chủ, không lưu vào Cloudreve.", 0x64748B, nil, "Hoàn tất"), false, deferred)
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
