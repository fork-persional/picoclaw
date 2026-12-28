package uibridge

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	UIAPIPath       = "/internal/ui/action"
	fxzEncHeader    = "X-FXZ-Encrypted"
	fxzEncValue     = "aes-256-gcm-v1"
	fxzEncMediaType = "application/vnd.fxz-enc+json"

	CloudreveWebURL       = "https://cloudreve.stephen.id.vn"
	CloudreveTailscaleURL = "https://homeserver310306.tail0c1b53.ts.net"
	CloudrevePortalURL    = "http://100.123.94.61:8091/link/cloudreve"
	MemoStackWebURL       = "https://notestephen.vercel.app"
	WaveLinkWebURL        = "https://wavelink-audio-app.zhost.education/home"
	NodePilotWebURL       = "https://nodepilot.stephen.id.vn"
)

type ipcEnvelope struct {
	Version int    `json:"v"`
	TS      int64  `json:"ts"`
	Nonce   string `json:"n"`
	Cipher  string `json:"ct"`
}

// Card is a channel-agnostic interactive card model rendered natively by Slack Block Kit and Feishu Card 2.0.
type Card struct {
	Title   string
	Color   string // "blue" | "green" | "orange" | "red" | "indigo"
	Body    string
	Fields  [][2]string
	Footer  string
	Buttons []CardButton
}

type CardButton struct {
	Label    string
	ActionID string
	Value    string
	Style    string // "primary" | "danger" | ""
	URL      string // optional external link button
}

func baseAndToken() (string, string) {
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

func loadIPCKey() ([]byte, bool) {
	path := strings.TrimSpace(os.Getenv("FXZ_IPC_KEY_FILE"))
	if path == "" {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, false
	}
	if decoded, err := hex.DecodeString(trimmed); err == nil && len(decoded) == 32 {
		return decoded, true
	}
	sum := sha256.Sum256([]byte(trimmed))
	return sum[:], true
}

func sealIPC(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ts := time.Now().Unix()
	aad := []byte(fmt.Sprintf("fxz-ipc-v1:%d", ts))
	ct := gcm.Seal(nil, nonce, plaintext, aad)
	return json.Marshal(ipcEnvelope{
		Version: 1,
		TS:      ts,
		Nonce:   base64.StdEncoding.EncodeToString(nonce),
		Cipher:  base64.StdEncoding.EncodeToString(ct),
	})
}

func openIPC(key, raw []byte) ([]byte, error) {
	var env ipcEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	if env.Version != 1 {
		return nil, fmt.Errorf("unsupported ipc envelope version %d", env.Version)
	}
	if math.Abs(float64(time.Now().Unix()-env.TS)) > 90 {
		return nil, errors.New("ipc envelope expired")
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, err
	}
	ct, err := base64.StdEncoding.DecodeString(env.Cipher)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, errors.New("invalid nonce size")
	}
	aad := []byte(fmt.Sprintf("fxz-ipc-v1:%d", env.TS))
	return gcm.Open(nil, nonce, ct, aad)
}

// CallUIAction calls webhook-bridge /internal/ui/action using encrypted AES-256-GCM IPC.
func CallUIAction(ctx context.Context, action string, params map[string]any) (map[string]any, error) {
	base, tok := baseAndToken()
	if tok == "" {
		return nil, errors.New("chưa cấu hình VAULT_INTERNAL_TOKEN")
	}
	payload := map[string]any{"action": action}
	for k, v := range params {
		payload[k] = v
	}
	b, _ := json.Marshal(payload)
	contentType := "application/json"
	ipcKey, useEnc := loadIPCKey()
	if useEnc {
		sealed, err := sealIPC(ipcKey, b)
		if err != nil {
			return nil, fmt.Errorf("encrypt ipc: %w", err)
		}
		b = sealed
		contentType = fxzEncMediaType
	}
	callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, base+UIAPIPath, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-FXZ-Internal-Token", tok)
	if useEnc {
		req.Header.Set(fxzEncHeader, fxzEncValue)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if useEnc && strings.EqualFold(strings.TrimSpace(resp.Header.Get(fxzEncHeader)), fxzEncValue) {
		plain, decErr := openIPC(ipcKey, raw)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt ipc response: %w", decErr)
		}
		raw = plain
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode >= 300 {
		if msg, ok := out["error"].(string); ok && msg != "" {
			return out, errors.New(msg)
		}
		return out, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// HandleShortcut parses slash-style commands ("/fxz", "/cr-status", "/cr-ls /01-Tai-Lieu", etc.)
// and returns a channel-agnostic Card (0 LLM token). Returns handled=false for natural-language chat.
func HandleShortcut(ctx context.Context, rawText string) (Card, bool) {
	trimmed := strings.TrimSpace(rawText)
	if !strings.HasPrefix(trimmed, "/") {
		return Card{}, false
	}
	fields := strings.Fields(trimmed)
	cmd := strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	arg := ""
	if len(fields) > 1 {
		arg = strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
	}
	return ExecuteAction(ctx, cmd, arg), isKnownShortcut(cmd)
}

func isKnownShortcut(cmd string) bool {
	switch cmd {
	case "fxz", "hub", "help",
		"check-server", "ram", "services", "docker", "tunnels", "quota",
		"yt-list", "yt-sync", "wl-stats", "wl-list",
		"memo-list", "memo-search",
		"cr-status", "cr-ls", "cr-search", "cr-mkdir", "cr-shares", "cr-connect",
		"jira", "lark":
		return true
	default:
		return false
	}
}

// ExecuteAction runs a 0-token FXZ ecosystem action and formats the result as a clean Card.
func ExecuteAction(ctx context.Context, action, arg string) Card {
	switch action {
	case "fxz", "hub", "help":
		return Card{
			Title: "🎛️ Bảng điều khiển FXZ Harness",
			Color: "indigo",
			Body:  "Chọn nhanh nhóm tính năng dùng 0 token AI (đồng bộ trên Discord, Slack và Lark):",
			Buttons: []CardButton{
				{Label: "Máy chủ & RAM", ActionID: "fxz_act", Value: "check-server", Style: "primary"},
				{Label: "Cloudreve", ActionID: "fxz_act", Value: "cr-status"},
				{Label: "MemoStack", ActionID: "fxz_act", Value: "memo-list"},
				{Label: "WaveLink", ActionID: "fxz_act", Value: "wl-stats"},
				{Label: "Hạn mức AI", ActionID: "fxz_act", Value: "quota"},
				{Label: "Jira", ActionID: "fxz_act", Value: "jira"},
				{Label: "Lịch học", ActionID: "fxz_act", Value: "lark"},
			},
			Footer: "Mọi nút thao tác chạy trực tiếp qua webhook-bridge (0 token)",
		}
	case "check-server", "ram", "services", "docker":
		scope := "all"
		if action != "check-server" {
			scope = action
		}
		out, err := CallUIAction(ctx, "server_vitals", map[string]any{"scope": scope})
		if err != nil {
			return errCard("Không đọc được thông số máy chủ", err)
		}
		v, _ := out["vitals"].(map[string]any)
		if v == nil {
			v = out
		}
		cpu := asFloat(v["cpu_used_pct"])
		ramUsed := int(asFloat(v["ram_used_mib"]))
		ramTotal := int(asFloat(v["ram_total_mib"]))
		diskPct := asFloat(v["disk_used_pct"])
		var bodyLines []string
		if svcs, ok := v["systemd_services"].(map[string]any); ok && len(svcs) > 0 {
			for k, st := range svcs {
				icon := "🟢"
				if fmt.Sprint(st) != "active" {
					icon = "🔴"
				}
				bodyLines = append(bodyLines, fmt.Sprintf("%s %s: %v", icon, k, st))
			}
		}
		return Card{
			Title: "🖥️ Tình trạng Home Server",
			Color: "blue",
			Fields: [][2]string{
				{"CPU", fmt.Sprintf("%.1f%%", cpu)},
				{"RAM", fmt.Sprintf("%d / %d MiB", ramUsed, ramTotal)},
				{"Disk /", fmt.Sprintf("%.1f%%", diskPct)},
			},
			Body:   strings.Join(bodyLines, "\n"),
			Footer: "Cập nhật: " + asStr(out["checked_at"]),
			Buttons: []CardButton{
				{Label: "Làm mới", ActionID: "fxz_act", Value: "check-server", Style: "primary"},
				{Label: "Đường dẫn", ActionID: "fxz_act", Value: "tunnels"},
				{Label: "Mở NodePilot", URL: NodePilotWebURL},
			},
		}
	case "tunnels":
		out, err := CallUIAction(ctx, "tunnels", nil)
		if err != nil {
			return errCard("Không đọc được danh sách đường dẫn", err)
		}
		var lines []string
		if tm, ok := out["tunnels"].(map[string]any); ok {
			for k, u := range tm {
				lines = append(lines, fmt.Sprintf("• %s: %v", k, u))
			}
		}
		return Card{
			Title: "🔗 Đường dẫn truy cập hệ sinh thái",
			Color: "blue",
			Body:  strings.Join(lines, "\n"),
			Buttons: []CardButton{
				{Label: "Mở Cloudreve", URL: CloudreveWebURL},
				{Label: "Tailscale Cloudreve", URL: CloudreveTailscaleURL},
				{Label: "Mở WaveLink", URL: WaveLinkWebURL},
				{Label: "Mở MemoStack", URL: MemoStackWebURL},
			},
		}
	case "quota":
		out, err := CallUIAction(ctx, "router_quota", nil)
		if err != nil {
			return errCard("Không đọc được hạn mức 9Router", err)
		}
		raw, _ := json.MarshalIndent(out, "", "  ")
		text := string(raw)
		if summary := asStr(out["summary"]); summary != "" {
			text = summary
		} else if len([]rune(text)) > 1200 {
			text = string([]rune(text)[:1200]) + "…"
		}
		return Card{
			Title:   "⚡ Hạn mức AI 9Router",
			Color:   "indigo",
			Body:    text,
			Buttons: []CardButton{{Label: "Làm mới", ActionID: "fxz_act", Value: "quota", Style: "primary"}},
		}
	case "cr-connect":
		return Card{
			Title: "🔐 Kết nối Cloudreve an toàn",
			Color: "orange",
			Body:  "Không dán token trực tiếp vào khung chat. Mở cổng liên kết riêng qua Tailscale để xác thực và lưu mã hóa vào Vault.",
			Buttons: []CardButton{
				{Label: "Mở cổng liên kết (Tailscale)", URL: CloudrevePortalURL, Style: "primary"},
				{Label: "Mở Cloudreve Web", URL: CloudreveWebURL},
			},
			Footer: "Hoặc dùng biểu mẫu ẩn /cr-connect trên Discord",
		}
	case "cr-status":
		out, err := CallUIAction(ctx, "cr_status", nil)
		if err != nil {
			return errCard("Không kết nối được Cloudreve", err)
		}
		state := "🔴 Không phản hồi"
		if asBool(out["reachable"]) {
			state = "🟢 Đang hoạt động (v" + asStr(out["version"]) + ")"
		}
		auth := "⚠️ Chưa liên kết API"
		if asBool(out["connected"]) {
			if acc, ok := out["account"].(map[string]any); ok {
				auth = "✅ " + asStr(acc["email"])
			} else {
				auth = "✅ Đã kết nối"
			}
		}
		capText := "Chưa có dữ liệu dung lượng"
		if cm, ok := out["capacity"].(map[string]any); ok {
			used := int64(asFloat(cm["used"]))
			total := int64(asFloat(cm["total"]))
			if total > 0 {
				capText = fmt.Sprintf("%s / %s (%.1f%%)", humanBytes(used), humanBytes(total), float64(used)*100/float64(total))
			}
		}
		return Card{
			Title: "☁️ Kho tài liệu Cloudreve",
			Color: "blue",
			Fields: [][2]string{
				{"Dịch vụ", state},
				{"Tài khoản", auth},
				{"Dung lượng", capText},
			},
			Body: "Vai trò: tài liệu, file, folder công việc và dự án (ảnh và video cá nhân giữ ở MediaVault).",
			Buttons: []CardButton{
				{Label: "Thư mục gốc", ActionID: "fxz_act", Value: "cr-ls", Style: "primary"},
				{Label: "Link chia sẻ", ActionID: "fxz_act", Value: "cr-shares"},
				{Label: "Mở Web", URL: CloudreveWebURL},
				{Label: "Tailscale (>100MB)", URL: CloudreveTailscaleURL},
			},
		}
	case "cr-ls":
		dir := arg
		if dir == "" {
			dir = "/"
		}
		out, err := CallUIAction(ctx, "cr_list", map[string]any{"path": dir, "limit": 20})
		if err != nil {
			return errCard("Không mở được thư mục Cloudreve", err)
		}
		var lines []string
		for _, raw := range asSlice(out["items"]) {
			m, _ := raw.(map[string]any)
			icon := "📄"
			if asStr(m["type"]) == "folder" {
				icon = "📁"
			}
			if asBool(m["sensitive"]) {
				icon = "🔒"
			}
			lines = append(lines, fmt.Sprintf("%s %s (%s)", icon, asStr(m["name"]), humanBytes(int64(asFloat(m["size"])))))
		}
		body := strings.Join(lines, "\n")
		if body == "" {
			body = "Thư mục này đang trống."
		}
		return Card{
			Title:  "📁 Cloudreve · " + dir,
			Color:  "blue",
			Body:   body,
			Footer: fmt.Sprintf("%d mục", len(lines)),
			Buttons: []CardButton{
				{Label: "Dung lượng", ActionID: "fxz_act", Value: "cr-status"},
				{Label: "Mở Web", URL: CloudreveWebURL},
				{Label: "Tailscale", URL: CloudreveTailscaleURL},
			},
		}
	case "cr-search":
		if arg == "" {
			return Card{Title: "🔍 Tìm tệp Cloudreve", Color: "blue", Body: "Nhập theo cú pháp: /cr-search từ khóa"}
		}
		out, err := CallUIAction(ctx, "cr_search", map[string]any{"query": arg})
		if err != nil {
			return errCard("Tìm kiếm Cloudreve thất bại", err)
		}
		var lines []string
		for _, raw := range asSlice(out["items"]) {
			m, _ := raw.(map[string]any)
			lines = append(lines, "• "+asStr(m["path"]))
		}
		body := strings.Join(lines, "\n")
		if body == "" {
			body = "Không tìm thấy tệp phù hợp."
		}
		return Card{Title: "🔍 Kết quả Cloudreve: " + arg, Color: "blue", Body: body, Footer: fmt.Sprintf("%d kết quả", len(lines))}
	case "cr-mkdir":
		if arg == "" {
			return Card{Title: "📁 Tạo thư mục Cloudreve", Color: "blue", Body: "Nhập theo cú pháp: /cr-mkdir /01-Tai-Lieu/Ten-Thu-Muc"}
		}
		if _, err := CallUIAction(ctx, "cr_mkdir", map[string]any{"path": arg}); err != nil {
			return errCard("Tạo thư mục thất bại", err)
		}
		return Card{Title: "✅ Đã tạo thư mục", Color: "green", Body: "Thư mục mới đã sẵn sàng: " + arg}
	case "cr-shares":
		out, err := CallUIAction(ctx, "cr_shares", map[string]any{"limit": 15})
		if err != nil {
			return errCard("Không tải được danh sách chia sẻ", err)
		}
		var lines []string
		for _, raw := range asSlice(out["shares"]) {
			m, _ := raw.(map[string]any)
			lines = append(lines, fmt.Sprintf("• %s — %s", asStr(m["source_name"]), asStr(m["url"])))
		}
		body := strings.Join(lines, "\n")
		if body == "" {
			body = "Chưa có liên kết chia sẻ nào."
		}
		return Card{Title: "🔗 Liên kết chia sẻ Cloudreve", Color: "blue", Body: body}
	case "memo-list":
		out, err := CallUIAction(ctx, "memo_list", map[string]any{"limit": 12})
		if err != nil {
			return errCard("Không tải được ghi chú MemoStack", err)
		}
		var lines []string
		for _, raw := range asSlice(out["notes"]) {
			m, _ := raw.(map[string]any)
			lines = append(lines, "• "+asStr(m["title"]))
		}
		body := strings.Join(lines, "\n")
		if body == "" {
			body = "Chưa có ghi chú nào."
		}
		return Card{
			Title:   "📝 Ghi chú MemoStack gần đây",
			Color:   "blue",
			Body:    body,
			Buttons: []CardButton{{Label: "Làm mới", ActionID: "fxz_act", Value: "memo-list", Style: "primary"}, {Label: "Mở MemoStack", URL: MemoStackWebURL}},
		}
	case "memo-search":
		if arg == "" {
			return Card{Title: "🔍 Tìm ghi chú MemoStack", Color: "blue", Body: "Nhập theo cú pháp: /memo-search từ khóa"}
		}
		out, err := CallUIAction(ctx, "memo_search", map[string]any{"query": arg})
		if err != nil {
			return errCard("Tìm ghi chú thất bại", err)
		}
		var lines []string
		for _, raw := range asSlice(out["notes"]) {
			m, _ := raw.(map[string]any)
			lines = append(lines, "• "+asStr(m["title"]))
		}
		body := strings.Join(lines, "\n")
		if body == "" {
			body = "Không tìm thấy ghi chú phù hợp."
		}
		return Card{Title: "🔍 Ghi chú khớp: " + arg, Color: "blue", Body: body}
	case "wl-stats", "wl-list", "yt-list":
		out, err := CallUIAction(ctx, strings.ReplaceAll(action, "-", "_"), nil)
		if err != nil {
			return errCard("Không tải được dữ liệu WaveLink", err)
		}
		var lines []string
		switch action {
		case "wl-stats":
			raw, _ := json.MarshalIndent(out, "", "  ")
			lines = append(lines, string(raw))
		case "wl-list":
			for _, raw := range asSlice(out["audios"]) {
				m, _ := raw.(map[string]any)
				lines = append(lines, "• "+asStr(m["title"]))
			}
		case "yt-list":
			for _, raw := range asSlice(out["watched_playlists"]) {
				m, _ := raw.(map[string]any)
				lines = append(lines, "• "+asStr(m["title"]))
			}
		}
		body := strings.Join(lines, "\n")
		if len([]rune(body)) > 1500 {
			body = string([]rune(body)[:1500]) + "…"
		}
		if body == "" {
			body = "Chưa có dữ liệu."
		}
		return Card{
			Title: "🎵 WaveLink Audio",
			Color: "indigo",
			Body:  body,
			Buttons: []CardButton{
				{Label: "Đồng bộ ngay", ActionID: "fxz_act", Value: "yt-sync", Style: "primary"},
				{Label: "Mở WaveLink", URL: WaveLinkWebURL},
			},
		}
	case "yt-sync":
		out, err := CallUIAction(ctx, "yt_sync", nil)
		if err != nil {
			return errCard("Đồng bộ WaveLink lỗi", err)
		}
		return Card{
			Title: "✅ Đã chạy đồng bộ WaveLink",
			Color: "green",
			Fields: [][2]string{
				{"Nhập mới", fmt.Sprintf("%d", int(asFloat(out["imported_count"])))},
				{"Trùng", fmt.Sprintf("%d", int(asFloat(out["duplicate_count"])))},
				{"Lỗi", fmt.Sprintf("%d", int(asFloat(out["failed_count"])))},
			},
			Body:    asStr(out["summary"]),
			Buttons: []CardButton{{Label: "Mở WaveLink", URL: WaveLinkWebURL}},
		}
	case "jira":
		out, err := CallUIAction(ctx, "jira_issues", map[string]any{"filter": "active"})
		if err != nil {
			return errCard("Không tải được công việc Jira", err)
		}
		var lines []string
		for _, raw := range asSlice(out["issues"]) {
			m, _ := raw.(map[string]any)
			lines = append(lines, fmt.Sprintf("• [%s] %s", asStr(m["key"]), asStr(m["summary"])))
		}
		body := strings.Join(lines, "\n")
		if body == "" {
			body = "Không có công việc Jira nào đang mở."
		}
		return Card{Title: "📋 Công việc Jira", Color: "blue", Body: body}
	case "lark":
		out, err := CallUIAction(ctx, "lark_schedule", map[string]any{"days": 1})
		if err != nil {
			return errCard("Không tải được lịch học Lark", err)
		}
		var lines []string
		for _, raw := range asSlice(out["items"]) {
			m, _ := raw.(map[string]any)
			lines = append(lines, fmt.Sprintf("• %s %s", asStr(m["time"]), asStr(m["title"])))
		}
		body := strings.Join(lines, "\n")
		if body == "" {
			body = "Hôm nay không có lịch học nào."
		}
		return Card{Title: "📅 Lịch học hôm nay", Color: "blue", Body: body}
	default:
		return ExecuteAction(ctx, "fxz", "")
	}
}

func errCard(title string, err error) Card {
	return Card{
		Title: "❌ " + title,
		Color: "red",
		Body:  err.Error(),
		Buttons: []CardButton{
			{Label: "Bảng điều khiển", ActionID: "fxz_act", Value: "fxz"},
		},
	}
}

func asStr(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func asFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	default:
		return 0
	}
}

func asBool(v any) bool {
	b, _ := v.(bool)
	return b
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func humanBytes(b int64) string {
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
