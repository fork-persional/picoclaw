package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/tools"
)

type stubMemoTool struct {
	name     string
	mu       sync.Mutex
	calls    []map[string]any
	resultFn func(args map[string]any) *tools.ToolResult
}

func (t *stubMemoTool) Name() string        { return t.name }
func (t *stubMemoTool) Description() string { return "stub " + t.name }
func (t *stubMemoTool) Parameters() map[string]any {
	return map[string]any{"type": "object"}
}
func (t *stubMemoTool) Execute(_ context.Context, args map[string]any) *tools.ToolResult {
	t.mu.Lock()
	cp := make(map[string]any, len(args))
	for k, v := range args {
		cp[k] = v
	}
	t.calls = append(t.calls, cp)
	t.mu.Unlock()
	if t.resultFn != nil {
		return t.resultFn(args)
	}
	return tools.SilentResult(`{"ok":true}`)
}

func TestIsMemoEditIntent(t *testing.T) {
	positives := []string{
		"sửa note cũ giúp tôi thành thùng rác màu đỏ",
		"Sửa lại ghi chú trang chủ LMS",
		"Cập nhật note hôm qua",
		"Sửa lại là hiển thị 3 icon thay cho chữ xoá, ẩn, chỉnh sửa",
		"update note icon ui",
		"gộp các note wavelink về 1 vì hiện tại nó đang trùng nhau",
		"hợp nhất ghi chú memostack",
	}
	for _, msg := range positives {
		if !isMemoEditIntent(msg) {
			t.Errorf("expected isMemoEditIntent(%q) = true", msg)
		}
	}

	negatives := []string{
		"Tạo ghi chú mới về cuộc họp sáng nay",
		"Tạo folder chung cho các note WaveLink",
		"Lưu lại quy tắc daily report không cần server",
		"Hôm nay lịch học gì vậy?",
	}
	for _, msg := range negatives {
		if isMemoEditIntent(msg) {
			t.Errorf("expected isMemoEditIntent(%q) = false", msg)
		}
	}
}

func TestIsMemoFolderIntent(t *testing.T) {
	positives := []string{
		"Tra cứu các note liên quan rồi tạo 1 thư mục chung cho chúng",
		"Tạo folder WaveLink và cho các note vào đó",
		"Gom các ghi chú về NodePilot vào folder mới",
		"Sửa lại tên rồi xếp vào thư mục chung",
	}
	for _, msg := range positives {
		if !isMemoFolderIntent(msg) {
			t.Errorf("expected isMemoFolderIntent(%q) = true", msg)
		}
	}

	negatives := []string{
		"Xóa folder /opt/tmp trên VPS giúp tôi",
		"Kiểm tra repo git folder src/ có gì",
		"Lưu lại quy tắc daily report không cần folder",
		"Hôm nay thời tiết thế nào?",
	}
	for _, msg := range negatives {
		if isMemoFolderIntent(msg) {
			t.Errorf("expected isMemoFolderIntent(%q) = false", msg)
		}
	}
}

func newTestAgentLoopForMemoVote(t *testing.T, createTool, updateTool *stubMemoTool) (*AgentLoop, *bus.MessageBus) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = t.TempDir()
	msgBus := bus.NewMessageBus()
	al := NewAgentLoop(cfg, msgBus, &recordingProvider{})
	if createTool != nil {
		al.RegisterTool(createTool)
	}
	if updateTool != nil {
		al.RegisterTool(updateTool)
	}
	return al, msgBus
}

func sampleNeedsConfirmationJSON() string {
	b, _ := json.Marshal(map[string]any{
		"status":  "needs_confirmation",
		"created": false,
		"account": "main",
		"related_notes": []map[string]any{
			{
				"id":         "note_abc123",
				"title":      "Icon xóa ẩn chỉnh sửa",
				"updated_at": "2026-12-08T00:00:00Z",
				"preview":    "Hiển thị 3 icon cho card trang chủ",
			},
		},
		"proposed": map[string]any{
			"account":   "main",
			"title":     "Icon thùng rác đỏ",
			"content":   "Hiển thị 3 icon thùng rác đỏ",
			"tags":      []string{"ui"},
			"folder_id": "6b1a17d3f1ed8f448da3edf9",
			"color":     "#abcdef",
		},
	})
	return string(b)
}

func TestMemoVote_EditChoiceUpdatesExistingNote(t *testing.T) {
	createTool := &stubMemoTool{name: "mcp_fxz_memo_create_note"}
	updateTool := &stubMemoTool{name: "mcp_fxz_memo_update_note"}
	al, _ := newTestAgentLoopForMemoVote(t, createTool, updateTool)
	defer al.Close()

	agent := al.GetRegistry().GetDefaultAgent()
	ts := &turnState{
		agent:      agent,
		channel:    "feishu",
		chatID:     "oc_test_1",
		sessionKey: "sk_test",
		opts: processOptions{
			SenderID: "2bb9c9a9",
		},
	}

	prompt, intercepted := al.registerPendingMemoVote(ts, sampleNeedsConfirmationJSON())
	if !intercepted || !strings.Contains(prompt, "5 phút") || !strings.Contains(prompt, "Icon xóa ẩn chỉnh sửa") {
		t.Fatalf("expected intercepted vote prompt, got intercepted=%v prompt=%q", intercepted, prompt)
	}

	resp, handled := al.tryHandlePendingMemoVote(context.Background(), bus.InboundMessage{
		Context: bus.InboundContext{
			Channel:  "feishu",
			ChatID:   "oc_test_1",
			SenderID: "2bb9c9a9",
		},
		Content: "1",
	}, agent)
	if !handled || !strings.Contains(resp, "cập nhật") {
		t.Fatalf("expected vote edit handling confirmation, got handled=%v resp=%q", handled, resp)
	}

	if len(createTool.calls) != 0 {
		t.Fatalf("expected memo_create_note NOT to be called, got %d calls", len(createTool.calls))
	}
	if len(updateTool.calls) != 1 || updateTool.calls[0]["note_id"] != "note_abc123" {
		t.Fatalf("expected 1 memo_update_note call on note_abc123, got %+v", updateTool.calls)
	}
}

func TestMemoVote_CreateChoiceForcesCreate(t *testing.T) {
	createTool := &stubMemoTool{name: "mcp_fxz_memo_create_note"}
	updateTool := &stubMemoTool{name: "mcp_fxz_memo_update_note"}
	al, _ := newTestAgentLoopForMemoVote(t, createTool, updateTool)
	defer al.Close()

	agent := al.GetRegistry().GetDefaultAgent()
	ts := &turnState{
		agent:      agent,
		channel:    "feishu",
		chatID:     "oc_test_2",
		sessionKey: "sk_test_2",
		opts: processOptions{
			SenderID: "2bb9c9a9",
		},
	}
	_, intercepted := al.registerPendingMemoVote(ts, sampleNeedsConfirmationJSON())
	if !intercepted {
		t.Fatal("expected vote registration")
	}

	resp, handled := al.tryHandlePendingMemoVote(context.Background(), bus.InboundMessage{
		Context: bus.InboundContext{
			Channel:  "feishu",
			ChatID:   "oc_test_2",
			SenderID: "2bb9c9a9",
		},
		Content: "tạo",
	}, agent)
	if !handled || !strings.Contains(resp, "tạo mới") {
		t.Fatalf("expected vote create confirmation, got handled=%v resp=%q", handled, resp)
	}
	if len(createTool.calls) != 1 || createTool.calls[0]["force_create"] != true {
		t.Fatalf("expected 1 force_create=true call, got %+v", createTool.calls)
	}
	if createTool.calls[0]["folder_id"] != "6b1a17d3f1ed8f448da3edf9" || createTool.calls[0]["color"] != "#abcdef" {
		t.Fatalf("create confirmation lost the target folder or color: %+v", createTool.calls[0])
	}
	if len(updateTool.calls) != 0 {
		t.Fatalf("expected 0 update calls, got %+v", updateTool.calls)
	}
}

func TestMemoVote_TimeoutFailsAfterDeadline(t *testing.T) {
	origDur := memoVoteDuration
	memoVoteDuration = 40 * time.Millisecond
	t.Cleanup(func() { memoVoteDuration = origDur })

	createTool := &stubMemoTool{name: "mcp_fxz_memo_create_note"}
	updateTool := &stubMemoTool{name: "mcp_fxz_memo_update_note"}
	al, msgBus := newTestAgentLoopForMemoVote(t, createTool, updateTool)
	defer al.Close()

	agent := al.GetRegistry().GetDefaultAgent()
	ts := &turnState{
		agent:      agent,
		channel:    "feishu",
		chatID:     "oc_timeout",
		sessionKey: "sk_timeout",
		opts: processOptions{
			SenderID: "2bb9c9a9",
		},
	}
	_, intercepted := al.registerPendingMemoVote(ts, sampleNeedsConfirmationJSON())
	if !intercepted {
		t.Fatal("expected vote registration")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var out bus.OutboundMessage
	select {
	case out = <-msgBus.OutboundChan():
	case <-ctx.Done():
		t.Fatalf("expected outbound timeout failure message on bus")
	}
	if out.Channel != "feishu" || out.ChatID != "oc_timeout" || !strings.Contains(out.Content, "thất bại") || !strings.Contains(out.Content, "5 phút") {
		t.Fatalf("unexpected timeout failure message: %+v", out)
	}
}

func TestMemoVote_DiscordPublishesOneShotInteractiveCardMetadata(t *testing.T) {
	createTool := &stubMemoTool{name: "mcp_fxz_memo_create_note"}
	updateTool := &stubMemoTool{name: "mcp_fxz_memo_update_note"}
	al, msgBus := newTestAgentLoopForMemoVote(t, createTool, updateTool)
	defer al.Close()

	agent := al.GetRegistry().GetDefaultAgent()
	ts := &turnState{
		agent:      agent,
		channel:    "discord",
		chatID:     "discord-chan-1",
		sessionKey: "sk_discord_1",
		opts: processOptions{
			SenderID: "owner-1",
		},
	}
	prompt, intercepted := al.registerPendingMemoVote(ts, sampleNeedsConfirmationJSON())
	if !intercepted {
		t.Fatal("expected vote registration for discord")
	}

	al.PublishResponseIfNeeded(context.Background(), "discord", "discord-chan-1", "sk_discord_1", prompt)
	out := <-msgBus.OutboundChan()
	rawCard := out.Context.Raw["discord_memo_vote"]
	if rawCard == "" || !strings.Contains(rawCard, "Icon xóa ẩn chỉnh sửa") || !strings.Contains(rawCard, "Icon thùng rác đỏ") {
		t.Fatalf("expected discord_memo_vote UI card metadata on first publish, got %q", rawCard)
	}
	if strings.Contains(rawCard, "note_abc123") {
		t.Fatalf("discord_memo_vote metadata must not expose raw DB note ID: %q", rawCard)
	}

	// Second publish in same channel must NOT re-attach the one-shot vote card metadata.
	al.PublishResponseIfNeeded(context.Background(), "discord", "discord-chan-1", "sk_discord_1", "Tin nhắn tiếp theo")
	out2 := <-msgBus.OutboundChan()
	if out2.Context.Raw["discord_memo_vote"] != "" {
		t.Fatalf("expected one-shot consumption of discord_memo_vote, got %q", out2.Context.Raw["discord_memo_vote"])
	}
}

// Compile check ensuring providers import stays exercised if extended.
var _ = providers.Message{}
