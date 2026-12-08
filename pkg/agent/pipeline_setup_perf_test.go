package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/tools"
)

type setupDummyHiddenTool struct {
	name string
	desc string
}

func (d *setupDummyHiddenTool) Name() string        { return d.name }
func (d *setupDummyHiddenTool) Description() string { return d.desc }
func (d *setupDummyHiddenTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (d *setupDummyHiddenTool) Execute(_ context.Context, _ map[string]any) *tools.ToolResult {
	return tools.SilentResult("ok")
}

func TestPrePromoteTurnTools_InteractiveVsSilentAndDailyReport(t *testing.T) {
	reg := tools.NewToolRegistry()
	bm25 := tools.NewBM25SearchTool(reg, 25, 5)
	reg.Register(bm25)
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_ecosystem_wl_list_audios", desc: "List WaveLink audios"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_ecosystem_wl_get_stats", desc: "Get WaveLink stats"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_jira_search_issues", desc: "Search Jira issues"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_lark_list_records", desc: "List Lark records"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_ecosystem_router_list_quota", desc: "Check 9Router quota"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_ecosystem_memo_list_notes", desc: "List MemoStack notes"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_jarvis_weather_check", desc: "Check weather forecast"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_jarvis_vps_system_snapshot", desc: "Get VPS snapshot"})

	// Silent heartbeat / cron turn must NOT pre-promote.
	for _, sk := range []string{"heartbeat", "agent:cron-daily"} {
		silentTS := &turnState{
			channel:     "discord",
			chatID:      "123",
			sessionKey:  sk,
			userMessage: "check wavelink audio",
			agent:       &AgentInstance{Tools: reg},
		}
		prePromoteTurnTools(silentTS)
		if _, ok := reg.Get("mcp_ecosystem_wl_list_audios"); ok {
			t.Fatalf("silent turn (%s) should not pre-promote hidden tools", sk)
		}
	}

	// Natural Vietnamese daily report prompt unlocks ALL report MCP tools before Iteration 1.
	dailyTS := &turnState{
		channel:     "discord",
		chatID:      "1578719025687433308",
		sessionKey:  "user-daily",
		userMessage: "cho repot chiều nay",
		agent:       &AgentInstance{Tools: reg},
	}
	prePromoteTurnTools(dailyTS)
	for _, wantTool := range []string{
		"mcp_jira_search_issues",
		"mcp_lark_list_records",
		"mcp_ecosystem_router_list_quota",
		"mcp_ecosystem_wl_get_stats",
		"mcp_ecosystem_memo_list_notes",
		"mcp_jarvis_weather_check",
		"mcp_jarvis_vps_system_snapshot",
	} {
		if _, ok := reg.Get(wantTool); !ok {
			t.Fatalf("expected %q to be pre-promoted on daily report prompt", wantTool)
		}
	}
}

func TestInferSlashReportSkills_NaturalReportAndPolicyChannel(t *testing.T) {
	policyFile := filepath.Join(t.TempDir(), "discord-policy.json")
	if err := os.WriteFile(policyFile, []byte(`{"protected_channels":{"1578719025687433308":"#daily-report"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FXZ_DISCORD_POLICY_FILE", policyFile)

	for _, tc := range []struct {
		chatID string
		msg    string
		want   bool
	}{
		{"1578719025687433308", "cho repot chiều nay", true},
		{"999999999999999999", "/wl-stats hôm nay", true},
		{"1578719025687433308", "tình hình chiều nay thế nào", true},
		{"999999999999999999", "chào bạn", false},
	} {
		got := inferSlashReportSkills(tc.chatID, tc.msg, nil)
		hasSkill := len(got) == 1 && got[0] == "fxz-reports"
		if hasSkill != tc.want {
			t.Fatalf("chatID=%s msg=%q got=%v wantSkill=%v", tc.chatID, tc.msg, got, tc.want)
		}
	}

	enriched := enrichUserMessageForIntent("1578719025687433308", "cho repot chiều nay")
	if !strings.Contains(enriched, "MEMORY.md") {
		t.Fatalf("expected daily report instruction to prioritize MEMORY.md, got %q", enriched)
	}
	if strings.Contains(enriched, "WaveLink/MemoStack") || strings.Contains(enriched, "thông số VPS + tunnels") {
		t.Fatalf("daily report instruction must not hardcode override sections, got %q", enriched)
	}
}

func TestMemoryLearningIntent_NotHijackedByDailyReport(t *testing.T) {
	reg := tools.NewToolRegistry()
	bm25 := tools.NewBM25SearchTool(reg, 25, 5)
	reg.Register(bm25)
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_fxz_state_learn_memory", desc: "Learn preference and sync MEMORY.md"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_fxz_state_list_memories", desc: "List learned memories"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_fxz_state_forget_memory", desc: "Forget learned memory"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_fxz_vps_system_snapshot", desc: "Get VPS snapshot"})

	msg := "Lưu lại daily report không cần thông tin server, các hạ tầng như wavelink, memostack, không cần sức khỏe server. Chỉ cần thời tiết, công việc, lịch, các MCP về jira lark."
	lower := strings.ToLower(msg)
	if !isMemoryLearningIntent(lower) {
		t.Fatalf("expected memory learning intent for %q", msg)
	}
	if isDailyReportIntent("1578719025687433308", lower) {
		t.Fatalf("memory learning message must NOT be hijacked by isDailyReportIntent")
	}

	ts := &turnState{
		channel:     "discord",
		chatID:      "1578719025687433308",
		sessionKey:  "user-learn",
		userMessage: msg,
		agent:       &AgentInstance{Tools: reg},
	}
	prePromoteTurnTools(ts)
	if _, ok := reg.Get("mcp_fxz_state_learn_memory"); !ok {
		t.Fatalf("expected mcp_fxz_state_learn_memory to be pre-promoted on learning intent")
	}
	if _, ok := reg.Get("mcp_fxz_vps_system_snapshot"); ok {
		t.Fatalf("unexpected vps snapshot pre-promotion on learning intent")
	}

	enriched := enrichUserMessageForIntent("1578719025687433308", msg)
	if !strings.Contains(enriched, "state_learn_memory") {
		t.Fatalf("expected learning directive requiring state_learn_memory, got %q", enriched)
	}
	if !requiresPrimaryModel(msg) {
		t.Fatalf("expected memory learning message to require primary model")
	}
	if !requiresPrimaryModel("/morning") {
		t.Fatalf("expected /morning slash command to require primary model")
	}
	if requiresPrimaryModel("chào bạn hôm nay thế nào") {
		t.Fatalf("simple chat greeting should still allow light model routing")
	}
}

func TestScopeInteractiveHistory_FreshVsFollowUp(t *testing.T) {
	history := []providers.Message{
		{Role: "user", Content: "cập nhật mới nhất là gì"},
		{Role: "assistant", Content: "Xin lỗi về câu trước..."},
		{Role: "user", Content: "hỏi cái khác"},
		{Role: "assistant", Content: "Đây là câu trả lời khác"},
		{Role: "tool", ToolCallID: "t1", Content: "tool output"},
		{Role: "user", Content: "tin tiếp"},
		{Role: "assistant", Content: "trả lời tiếp"},
	}

	// 1. Fresh standalone question on Discord drops stale history & summary cleanly.
	freshTS := &turnState{
		channel:     "discord",
		chatID:      "1578771673031774328",
		sessionKey:  "sk-discord",
		userMessage: "cho tôi liệt kê thông tin về thư mục phone và các note liên quan",
	}
	got, cleared := scopeInteractiveHistory(freshTS, history)
	if !cleared || len(got) != 0 {
		t.Fatalf("expected fresh standalone turn to clear history, got len=%d cleared=%v", len(got), cleared)
	}

	// 2. Follow-up question keeps recent bounded slice without orphan tool message at start.
	followTS := &turnState{
		channel:     "discord",
		chatID:      "1578771673031774328",
		sessionKey:  "sk-discord",
		userMessage: "chi tiết hơn về cái đó đi",
	}
	gotFollow, clearedFollow := scopeInteractiveHistory(followTS, history)
	if !clearedFollow || len(gotFollow) == 0 || len(gotFollow) > 4 || gotFollow[0].Role == "tool" {
		t.Fatalf("unexpected follow-up slice: len=%d cleared=%v firstRole=%v", len(gotFollow), clearedFollow, gotFollow)
	}

	// 3. Explicit Discord reply preserves follow-up context.
	replyTS := &turnState{
		channel:     "discord",
		chatID:      "1578771673031774328",
		sessionKey:  "sk-discord",
		userMessage: "giải thích thêm",
		opts:        processOptions{Dispatch: DispatchRequest{InboundContext: &bus.InboundContext{ReplyToMessageID: "msg-99"}}},
	}
	gotReply, clearedReply := scopeInteractiveHistory(replyTS, history)
	if !clearedReply || len(gotReply) == 0 {
		t.Fatalf("expected Discord reply to keep recent context, got len=%d cleared=%v", len(gotReply), clearedReply)
	}

	// 4. Non-Discord internal channels are left untouched.
	cliTS := &turnState{channel: "cli", chatID: "local", sessionKey: "sk-cli", userMessage: "liệt kê"}
	gotCLI, clearedCLI := scopeInteractiveHistory(cliTS, history)
	if clearedCLI || len(gotCLI) != len(history) {
		t.Fatalf("expected non-discord channel untouched, got len=%d cleared=%v", len(gotCLI), clearedCLI)
	}
}

func TestLarkChannel_NaturalChatWithoutDailyReport(t *testing.T) {
	reg := tools.NewToolRegistry()
	bm25 := tools.NewBM25SearchTool(reg, 25, 5)
	reg.Register(bm25)
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_fxz_vps_system_snapshot", desc: "Get VPS snapshot"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_fxz_wl_get_stats", desc: "Get WaveLink stats"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_fxz_state_learn_memory", desc: "Learn durable user rule"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_fxz_gcal_list_events", desc: "List Google Calendar events"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_fxz_lark_get_study_schedule", desc: "Get Lark study schedule"})

	// 1. Casual natural-language query on Lark gets full-answer MCP directive and no daily report prompts.
	casual := enrichLarkNaturalChatMessage("hôm nay tình hình công việc thế nào")
	if !strings.Contains(casual, "Kênh Lark dùng cho hỏi đáp") || !strings.Contains(casual, "KHÔNG tự động xuất báo cáo ngày") {
		t.Fatalf("expected Lark natural-chat hint, got %q", casual)
	}
	if strings.Contains(casual, "BẮT BUỘC gọi công cụ state_learn_memory") {
		t.Fatalf("casual message should not force memory learning")
	}

	// 2. Learning rule from Lark still enforces state_learn_memory.
	learn := enrichLarkNaturalChatMessage("lưu lại tôi thích trả lời ngắn gọn")
	if !strings.Contains(learn, "state_learn_memory") {
		t.Fatalf("expected learning intent from Lark to enforce state_learn_memory, got %q", learn)
	}

	// 3. Natural schedule question on Lark pre-promotes calendar/study tools and forces primary model.
	schedTS := &turnState{
		channel:     "feishu",
		chatID:      "oc_chat_1",
		sessionKey:  "lark-schedule",
		userMessage: "Cho lịch ngày hôm nay buổi tối",
		agent:       &AgentInstance{Tools: reg},
	}
	prePromoteTurnTools(schedTS)
	if _, ok := reg.Get("mcp_fxz_gcal_list_events"); !ok {
		t.Fatalf("expected mcp_fxz_gcal_list_events pre-promoted for natural Lark schedule query")
	}
	if _, ok := reg.Get("mcp_fxz_lark_get_study_schedule"); !ok {
		t.Fatalf("expected mcp_fxz_lark_get_study_schedule pre-promoted for natural Lark schedule query")
	}
	if _, ok := reg.Get("mcp_fxz_vps_system_snapshot"); ok {
		t.Fatalf("Lark schedule turn must not pre-promote Discord VPS snapshot")
	}
	if !requiresPrimaryModel("Cho lịch ngày hôm nay buổi tối") {
		t.Fatalf("natural MCP schedule query should require primary model")
	}
	if requiresPrimaryModel("Chào bạn") {
		t.Fatalf("simple greeting should keep using light model")
	}

	// 4. Report-worded casual query on Lark STILL skips Discord daily report batch promotion.
	ts := &turnState{
		channel:     "feishu",
		chatID:      "oc_chat_1",
		sessionKey:  "lark-casual",
		userMessage: "hôm nay báo cáo thế nào",
		agent:       &AgentInstance{Tools: reg},
	}
	prePromoteTurnTools(ts)
	if _, ok := reg.Get("mcp_fxz_vps_system_snapshot"); ok {
		t.Fatalf("Lark casual turn should not pre-promote Discord daily report vps_system_snapshot")
	}
	if _, ok := reg.Get("mcp_fxz_wl_get_stats"); ok {
		t.Fatalf("Lark casual turn should not pre-promote WaveLink report stats")
	}
}

func TestSlackChannel_NaturalChatWithoutDailyReport(t *testing.T) {
	reg := tools.NewToolRegistry()
	bm25 := tools.NewBM25SearchTool(reg, 25, 5)
	reg.Register(bm25)
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_fxz_vps_system_snapshot", desc: "Get VPS snapshot"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_fxz_gcal_list_events", desc: "List Google Calendar events"})
	reg.RegisterHidden(&setupDummyHiddenTool{name: "mcp_fxz_jira_get_my_issues", desc: "List Jira issues"})

	msg := enrichNaturalChatMessage("slack", "Hôm nay có lịch và công việc Jira nào không?")
	if !strings.Contains(msg, "Kênh Slack dùng cho hỏi đáp") || !strings.Contains(msg, "KHÔNG tự động xuất báo cáo ngày") {
		t.Fatalf("expected Slack natural-chat directive, got %q", msg)
	}

	schedTS := &turnState{
		channel:     "slack",
		chatID:      "D012345",
		sessionKey:  "slack-dm",
		userMessage: "Cho lịch ngày hôm nay và Jira",
		agent:       &AgentInstance{Tools: reg},
	}
	prePromoteTurnTools(schedTS)
	if _, ok := reg.Get("mcp_fxz_gcal_list_events"); !ok {
		t.Fatalf("expected Google Calendar tool pre-promoted on Slack natural chat")
	}
	if _, ok := reg.Get("mcp_fxz_jira_get_my_issues"); !ok {
		t.Fatalf("expected Jira tool pre-promoted on Slack natural chat")
	}
	if _, ok := reg.Get("mcp_fxz_vps_system_snapshot"); ok {
		t.Fatalf("Slack casual query must not pre-promote Discord VPS snapshot")
	}
}

func TestMemoFolderAndEditToolPromotionAndGuardrails(t *testing.T) {
	reg := tools.NewToolRegistry()
	bm25 := tools.NewBM25SearchTool(reg, 25, 5)
	reg.Register(bm25)
	for _, name := range []string{
		"mcp_fxz_memo_list_notes",
		"mcp_fxz_memo_search_notes",
		"mcp_fxz_memo_get_note",
		"mcp_fxz_memo_update_note",
		"mcp_fxz_memo_delete_note",
		"mcp_fxz_memo_restore_note",
		"mcp_fxz_memo_list_folders",
		"mcp_fxz_memo_create_folder",
		"mcp_fxz_memo_update_folder",
		"mcp_fxz_memo_delete_folder",
		"mcp_fxz_memo_move_notes",
		"mcp_fxz_state_search_notes",
	} {
		reg.RegisterHidden(&setupDummyHiddenTool{name: name, desc: "MemoStack tool " + name})
	}

	// Even when both edit intent and folder intent appear together, folder CRUD tools must be promoted.
	ts := &turnState{
		channel:     "discord",
		chatID:      "999999999999999999",
		sessionKey:  "sk-memo-folder",
		userMessage: "Tra cứu và sửa note rồi tạo thư mục chung cho các note vào folder đó",
		agent:       &AgentInstance{Tools: reg},
	}
	prePromoteTurnTools(ts)
	for _, want := range []string{
		"mcp_fxz_memo_create_folder",
		"mcp_fxz_memo_update_folder",
		"mcp_fxz_memo_delete_folder",
		"mcp_fxz_memo_move_notes",
		"mcp_fxz_memo_update_note",
	} {
		if _, ok := reg.Get(want); !ok {
			t.Fatalf("expected %s to be pre-promoted on edit+folder MemoStack request", want)
		}
	}

	// Folder-vs-tag, content-preservation, and honesty guidance must apply across Discord, Slack, and Lark.
	prompt := "Tra cứu các note về WaveLink rồi tạo 1 thư mục chung cho vào đó"
	for _, got := range []string{
		enrichUserMessageForIntent("999999999999999999", prompt),
		enrichNaturalChatMessage("slack", prompt),
		enrichNaturalChatMessage("feishu", prompt),
	} {
		if !strings.Contains(got, "memo_create_folder") || !strings.Contains(got, "memo_move_notes") {
			t.Fatalf("expected folder tool instructions in enriched prompt, got %q", got)
		}
		if !strings.Contains(got, "TUYỆT ĐỐI KHÔNG gắn tags để giả làm thư mục") {
			t.Fatalf("expected folder != tag guardrail in enriched prompt, got %q", got)
		}
	}
}
