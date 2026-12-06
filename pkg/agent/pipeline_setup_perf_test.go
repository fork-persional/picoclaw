package agent

import (
	"context"
	"testing"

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

func TestPrePromoteTurnTools_InteractiveVsSilent(t *testing.T) {
	reg := tools.NewToolRegistry()
	bm25 := tools.NewBM25SearchTool(reg, 25, 5)
	reg.Register(bm25)
	reg.RegisterHidden(&setupDummyHiddenTool{
		name: "mcp_ecosystem_wl_list_audios",
		desc: "List WaveLink audios and YouTube playlist items",
	})
	reg.RegisterHidden(&setupDummyHiddenTool{
		name: "mcp_jira_search_issues",
		desc: "Search Jira issues and sprints",
	})

	// Before pre-promote, hidden tool is not active.
	if _, ok := reg.Get("mcp_ecosystem_wl_list_audios"); ok {
		t.Fatal("expected hidden wavelink tool to start inactive")
	}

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

	// Normal interactive turn pre-promotes WaveLink tool with TTL=25.
	userTS := &turnState{
		channel:     "discord",
		chatID:      "1578771670473248889",
		sessionKey:  "user-session",
		userMessage: "kiểm tra wavelink playlist youtube giúp tôi",
		agent:       &AgentInstance{Tools: reg},
	}
	prePromoteTurnTools(userTS)
	if _, ok := reg.Get("mcp_ecosystem_wl_list_audios"); !ok {
		t.Fatal("expected wavelink hidden tool to be pre-promoted on user turn")
	}
}

func TestInferSlashReportSkills(t *testing.T) {
	got := inferSlashReportSkills("/wl-stats hôm nay", nil)
	if len(got) != 1 || got[0] != "fxz-reports" {
		t.Fatalf("inferSlashReportSkills = %v, want [fxz-reports]", got)
	}
	got2 := inferSlashReportSkills("chào bạn", []string{"custom"})
	if len(got2) != 1 || got2[0] != "custom" {
		t.Fatalf("unexpected skill added for normal chat: %v", got2)
	}
	// Deduplication when already present.
	got3 := inferSlashReportSkills("/check-server", []string{"fxz-reports"})
	if len(got3) != 1 {
		t.Fatalf("expected deduplicated skills, got %v", got3)
	}
}
