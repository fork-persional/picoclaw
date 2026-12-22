package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/tools"
)

const memoVoteTimeout = 5 * time.Minute

// memoVoteDuration is overridden in unit tests to verify fast expiration.
var memoVoteDuration = memoVoteTimeout

type memoRelatedCandidate struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	UpdatedAt string `json:"updated_at"`
	Preview   string `json:"preview"`
}

type pendingMemoVote struct {
	Channel          string
	ChatID           string
	SenderID         string
	SessionKey       string
	Account          string
	ProposedTitle    string
	ProposedContent  string
	ProposedTags     []string
	ProposedFolderID string
	ProposedColor    string
	RelatedNotes     []memoRelatedCandidate
	CreatedAt        time.Time
	ExpiresAt        time.Time
	Timer            *time.Timer
	UICardPending    bool
}

type memoVoteManager struct {
	mu      sync.Mutex
	pending map[string]*pendingMemoVote
}

func newMemoVoteManager() *memoVoteManager {
	return &memoVoteManager{
		pending: make(map[string]*pendingMemoVote),
	}
}

func memoVoteKey(channel, chatID string) string {
	return strings.ToLower(strings.TrimSpace(channel)) + ":" + strings.TrimSpace(chatID)
}

func (m *memoVoteManager) Register(vote *pendingMemoVote, onTimeout func(*pendingMemoVote)) {
	if m == nil || vote == nil {
		return
	}
	key := memoVoteKey(vote.Channel, vote.ChatID)
	dur := memoVoteDuration
	if dur <= 0 {
		dur = memoVoteTimeout
	}
	now := time.Now()
	vote.CreatedAt = now
	vote.ExpiresAt = now.Add(dur)

	m.mu.Lock()
	if prev, ok := m.pending[key]; ok && prev != nil && prev.Timer != nil {
		prev.Timer.Stop()
	}
	vote.Timer = time.AfterFunc(dur, func() {
		m.mu.Lock()
		cur, ok := m.pending[key]
		if !ok || cur != vote {
			m.mu.Unlock()
			return
		}
		delete(m.pending, key)
		m.mu.Unlock()
		if onTimeout != nil {
			onTimeout(vote)
		}
	})
	m.pending[key] = vote
	m.mu.Unlock()
}

func (m *memoVoteManager) Get(channel, chatID string) (*pendingMemoVote, bool) {
	if m == nil {
		return nil, false
	}
	key := memoVoteKey(channel, chatID)
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.pending[key]
	return v, ok
}

func (m *memoVoteManager) Consume(channel, chatID string, expected *pendingMemoVote) {
	if m == nil {
		return
	}
	key := memoVoteKey(channel, chatID)
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.pending[key]
	if !ok {
		return
	}
	if expected != nil && cur != expected {
		return
	}
	if cur.Timer != nil {
		cur.Timer.Stop()
	}
	delete(m.pending, key)
}

func (m *memoVoteManager) StopAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, v := range m.pending {
		if v != nil && v.Timer != nil {
			v.Timer.Stop()
		}
		delete(m.pending, k)
	}
}

func isMemoEditIntent(userMsg string) bool {
	lower := strings.ToLower(strings.TrimSpace(userMsg))
	if lower == "" || isMemoryLearningIntent(lower) {
		return false
	}
	explicitPhrases := []string{
		"sửa note", "sửa ghi chú", "sửa cái note", "sửa lại note", "sửa lại ghi chú",
		"sửa note cũ", "sửa ghi chú cũ",
		"cập nhật note", "cập nhật ghi chú", "cập nhật cái note",
		"chỉnh sửa note", "chỉnh sửa ghi chú", "chỉnh note", "chỉnh ghi chú",
		"đổi nội dung note", "đổi nội dung ghi chú",
		"thêm vào note", "bổ sung vào note", "bổ sung vào ghi chú",
		"gộp note", "gộp các note", "gộp ghi chú", "gộp các ghi chú",
		"hợp nhất note", "hợp nhất ghi chú", "merge note", "merge notes",
		"update note", "edit note", "modify note",
	}
	if containsAnySubstr(lower, explicitPhrases...) {
		return true
	}
	followUpEditPhrases := []string{
		"sửa lại", "chỉnh lại", "cập nhật lại", "đổi lại thành", "thay lại thành", "sửa thành",
	}
	if !containsAnySubstr(lower, followUpEditPhrases...) {
		return false
	}
	// Avoid false-positives on non-MemoStack domains (code, reports, WaveLink, calendar, VPS, PR, Jira/Lark).
	nonMemoDomainKeywords := []string{
		"code", "hàm", "function", "file", "báo cáo", "daily", "report",
		"playlist", "youtube", "wavelink", "audio", "nhạc",
		"lịch", "calendar", "gmail", "email", "mail", "pr ", "pull request", "git",
		"vps", "docker", "service", "systemd", "9router", "jira", "lark", "discord", "bot", "kênh",
	}
	return !containsAnySubstr(lower, nonMemoDomainKeywords...)
}

func isMemoFolderIntent(userMsg string) bool {
	lower := strings.ToLower(strings.TrimSpace(userMsg))
	if lower == "" || isMemoryLearningIntent(lower) {
		return false
	}
	explicitFolderPhrases := []string{
		"tạo thư mục", "tạo folder", "thư mục chung",
		"vào thư mục", "vào folder", "vào 1 thư mục", "vào một thư mục",
		"chuyển vào thư mục", "chuyển vào folder",
		"gom vào thư mục", "gom vào folder",
		"cho các note vào", "cho note vào", "đưa các note vào", "đưa note vào",
		"xếp vào thư mục", "xếp vào folder", "di chuyển note", "move note", "move notes",
	}
	if containsAnySubstr(lower, explicitFolderPhrases...) {
		return true
	}
	if !containsAnySubstr(lower, "thư mục", "folder") {
		return false
	}
	if containsAnySubstr(lower, "note", "ghi chú", "memostack") {
		return true
	}
	// Avoid false-positives on VPS/filesystem folder queries when note/memostack is not mentioned.
	nonMemoFSKeywords := []string{
		"/opt", "/etc", "/var", "docker", "vps", "server", "repo", "git", "src/", "file", "tập tin",
	}
	return !containsAnySubstr(lower, nonMemoFSKeywords...)
}

func isMemoCreateToolName(toolName string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(toolName)), "memo_create_note")
}

func findMemoToolName(reg *tools.ToolRegistry, suffix string) string {
	if reg == nil {
		return ""
	}
	target := strings.ToLower(strings.TrimSpace(suffix))
	if _, ok := reg.Get(suffix); ok {
		return suffix
	}
	for _, name := range reg.List() {
		if strings.HasSuffix(strings.ToLower(name), target) {
			return name
		}
	}
	return ""
}

func ParseMemoVoteChoice(input string, numRelated int) (action string, index int, ok bool) {
	norm := strings.ToLower(strings.TrimSpace(input))
	norm = strings.Trim(norm, ".!,?:;\"'`")
	if norm == "" {
		return "", -1, false
	}

	switch norm {
	case "1", "chọn 1", "chon 1", "sửa", "sua", "sửa cũ", "sua cu",
		"sửa note", "sua note", "sửa ghi chú", "sua ghi chu",
		"sửa note cũ", "cập nhật", "cap nhat", "update", "edit":
		return "edit", 0, true
	case "sửa 1", "sua 1", "chỉnh 1", "chinh 1":
		return "edit", 0, true
	case "sửa 2", "sua 2", "chỉnh 2", "chinh 2":
		if numRelated >= 2 {
			return "edit", 1, true
		}
		return "", -1, false
	case "sửa 3", "sua 3", "chỉnh 3", "chinh 3":
		if numRelated >= 3 {
			return "edit", 2, true
		}
		return "", -1, false
	case "2", "chọn 2", "chon 2", "tạo", "tao", "tạo mới", "tao moi",
		"note mới", "note moi", "ghi chú mới", "ghi chu moi", "create", "new":
		return "create", -1, true
	case "hủy", "huy", "cancel", "thôi", "thoi", "bỏ", "bo":
		return "cancel", -1, true
	default:
		return "", -1, false
	}
}

func parseMemoNeedsConfirmation(forLLM string) (*pendingMemoVote, bool) {
	trimmed := strings.TrimSpace(forLLM)
	if trimmed == "" {
		return nil, false
	}
	var payload struct {
		Status       string                 `json:"status"`
		Account      string                 `json:"account"`
		RelatedNotes []memoRelatedCandidate `json:"related_notes"`
		Proposed     struct {
			Account  string   `json:"account"`
			Title    string   `json:"title"`
			Content  string   `json:"content"`
			Tags     []string `json:"tags"`
			FolderID string   `json:"folder_id"`
			Color    string   `json:"color"`
		} `json:"proposed"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return nil, false
	}
	if payload.Status != "needs_confirmation" || len(payload.RelatedNotes) == 0 {
		return nil, false
	}
	acc := strings.TrimSpace(payload.Proposed.Account)
	if acc == "" {
		acc = strings.TrimSpace(payload.Account)
	}
	return &pendingMemoVote{
		Account:          acc,
		ProposedTitle:    strings.TrimSpace(payload.Proposed.Title),
		ProposedContent:  payload.Proposed.Content,
		ProposedTags:     append([]string(nil), payload.Proposed.Tags...),
		ProposedFolderID: payload.Proposed.FolderID,
		ProposedColor:    payload.Proposed.Color,
		RelatedNotes:     payload.RelatedNotes,
	}, true
}

func FormatMemoVotePrompt(vote *pendingMemoVote) string {
	if vote == nil {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("> **Phát hiện ghi chú liên quan đã có trong MemoStack**\n\n")
	for i, n := range vote.RelatedNotes {
		title := strings.TrimSpace(n.Title)
		if title == "" {
			title = "(Không tiêu đề)"
		}
		sb.WriteString(fmt.Sprintf("%d. **%s**\n", i+1, title))
		if p := strings.TrimSpace(n.Preview); p != "" {
			sb.WriteString(fmt.Sprintf("   _%s_\n", p))
		}
	}
	sb.WriteString("\nBạn muốn xử lý thế nào? Hãy trả lời một trong các lựa chọn sau **(hết hạn sau 5 phút)**:\n")
	sb.WriteString("- Nhắn **`1`** hoặc **`sửa`** → Cập nhật đè vào ghi chú cũ đầu tiên *(hoặc nhắn `sửa 2` nếu chọn ghi chú số 2)*\n")
	sb.WriteString("- Nhắn **`2`** hoặc **`tạo`** → Vẫn tạo ghi chú mới\n")
	sb.WriteString("- Nhắn **`hủy`** → Hủy thao tác")
	return sb.String()
}

func memoVoteTimeoutMessage() string {
	return "⏱️ Thao tác lưu ghi chú MemoStack thất bại do quá 5 phút chờ xác nhận. Bạn có thể gửi lại yêu cầu bất cứ lúc nào nếu vẫn muốn lưu."
}

// consumePendingMemoVoteDiscordJSON returns one-shot UI card metadata for Discord so the channel
// renders real clickable buttons instead of plain-text numeric vote instructions.
func (al *AgentLoop) consumePendingMemoVoteDiscordJSON(channel, chatID string) string {
	if al == nil || al.memoVotes == nil || !strings.EqualFold(strings.TrimSpace(channel), "discord") {
		return ""
	}
	key := memoVoteKey(channel, chatID)
	al.memoVotes.mu.Lock()
	vote, ok := al.memoVotes.pending[key]
	if !ok || vote == nil || !vote.UICardPending || len(vote.RelatedNotes) == 0 {
		al.memoVotes.mu.Unlock()
		return ""
	}
	vote.UICardPending = false
	type uiRelated struct {
		Title   string `json:"title"`
		Preview string `json:"preview,omitempty"`
	}
	related := make([]uiRelated, 0, len(vote.RelatedNotes))
	for _, n := range vote.RelatedNotes {
		related = append(related, uiRelated{
			Title:   strings.TrimSpace(n.Title),
			Preview: strings.TrimSpace(n.Preview),
		})
	}
	proposedTitle := vote.ProposedTitle
	al.memoVotes.mu.Unlock()

	raw, err := json.Marshal(struct {
		ProposedTitle string      `json:"proposed_title"`
		Related       []uiRelated `json:"related"`
	}{
		ProposedTitle: proposedTitle,
		Related:       related,
	})
	if err != nil {
		return ""
	}
	return string(raw)
}

func (al *AgentLoop) registerPendingMemoVote(ts *turnState, forLLM string) (string, bool) {
	if al == nil || al.memoVotes == nil || ts == nil {
		return "", false
	}
	if isSilentBackgroundTurn(ts) || strings.TrimSpace(ts.channel) == "" || strings.TrimSpace(ts.chatID) == "" {
		return "", false
	}
	vote, ok := parseMemoNeedsConfirmation(forLLM)
	if !ok {
		return "", false
	}
	vote.Channel = ts.channel
	vote.ChatID = ts.chatID
	vote.SenderID = ts.opts.SenderID
	vote.SessionKey = ts.sessionKey
	vote.UICardPending = strings.EqualFold(strings.TrimSpace(ts.channel), "discord")

	al.memoVotes.Register(vote, func(expired *pendingMemoVote) {
		timeoutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		logger.InfoCF("agent", "Memo vote expired after timeout", map[string]any{
			"channel": expired.Channel,
			"chat_id": expired.ChatID,
		})
		al.PublishResponseIfNeeded(timeoutCtx, expired.Channel, expired.ChatID, expired.SessionKey, memoVoteTimeoutMessage())
	})
	return FormatMemoVotePrompt(vote), true
}

func (al *AgentLoop) tryHandlePendingMemoVote(ctx context.Context, msg bus.InboundMessage, agent *AgentInstance) (string, bool) {
	if al == nil || al.memoVotes == nil || agent == nil || agent.Tools == nil {
		return "", false
	}
	ch := strings.TrimSpace(msg.Channel)
	if ch == "" {
		ch = strings.TrimSpace(msg.Context.Channel)
	}
	chatID := strings.TrimSpace(msg.ChatID)
	if chatID == "" {
		chatID = strings.TrimSpace(msg.Context.ChatID)
	}
	senderID := strings.TrimSpace(msg.SenderID)
	if senderID == "" {
		senderID = strings.TrimSpace(msg.Context.SenderID)
	}

	vote, ok := al.memoVotes.Get(ch, chatID)
	if !ok || vote == nil {
		return "", false
	}
	if vote.SenderID != "" && senderID != "" && vote.SenderID != senderID {
		return "", false
	}
	if time.Now().After(vote.ExpiresAt) {
		al.memoVotes.Consume(ch, chatID, vote)
		return memoVoteTimeoutMessage(), true
	}

	action, idx, matched := ParseMemoVoteChoice(msg.Content, len(vote.RelatedNotes))
	if !matched {
		return "", false
	}
	al.memoVotes.Consume(ch, chatID, vote)

	recordVoteSession := func(reply string) {
		if agent.Sessions == nil || strings.TrimSpace(vote.SessionKey) == "" {
			return
		}
		agent.Sessions.AddFullMessage(vote.SessionKey, providers.Message{Role: "user", Content: msg.Content})
		agent.Sessions.AddFullMessage(vote.SessionKey, providers.Message{Role: "assistant", Content: reply})
	}

	switch action {
	case "cancel":
		reply := "Đã hủy thao tác lưu ghi chú trên MemoStack."
		recordVoteSession(reply)
		return reply, true
	case "edit":
		if idx < 0 || idx >= len(vote.RelatedNotes) {
			idx = 0
		}
		target := vote.RelatedNotes[idx]
		toolName := findMemoToolName(agent.Tools, "memo_update_note")
		if toolName == "" {
			reply := "⚠️ Hiện chưa kết nối công cụ cập nhật ghi chú trên MemoStack."
			recordVoteSession(reply)
			return reply, true
		}
		agent.Tools.PromoteTools([]string{toolName}, 2)
		args := map[string]any{
			"note_id": target.ID,
		}
		if vote.Account != "" {
			args["account"] = vote.Account
		}
		if vote.ProposedTitle != "" {
			args["title"] = vote.ProposedTitle
		} else if target.Title != "" {
			args["title"] = target.Title
		}
		if strings.TrimSpace(vote.ProposedContent) != "" {
			args["content"] = vote.ProposedContent
		}
		if len(vote.ProposedTags) > 0 {
			args["tags"] = vote.ProposedTags
		}
		res := agent.Tools.ExecuteWithContext(ctx, toolName, args, ch, chatID, nil)
		if res == nil || res.IsError {
			errText := "lỗi không xác định"
			if res != nil && strings.TrimSpace(res.ForLLM) != "" {
				errText = strings.TrimSpace(res.ForLLM)
			}
			reply := fmt.Sprintf("⚠️ Cập nhật ghi chú cũ thất bại: %s", errText)
			recordVoteSession(reply)
			return reply, true
		}
		title := target.Title
		if vote.ProposedTitle != "" {
			title = vote.ProposedTitle
		}
		reply := fmt.Sprintf("✅ Đã **cập nhật** ghi chú có sẵn **%s** trong MemoStack.", title)
		recordVoteSession(reply)
		return reply, true
	case "create":
		toolName := findMemoToolName(agent.Tools, "memo_create_note")
		if toolName == "" {
			reply := "⚠️ Hiện chưa kết nối công cụ tạo ghi chú trên MemoStack."
			recordVoteSession(reply)
			return reply, true
		}
		agent.Tools.PromoteTools([]string{toolName}, 2)
		args := map[string]any{
			"title":        vote.ProposedTitle,
			"content":      vote.ProposedContent,
			"force_create": true,
		}
		if vote.ProposedFolderID != "" {
			args["folder_id"] = vote.ProposedFolderID
		}
		if vote.ProposedColor != "" {
			args["color"] = vote.ProposedColor
		}
		if vote.Account != "" {
			args["account"] = vote.Account
		}
		if len(vote.ProposedTags) > 0 {
			args["tags"] = vote.ProposedTags
		}
		res := agent.Tools.ExecuteWithContext(ctx, toolName, args, ch, chatID, nil)
		if res == nil || res.IsError {
			errText := "lỗi không xác định"
			if res != nil && strings.TrimSpace(res.ForLLM) != "" {
				errText = strings.TrimSpace(res.ForLLM)
			}
			reply := fmt.Sprintf("⚠️ Tạo ghi chú mới thất bại: %s", errText)
			recordVoteSession(reply)
			return reply, true
		}
		reply := fmt.Sprintf("✅ Đã **tạo mới** ghi chú **%s** trong MemoStack.", vote.ProposedTitle)
		recordVoteSession(reply)
		return reply, true
	default:
		return "", false
	}
}
