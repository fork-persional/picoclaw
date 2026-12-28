package agent

import (
	"strings"
)

// WorkflowRoute describes a focused internal procedure matched from natural chat + channel context.
// Instead of dumping 50-75 tools or running 3-4 BM25 iterations, the router preloads ONLY the
// minimal exact toolset and injects a crisp directive so the LLM answers in 1-2 turns.
type WorkflowRoute struct {
	ID            string
	ToolPrefixes  []string
	MaxPromote    int
	SkipBM25      bool
	DirectiveHint string
}

// resolveWorkflowRoute classifies natural Vietnamese/English requests into fast internal workflows.
// Returns nil when no specialized workflow matches (caller falls back to normal BM25 discovery).
func resolveWorkflowRoute(channelName, userMessage string) *WorkflowRoute {
	lower := strings.ToLower(strings.TrimSpace(userMessage))
	ch := strings.ToLower(strings.TrimSpace(channelName))
	if lower == "" {
		return nil
	}

	// 1. WaveLink duplicate / last-sync follow-ups (fixes the 4-minute 26-iteration trace!).
	if ch == "#wavelink" || containsAnySubstr(lower, "wavelink", "youtube", "playlist", "đồng bộ", "sync") {
		if containsAnySubstr(lower, "trùng", "duplicate", "vừa rồi", "lượt trước", "mới thêm", "mới nhập", "lỗi gì", "chi tiết đồng bộ", "cái nào", "bài nào", "video nào", "last sync", "kết quả đồng bộ") {
			return &WorkflowRoute{
				ID:           "wavelink_last_sync",
				ToolPrefixes: []string{"yt_last_sync", "yt_list_watched"},
				MaxPromote:   2,
				SkipBM25:     true,
				DirectiveHint: "[Quy trình nội bộ: wavelink_last_sync] Hỏi về bài trùng/mới/lỗi của lượt đồng bộ WaveLink: " +
					"GỌI NGAY `yt_last_sync` (đọc tức thì <10ms từ SQLite). TUYỆT ĐỐI KHÔNG gọi `vps_exec`, KHÔNG đọc `.artifacts/mcp/`, KHÔNG truy vấn log hay chạy lại `yt_sync_now` chỉ để tra tên bài trùng.",
			}
		}
		if containsAnySubstr(lower, "đồng bộ ngay", "sync ngay", "quét playlist", "cập nhật playlist", "yt_sync") {
			return &WorkflowRoute{
				ID:            "wavelink_sync_now",
				ToolPrefixes:  []string{"yt_sync_now", "yt_last_sync", "yt_list_watched"},
				MaxPromote:    3,
				SkipBM25:      true,
				DirectiveHint: "[Quy trình nội bộ: wavelink_sync_now] Gọi `yt_sync_now` (dùng `scan_only=true` nếu chỉ hỏi số lượng) và trả lời trực tiếp bằng danh sách gọn `imported`/`duplicates`/`failed`.",
			}
		}
	}

	// 2. Cloudreve documents/projects workflow (distinct from MediaVault personal photos/videos and MemoStack note folders).
	if ch == "#kho-tai-lieu" ||
		containsAnySubstr(lower, "cloudreve", "kho tài liệu", "thư mục tài liệu", "upload file", "tải tệp", "link share", "chia sẻ file", "/cr-") ||
		(containsAnySubstr(lower, "tạo thư mục") && !containsAnySubstr(lower, "note", "ghi chú", "memostack") && !isMemoEditIntent(lower) && !isMemoFolderIntent(lower)) {
		return &WorkflowRoute{
			ID:           "cloudreve_docs",
			ToolPrefixes: []string{"cr_status", "cr_list_dir", "cr_search_files", "cr_create_folder", "cr_move_or_copy", "cr_create_share", "cr_list_shares", "cr_get_download_url", "discord_list_messages", "discord_get_message", "discord_fetch_attachment_to_cloudreve"},
			MaxPromote:   11,
			SkipBM25:     true,
			DirectiveHint: "[Quy trình nội bộ: cloudreve_docs] Cloudreve lưu tài liệu, file, folder công việc & dự án (ảnh/video cá nhân ở MediaVault). " +
				"Chặn tuyệt đối preview/share `/99-Rieng-Tu/`. Khi cần lấy lại tin nhắn/tệp cũ trên Discord để đọc hoặc lưu vào Cloudreve, gọi `discord_list_messages` / `discord_get_message` / `discord_fetch_attachment_to_cloudreve`.",
		}
	}

	// 2b. Quick Discord history / re-fetch workflow across any channel.
	if containsAnySubstr(lower, "tin nhắn trên", "tin nhắn cũ", "hồi nãy", "lấy lại", "đọc lại tin nhắn", "tệp tôi gửi", "file tôi gửi", "ảnh hồi nãy", "xem lịch sử kênh") {
		return &WorkflowRoute{
			ID:            "discord_history",
			ToolPrefixes:  []string{"discord_list_messages", "discord_get_message", "discord_fetch_attachment_to_cloudreve"},
			MaxPromote:    3,
			SkipBM25:      true,
			DirectiveHint: "[Quy trình nội bộ: discord_history] Gọi `discord_list_messages` hoặc `discord_get_message` để đọc lại tin nhắn/embed/tệp đính kèm trên Discord. Dùng `discord_fetch_attachment_to_cloudreve` để lưu tệp hoặc nội dung tin nhắn vào Cloudreve.",
		}
	}

	// 3. Quick MemoStack read-only lookup workflow (defer edit/folder requests to full memo_ promotion).
	if (ch == "#memostack" || containsAnySubstr(lower, "memostack", "ghi chú", "note này", "/memo-")) &&
		!isMemoEditIntent(lower) && !isMemoFolderIntent(lower) {
		if containsAnySubstr(lower, "tìm", "search", "xem", "liệt kê", "đọc", "có ghi chú") {
			return &WorkflowRoute{
				ID:            "memostack_read",
				ToolPrefixes:  []string{"memo_search_notes", "memo_list_notes", "memo_get_note", "memo_list_folders"},
				MaxPromote:    4,
				SkipBM25:      true,
				DirectiveHint: "[Quy trình nội bộ: memostack_read] Gọi thẳng `memo_search_notes` hoặc `memo_list_notes`; chỉ gọi `memo_get_note` khi cần nội dung đầy đủ.",
			}
		}
	}

	// 4. Quick infra/status check without pulling 20+ unrelated tools.
	if containsAnySubstr(lower, "check server", "kiểm tra máy chủ", "ram còn", "cpu bao nhiêu", "ổ đĩa", "dung lượng đĩa", "service nào", "container nào", "/check-server", "/ram") {
		return &WorkflowRoute{
			ID:            "infra_quick_status",
			ToolPrefixes:  []string{"vps_system_snapshot", "sys_get_vitals", "np_overview"},
			MaxPromote:    3,
			SkipBM25:      true,
			DirectiveHint: "[Quy trình nội bộ: infra_quick_status] Gọi `sys_get_vitals` hoặc `np_overview` 1 lần và trả kết quả ngắn gọn.",
		}
	}

	// 5. AI Quota check.
	if containsAnySubstr(lower, "quota", "hạn mức ai", "9router còn", "/quota") {
		return &WorkflowRoute{
			ID:            "ai_quota",
			ToolPrefixes:  []string{"router_get_quota", "router_list_providers"},
			MaxPromote:    2,
			SkipBM25:      true,
			DirectiveHint: "[Quy trình nội bộ: ai_quota] Gọi `router_get_quota` 1 lần và tóm tắt ngắn gọn.",
		}
	}

	// 6. Work schedule / Jira quick view.
	if containsAnySubstr(lower, "lịch học", "hôm nay học gì", "task jira", "issue jira", "/jira", "/lark") {
		return &WorkflowRoute{
			ID:            "work_daily",
			ToolPrefixes:  []string{"jira_get_my_issues", "lark_get_study_schedule", "lark_list_tasks", "gcal_list_events"},
			MaxPromote:    4,
			SkipBM25:      true,
			DirectiveHint: "[Quy trình nội bộ: work_daily] Gọi song song đúng tool cần thiết (Jira / Lark / GCal) trong 1 lượt.",
		}
	}

	return nil
}
