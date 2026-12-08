// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"

	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/tools"
)

// SetupTurn extracts the one-time initialization phase, returning a
// turnExecution populated with history, messages, and candidate selection.
// It replaces lines 56-145 of the original runTurn.
func (p *Pipeline) SetupTurn(ctx context.Context, ts *turnState) (*turnExecution, error) {
	cfg := p.Cfg
	maxMediaSize := cfg.Agents.Defaults.GetMaxMediaSize()

	var history []providers.Message
	var summary string
	if !ts.opts.NoHistory {
		if resp, err := p.ContextManager.Assemble(ctx, &AssembleRequest{
			SessionKey: ts.sessionKey,
			Budget:     ts.agent.ContextWindow,
			MaxTokens:  ts.agent.MaxTokens,
		}); err == nil && resp != nil {
			history = resp.History
			summary = resp.Summary
		}
	}
	ts.captureRestorePoint(history, summary)

	if scopedHistory, clearSummary := scopeInteractiveHistory(ts, history); clearSummary {
		history = scopedHistory
		summary = ""
	} else {
		history = scopedHistory
	}

	if !isNaturalChatChannel(ts.channel) {
		ts.activeSkills = inferSlashReportSkills(ts.chatID, ts.userMessage, ts.activeSkills)
	}
	contextualSkills := ts.activeSkills
	if ts.agent.ContextBuilder != nil {
		contextualSkills = ts.agent.ContextBuilder.ResolveActiveSkillsForContext(ts.activeSkills)
	}
	ts.recordSkillContextSnapshot(skillContextTriggerInitialBuild, contextualSkills)
	var effectiveUserMsg string
	if isNaturalChatChannel(ts.channel) {
		effectiveUserMsg = enrichNaturalChatMessage(ts.channel, ts.userMessage)
	} else {
		effectiveUserMsg = enrichUserMessageForIntent(ts.chatID, ts.userMessage)
	}
	initialPromptReq := promptBuildRequestForTurn(ts, history, summary, effectiveUserMsg, ts.media, cfg)
	initialPromptReq.ActiveSkills = append([]string(nil), contextualSkills...)
	messages := ts.agent.ContextBuilder.BuildMessagesFromPrompt(initialPromptReq)
	currentTurnStart := len(messages)
	if strings.TrimSpace(ts.userMessage) != "" || len(ts.media) > 0 {
		currentTurnStart = len(messages) - 1
	}

	messages = resolveMediaRefs(messages, p.MediaStore, maxMediaSize, currentTurnStart)

	prePromoteTurnTools(ts)

	if !ts.opts.NoHistory {
		toolDefs := filterToolsByTurnProfile(ts.agent.Tools.ToProviderDefs(), ts.profile)
		if isOverContextBudget(ts.agent.ContextWindow, messages, toolDefs, ts.agent.MaxTokens) {
			logger.WarnCF("agent", "Proactive compression: context budget exceeded before LLM call",
				map[string]any{"session_key": ts.sessionKey})
			if err := p.ContextManager.Compact(ctx, &CompactRequest{
				SessionKey: ts.sessionKey,
				Reason:     ContextCompressReasonProactive,
				Budget:     ts.agent.ContextWindow,
			}); err != nil {
				logger.WarnCF("agent", "Proactive compact failed", map[string]any{
					"session_key": ts.sessionKey,
					"error":       err.Error(),
				})
			}
			ts.refreshRestorePointFromSession(ts.agent)
			if resp, err := p.ContextManager.Assemble(ctx, &AssembleRequest{
				SessionKey: ts.sessionKey,
				Budget:     ts.agent.ContextWindow,
				MaxTokens:  ts.agent.MaxTokens,
			}); err == nil && resp != nil {
				history = resp.History
				summary = resp.Summary
			}
			if scopedHistory, clearSummary := scopeInteractiveHistory(ts, history); clearSummary {
				history = scopedHistory
				summary = ""
			} else {
				history = scopedHistory
			}
			originalHistoryCount := len(history)
			var fit bool
			history, messages, fit = trimHistoryToFitContextWindow(
				history,
				func(trimmedHistory []providers.Message) []providers.Message {
					rebuildPromptReq := promptBuildRequestForTurn(
						ts,
						trimmedHistory,
						summary,
						effectiveUserMsg,
						ts.media,
						cfg,
					)
					rebuildPromptReq.ActiveSkills = append([]string(nil), contextualSkills...)
					rebuilt := ts.agent.ContextBuilder.BuildMessagesFromPrompt(rebuildPromptReq)
					rebuiltCurrentTurnStart := len(rebuilt)
					if strings.TrimSpace(ts.userMessage) != "" || len(ts.media) > 0 {
						rebuiltCurrentTurnStart = len(rebuilt) - 1
					}
					return resolveMediaRefs(rebuilt, p.MediaStore, maxMediaSize, rebuiltCurrentTurnStart)
				},
				ts.agent.ContextWindow,
				toolDefs,
				ts.agent.MaxTokens,
			)
			if dropped := originalHistoryCount - len(history); dropped > 0 {
				logger.WarnCF("agent", "Trimmed rebuilt history after proactive compaction", map[string]any{
					"session_key":     ts.sessionKey,
					"dropped_msgs":    dropped,
					"remaining_msgs":  len(history),
					"context_window":  ts.agent.ContextWindow,
					"max_tokens":      ts.agent.MaxTokens,
					"still_overlimit": !fit,
				})
			} else if !fit {
				logger.WarnCF("agent", "Context still exceeds budget "+
					"after proactive compaction rebuild", map[string]any{
					"session_key":    ts.sessionKey,
					"history_msgs":   len(history),
					"context_window": ts.agent.ContextWindow,
					"max_tokens":     ts.agent.MaxTokens,
				})
			}
		}
	}

	if !ts.opts.NoHistory && (strings.TrimSpace(ts.userMessage) != "" || len(ts.media) > 0) {
		rootMsg := userPromptMessage(ts.userMessage, ts.media)
		if len(rootMsg.Media) > 0 {
			ts.agent.Sessions.AddFullMessage(ts.sessionKey, rootMsg)
		} else {
			ts.agent.Sessions.AddMessage(ts.sessionKey, rootMsg.Role, rootMsg.Content)
		}
		ts.recordPersistedMessage(rootMsg)
		ts.ingestMessage(ctx, p.al, rootMsg)
	}

	activeCandidates, activeModel, usedLight := p.al.selectCandidates(ts.agent, ts.userMessage, messages)
	activeProvider := ts.agent.Provider
	if usedLight && ts.agent.LightProvider != nil {
		activeProvider = ts.agent.LightProvider
	}
	activeModelName := strings.TrimSpace(ts.agent.Model)
	if usedLight {
		activeModelName = strings.TrimSpace(sideQuestionModelName(ts.agent, true))
	}
	activeModelName = resolvedCandidateModelName(activeCandidates, activeModelName)

	exec := newTurnExecution(
		ts.agent,
		ts.opts,
		history,
		summary,
		messages,
	)
	exec.currentTurnStart = currentTurnStart
	exec.activeCandidates = activeCandidates
	exec.activeModel = activeModel
	exec.activeModelConfig = resolveActiveModelConfig(
		p.Cfg,
		ts.agent.Workspace,
		activeCandidates,
		activeModel,
		p.Cfg.Agents.Defaults.Provider,
	)
	exec.llmModelName = activeModelName
	exec.activeProvider = activeProvider
	exec.usedLight = usedLight

	return exec, nil
}

func inferSlashReportSkills(chatID, userMessage string, existing []string) []string {
	trimmed := strings.ToLower(strings.TrimSpace(userMessage))
	if trimmed == "" {
		return existing
	}
	slashReportPrefixes := []string{
		"/check-server", "/weather", "/daily-report", "/morning", "/evening",
		"/quota", "/jira", "/lark", "/pr-review", "/memory", "/reflect",
		"/yt-list", "/wl-stats",
	}
	matched := false
	for _, p := range slashReportPrefixes {
		if trimmed == p || strings.HasPrefix(trimmed, p+" ") {
			matched = true
			break
		}
	}
	if !matched && (isDailyReportIntent(chatID, trimmed) || isChannelReportRequest(chatID, trimmed)) {
		matched = true
	}
	if !matched {
		return existing
	}
	for _, s := range existing {
		if strings.EqualFold(strings.TrimSpace(s), "fxz-reports") {
			return existing
		}
	}
	out := make([]string, 0, len(existing)+1)
	out = append(out, existing...)
	out = append(out, "fxz-reports")
	return out
}

func isChannelReportRequest(chatID, lowerMsg string) bool {
	if isMemoryLearningIntent(lowerMsg) {
		return false
	}
	chName := discordPolicyChannelName(chatID)
	switch chName {
	case "#daily-report", "#check-server", "#vps-ops", "#reivew-pr", "#review-pr", "#lich-va-mail", "#wavelink", "#memostack", "#nodepilot", "#thong-bao":
		return containsAnySubstr(lowerMsg, "báo cáo", "repot", "report", "thống kê", "stats", "trạng thái", "status", "danh sách", "liệt kê", "kiểm tra", "quota")
	default:
		return false
	}
}

// isMemoryLearningIntent detects when the user is teaching, updating, or deleting
// a durable rule/preference (e.g. "Lưu lại daily report không cần...", "Từ giờ bỏ mục...").
// Explicit report slash commands (/morning, /evening, /daily-report) are excluded so
// they always execute reports rather than being treated as rule edits.
func isMemoryLearningIntent(lowerMsg string) bool {
	trimmed := strings.TrimSpace(lowerMsg)
	if trimmed == "" {
		return false
	}
	for _, cmd := range []string{"/morning", "/evening", "/daily-report", "/check-server", "/weather", "/quota", "/jira", "/lark", "/pr-review", "/wl-stats", "/yt-list"} {
		if trimmed == cmd || strings.HasPrefix(trimmed, cmd+" ") {
			return false
		}
	}
	if strings.HasPrefix(trimmed, "/forget") || strings.HasPrefix(trimmed, "/reflect") {
		return true
	}
	return containsAnySubstr(
		trimmed,
		"lưu lại", "ghi nhớ", "nhớ giúp", "nhớ rằng", "hãy nhớ", "lưu quy tắc",
		"cập nhật quy tắc", "quy tắc mới", "đổi quy tắc", "sửa quy tắc",
		"đổi mẫu", "sửa mẫu", "cập nhật mẫu", "thay đổi mẫu",
		"từ giờ", "từ nay", "từ bây giờ", "lần sau nhớ", "sau này nhớ",
		"quên quy tắc", "xóa quy tắc", "bỏ quy tắc",
		"không cần thông tin", "không cần mục", "bỏ mục", "chỉ giữ mục",
	)
}

func isDailyReportIntent(chatID, lowerMsg string) bool {
	if isMemoryLearningIntent(lowerMsg) {
		return false
	}
	if containsAnySubstr(lowerMsg, "/daily-report", "/morning", "/evening", "daily report", "báo cáo", "repot", "report", "bản tin", "tổng hợp hôm nay") {
		return true
	}
	if discordPolicyChannelName(chatID) == "#daily-report" &&
		containsAnySubstr(lowerMsg, "chiều nay", "sáng nay", "tối nay", "hôm nay", "tình hình") {
		return true
	}
	return false
}

func isVersionQueryIntent(lowerMsg string) bool {
	return containsAnySubstr(lowerMsg, "cập nhật mới nhất", "phiên bản mới nhất", "bản cập nhật mới nhất", "bản mới nhất", "version hiện tại")
}

func enrichUserMessageForIntent(chatID, userMessage string) string {
	trimmed := strings.TrimSpace(userMessage)
	if trimmed == "" {
		return userMessage
	}
	lower := strings.ToLower(trimmed)
	var notes []string
	if isMemoryLearningIntent(lower) {
		notes = append(notes, "[Hướng dẫn hệ thống — Học & Lưu Quy tắc: Stephen đang yêu cầu LƯU, CẬP NHẬT hoặc XÓA quy tắc/sở thích lâu dài. BẮT BUỘC gọi công cụ state_learn_memory (dùng category=\"preference\", confidence=5 cho quy tắc/mẫu báo cáo/hành vi) và nếu cần thì gọi state_list_memories / state_forget_memory để xóa quy tắc cũ mâu thuẫn TRƯỚC KHI xác nhận. TUYỆT ĐỐI KHÔNG tự nhận \"đã lưu\" hoặc \"đã ghi nhận\" khi chưa gọi thành công state_learn_memory; KHÔNG chạy báo cáo thay vì lưu quy tắc.]")
	} else if isDailyReportIntent(chatID, lower) {
		notes = append(notes, "[Hướng dẫn hệ thống cho báo cáo ngày: BẮT BUỘC đọc và tuân thủ TUYỆT ĐỐI các quy tắc mới nhất của Stephen trong MEMORY.md (mục \"Quy tắc bắt buộc của Stephen\") TRƯỚC KHI gọi công cụ. Chỉ gọi ĐỒNG THỜI các công cụ MCP thuộc những mục Stephen yêu cầu (loại bỏ hoàn toàn các mục Stephen đã dặn không hiển thị, kể cả nếu mẫu mặc định có liệt kê); chỉ dùng mẫu skills/fxz-reports/01-infra-daily.md làm fallback cho phần không bị MEMORY.md ghi đè. Nếu một nguồn nằm trong phạm vi yêu cầu bị trống/lỗi thì ghi rõ trạng thái của nguồn đó.]")
	}
	if isVersionQueryIntent(lower) {
		notes = append(notes, "[Hướng dẫn hệ thống: Khi hỏi về phiên bản / bản cập nhật mới nhất của FXZ harness, hãy đọc file /opt/harness-agent/VERSION bằng vps_file_read (và không nhầm lẫn sang quota 9Router hay phiên bản cũ trong tiêu đề tài liệu).]")
	}
	notes = appendMemoIntentGuidance(lower, notes)
	if len(notes) == 0 {
		return userMessage
	}
	return userMessage + "\n\n" + strings.Join(notes, "\n")
}

func isNaturalChatChannel(ch string) bool {
	switch strings.ToLower(strings.TrimSpace(ch)) {
	case "feishu", "slack":
		return true
	default:
		return false
	}
}

func naturalChatChannelLabel(ch string) string {
	if strings.EqualFold(strings.TrimSpace(ch), "slack") {
		return "Slack"
	}
	return "Lark"
}

// enrichNaturalChatMessage keeps Lark/Slack focused on natural-language Q&A
// and conversational chat without slash commands or periodic daily reports (which belong on Discord).
func enrichNaturalChatMessage(channel, userMessage string) string {
	trimmed := strings.TrimSpace(userMessage)
	if trimmed == "" {
		return userMessage
	}
	label := naturalChatChannelLabel(channel)
	lower := strings.ToLower(trimmed)
	var notes []string
	if isMemoryLearningIntent(lower) {
		notes = append(notes, "[Hướng dẫn hệ thống — Học & Lưu Quy tắc: Stephen đang yêu cầu LƯU, CẬP NHẬT hoặc XÓA quy tắc/sở thích lâu dài. BẮT BUỘC gọi công cụ state_learn_memory (dùng category=\"preference\", confidence=5) và state_list_memories / state_forget_memory nếu cần xóa quy tắc cũ mâu thuẫn TRƯỚC KHI xác nhận.]")
	} else {
		notes = append(notes, "[Hướng dẫn kênh "+label+": Kênh "+label+" dùng cho hỏi đáp và trò chuyện ngôn ngữ tự nhiên với Stephen (không cần lệnh /). Hãy chủ động dùng đầy đủ các công cụ MCP ngầm khi câu hỏi cần tra cứu dữ liệu để trả lời đầy đủ, chi tiết và chính xác như trên Discord (không nhắc tên lệnh / hay tên hàm kỹ thuật). KHÔNG tự động xuất báo cáo ngày/báo cáo định kỳ tổng hợp trên "+label+" (mọi báo cáo định kỳ chỉ ở Discord).]")
	}
	if isVersionQueryIntent(lower) {
		notes = append(notes, "[Hướng dẫn hệ thống: Khi hỏi về phiên bản / bản cập nhật mới nhất của FXZ harness, hãy đọc file /opt/harness-agent/VERSION bằng vps_file_read.]")
	}
	notes = appendMemoIntentGuidance(lower, notes)
	return userMessage + "\n\n" + strings.Join(notes, "\n")
}

func appendMemoIntentGuidance(lower string, notes []string) []string {
	if isMemoEditIntent(lower) {
		notes = append(notes, "[Hướng dẫn hệ thống — Sửa/Gộp Ghi chú MemoStack: Stephen đang yêu cầu SỬA hoặc GỘP ghi chú có sẵn. BẮT BUỘC tìm note_id bằng memo_search_notes hoặc memo_list_notes, ĐỌC NỘI DUNG ĐẦY ĐỦ bằng memo_get_note trước khi sửa content rồi gọi memo_update_note. KHÔNG BAO GIỜ truyền field content vào memo_update_note khi chỉ đổi folder/tag/màu/tiêu đề, và KHÔNG dùng đoạn rút gọn '...' từ memo_list_notes/memo_search_notes để ghi đè content. Nếu gộp nhiều note trùng thì cập nhật vào 1 note chính rồi dùng memo_delete_note để chuyển các note trùng dư thừa vào thùng rác (tuyệt đối không xóa note mật khẩu/credentials). TUYỆT ĐỐI KHÔNG gọi memo_create_note.]")
	}
	if isMemoFolderIntent(lower) {
		notes = append(notes, "[Hướng dẫn hệ thống — Thư mục/Folder MemoStack: Folder (thư mục) và Tag (nhãn) là HAI KHÁI NIỆM KHÁC NHAU hoàn toàn trên MemoStack. Khi được yêu cầu tạo thư mục và cho các note vào thư mục chung: (1) BẮT BUỘC dùng memo_list_folders / memo_create_folder để lấy/tạo folder_id thật (TUYỆT ĐỐI KHÔNG gắn tags để giả làm thư mục); (2) dùng memo_move_notes (truyền note_ids + folder_id) để đưa các note vào thư mục mà KHÔNG ĐƯỢC sửa hay truyền field content của note (trừ khi người dùng yêu cầu sửa nội dung note và đã gọi memo_get_note); (3) CHỈ được báo đã tạo thư mục hoặc đã chuyển note sau khi memo_create_folder và memo_move_notes trả về thành công thật sự, nếu công cụ lỗi hoặc thiếu quyền thì phải báo đúng sự thật.]")
	}
	return notes
}

// enrichLarkNaturalChatMessage preserves the Lark helper entry point for callers/tests.
func enrichLarkNaturalChatMessage(userMessage string) string {
	return enrichNaturalChatMessage("feishu", userMessage)
}

func scopeInteractiveHistory(ts *turnState, history []providers.Message) ([]providers.Message, bool) {
	if ts == nil || ts.channel != "discord" ||
		isSilentBackgroundTurn(ts) ||
		strings.EqualFold(strings.TrimSpace(ts.sessionKey), "heartbeat") {
		return history, false
	}
	if len(history) == 0 {
		return history, false
	}
	if !isFollowUpReference(ts) {
		// Standalone fresh prompt: drop stale chat history and summary completely
		// so old apologies/corrections never bleed into a new question.
		return nil, true
	}
	const maxFollowUpMsgs = 4
	start := 0
	if len(history) > maxFollowUpMsgs {
		start = len(history) - maxFollowUpMsgs
	}
	for start < len(history) && strings.EqualFold(history[start].Role, "tool") {
		start++
	}
	if start >= len(history) {
		return nil, true
	}
	return history[start:], true
}

func isFollowUpReference(ts *turnState) bool {
	if ts == nil {
		return false
	}
	if strings.TrimSpace(ts.opts.Dispatch.ReplyToMessageID()) != "" {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(ts.userMessage))
	if lower == "" {
		return false
	}
	return containsAnySubstr(
		lower,
		"như trên", "ở trên", "lúc nãy", "vừa nãy", "câu trước", "tin trước",
		"chat cũ", "hỏi lại", "nhắc lại", "tiếp tục", "không phải", "ý tôi là",
		"sửa lại", "cái đó", "nó bị", "lỗi đó", "chỗ đó", "chi tiết hơn",
		"xem thêm", "vậy thì", "tại sao", "tại vì", "còn cái",
	)
}

var (
	discordPolicyCacheMu sync.RWMutex
	discordPolicyCache   = make(map[string]map[string]string)
)

func normalizeDiscordChannelLabel(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	s = strings.TrimPrefix(s, "#")
	if idx := strings.LastIndex(s, "・"); idx >= 0 {
		s = s[idx+len("・"):]
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return "#" + s
}

func discordPolicyChannelName(chatID string) string {
	id := strings.TrimSpace(chatID)
	if id == "" {
		return ""
	}
	policyPath := strings.TrimSpace(os.Getenv("FXZ_DISCORD_POLICY_FILE"))
	if policyPath == "" {
		return ""
	}
	discordPolicyCacheMu.RLock()
	cached := discordPolicyCache[policyPath]
	discordPolicyCacheMu.RUnlock()
	if cached != nil {
		return normalizeDiscordChannelLabel(cached[id])
	}

	raw, err := os.ReadFile(policyPath)
	if err != nil {
		return ""
	}
	var parsed struct {
		ProtectedChannels map[string]string `json:"protected_channels"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return ""
	}
	discordPolicyCacheMu.Lock()
	discordPolicyCache[policyPath] = parsed.ProtectedChannels
	discordPolicyCacheMu.Unlock()
	return normalizeDiscordChannelLabel(parsed.ProtectedChannels[id])
}

func prePromoteTurnTools(ts *turnState) {
	if ts == nil || ts.agent == nil || ts.agent.Tools == nil ||
		isSilentBackgroundTurn(ts) ||
		strings.EqualFold(strings.TrimSpace(ts.sessionKey), "heartbeat") {
		return
	}
	ttl := 25
	var bm25 *tools.BM25SearchTool
	if rawTool, ok := ts.agent.Tools.Get(tools.BM25SearchToolName); ok {
		if b, ok := rawTool.(*tools.BM25SearchTool); ok && b != nil {
			bm25 = b
			ttl = b.TTL()
		}
	}

	lower := strings.ToLower(strings.TrimSpace(ts.userMessage))
	isNaturalChat := isNaturalChatChannel(ts.channel)
	chName := ""
	if !isNaturalChat {
		chName = discordPolicyChannelName(ts.chatID)
	}

	// Use server-agnostic tool-name substrings so pre-promotion works identically
	// across Discord, Lark, Slack, the unified `fxz` MCP server (`mcp_fxz_*`), and standalone servers.
	switch {
	case isMemoryLearningIntent(lower):
		ts.agent.Tools.PromoteByPrefixes([]string{
			"state_learn_memory", "state_list_memories", "state_forget_memory",
			"state_set_pref", "state_get_prefs", "state_save_note",
		}, 8, ttl)
		// Do not run generic keyword BM25 pre-promotion on rule-learning turns:
		// words like "server", "wavelink", or "jira" inside a rule description
		// describe what to remember/exclude, not tools to execute right now.
		return
	case isMemoEditIntent(lower) || isMemoFolderIntent(lower):
		ts.agent.Tools.PromoteByPrefixes([]string{"memo_", "state_search_notes"}, 18, ttl)
	case !isNaturalChat && isDailyReportIntent(ts.chatID, lower):
		ts.agent.Tools.PromoteByPrefixes([]string{
			"gcal_list_events", "jira_", "lark_", "weather",
			"router_get_quota", "router_list_quota",
			"wl_get_stats", "memo_list_", "vps_system_snapshot",
		}, 16, ttl)
	case chName == "#memostack" || containsAnySubstr(lower, "memostack", "note", "ghi chú", "thư mục", "folder", "/memo-"):
		ts.agent.Tools.PromoteByPrefixes([]string{"memo_", "state_search_notes"}, 16, ttl)
	case chName == "#wavelink" || containsAnySubstr(lower, "wavelink", "youtube", "playlist", "audio", "nhạc", "podcast", "/yt-list", "/wl-stats"):
		ts.agent.Tools.PromoteByPrefixes([]string{"wl_", "yt_"}, 24, ttl)
	case chName == "#lich-va-mail" || containsAnySubstr(lower, "lịch", "calendar", "hẹn", "sự kiện", "gmail", "email", "mail", "học kỳ", "lớp", "thi", "jira", "task", "công việc"):
		ts.agent.Tools.PromoteByPrefixes([]string{"gcal_", "gmail_", "lark_", "jira_"}, 10, ttl)
	case chName == "#reivew-pr" || chName == "#review-pr" || containsAnySubstr(lower, "git", "commit", "diff", "branch", "repo", "pr", "pull request", "/pr-review"):
		ts.agent.Tools.PromoteByPrefixes([]string{"git_local_", "git_get_pr_metadata", "git_get_pr_diff"}, 6, ttl)
	case containsAnySubstr(lower, "sqlite", "sql", "database", "bảng dữ liệu", "truy vấn"):
		ts.agent.Tools.PromoteByPrefixes([]string{"sqlite_query_readonly"}, 2, ttl)
	case chName == "#thong-bao" || chName == "#check-server" || chName == "#vps-ops" || chName == "#khoi-dong-vps" || chName == "#nodepilot" ||
		containsAnySubstr(lower, "cập nhật", "phiên bản", "version", "release", "bản mới", "deploy", "vps", "server", "ram", "cpu", "disk", "docker", "quota", "9router", "tunnel", "nodepilot", "/check-server", "/quota"):
		ts.agent.Tools.PromoteByPrefixes([]string{
			"vps_file_read", "vps_system_snapshot", "router_", "np_",
		}, 8, ttl)
	}

	if bm25 != nil {
		bm25ChatID := ts.chatID
		if isNaturalChat {
			bm25ChatID = ""
		}
		query := buildPrePromoteQuery(bm25ChatID, ts.userMessage)
		if query != "" {
			bm25.PrePromote(query, 5, ttl)
		}
	}
}

func buildPrePromoteQuery(chatID, userMessage string) string {
	lower := strings.ToLower(strings.TrimSpace(userMessage))
	var hints []string
	if lower != "" {
		hints = append(hints, userMessage)
	}
	wlChan := strings.TrimSpace(os.Getenv("DISCORD_WAVELINK_CHANNEL_ID"))
	if (wlChan != "" && strings.TrimSpace(chatID) == wlChan) ||
		containsAnySubstr(lower, "wavelink", "youtube", "playlist", "audio", "nhạc", "podcast", "/yt-list", "/wl-stats") {
		hints = append(hints, "wavelink youtube playlist audio wl_list wl_admin wl_update wl_delete yt_sync")
	}
	if containsAnySubstr(lower, "nhớ", "quy tắc", "memory", "facts", "lưu", "quên", "sở thích", "/memory", "/reflect") {
		hints = append(hints, "state memory facts pref")
	}
	if containsAnySubstr(lower, "vps", "server", "docker", "systemd", "service", "ram", "cpu", "disk", "log", "pin", "otp", "restart", "stop", "start", "/check-server") {
		hints = append(hints, "vps system snapshot service pin otp")
	}
	if containsAnySubstr(lower, "9router", "quota", "provider", "oauth", "model", "combo", "/quota") {
		hints = append(hints, "router provider quota oauth")
	}
	if containsAnySubstr(lower, "jira", "sprint", "ticket", "issue", "/jira") {
		hints = append(hints, "jira")
	}
	if containsAnySubstr(lower, "lark", "wiki", "bitable", "bảng", "/lark") {
		hints = append(hints, "lark")
	}
	if containsAnySubstr(lower, "memostack", "note", "ghi chú", "thư mục", "folder", "flashcard", "từ vựng") {
		hints = append(hints, "memostack memo_list_folders memo_create_folder memo_move_notes memo_update_note")
	}
	if containsAnySubstr(lower, "gmail", "email", "mail", "calendar", "lịch") {
		hints = append(hints, "gmail calendar")
	}
	if containsAnySubstr(lower, "git", "commit", "diff", "branch", "repo", "pr", "pull request") {
		hints = append(hints, "git_local status log diff pr")
	}
	if containsAnySubstr(lower, "sqlite", "sql", "database", "truy vấn") {
		hints = append(hints, "sqlite_query_readonly")
	}
	return strings.TrimSpace(strings.Join(hints, " "))
}

func containsAnySubstr(s string, subs ...string) bool {
	if s == "" {
		return false
	}
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
