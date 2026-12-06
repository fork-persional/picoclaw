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
	if !strings.Contains(enriched, "BẮT BUỘC gọi ĐỒNG THỜI") {
		t.Fatalf("expected daily report completeness instruction, got %q", enriched)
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
