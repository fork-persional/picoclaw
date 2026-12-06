package agent

import (
	"context"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/tools"
)

type sleepReadTool struct {
	name  string
	delay time.Duration
	reply string
}

func (s *sleepReadTool) Name() string        { return s.name }
func (s *sleepReadTool) Description() string { return "sleep read tool" }
func (s *sleepReadTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (s *sleepReadTool) Execute(_ context.Context, _ map[string]any) *tools.ToolResult {
	time.Sleep(s.delay)
	return tools.SilentResult(s.reply)
}

func TestIsParallelSafeReadOnlyTool(t *testing.T) {
	allow := []string{
		"read_file",
		"list_dir",
		"tool_search_tool_bm25",
		"mcp_git-sys_sys_get_vitals",
		"mcp_ecosystem_wl_list_audios",
		"mcp_jarvis_vps_system_snapshot",
		"mcp_jarvis_vps_file_read",
		"mcp_state_state_get_prefs",
		"mcp_jira_jira_search_issues",
	}
	for _, name := range allow {
		if !isParallelSafeReadOnlyTool(name) {
			t.Fatalf("expected %q to be parallel-safe read-only", name)
		}
	}

	deny := []string{
		"write_file",
		"edit_file",
		"mcp_jarvis_vps_exec",
		"mcp_jarvis_vps_manage_unit",
		"mcp_security_sec_verify_root_pin",
		"mcp_ecosystem_yt_sync_now",
		"mcp_ecosystem_wl_import_youtube",
		"mcp_state_state_set_pref",
		"mcp_state_state_learn_memory",
		"mcp_security_discord_remove_bot",
	}
	for _, name := range deny {
		if isParallelSafeReadOnlyTool(name) {
			t.Fatalf("expected %q NOT to be parallel-safe", name)
		}
	}
}

func TestExecuteTools_ParallelReadOnlyPreservesOrderAndReducesLatency(t *testing.T) {
	reg := tools.NewToolRegistry()
	reg.Register(&sleepReadTool{name: "mcp_git-sys_sys_get_vitals", delay: 80 * time.Millisecond, reply: "vitals-ok"})
	reg.Register(&sleepReadTool{name: "mcp_ecosystem_wl_list_audios", delay: 80 * time.Millisecond, reply: "audios-ok"})
	reg.Register(&sleepReadTool{name: "mcp_state_state_get_prefs", delay: 80 * time.Millisecond, reply: "prefs-ok"})

	al := &AgentLoop{
		cfg: &config.Config{},
		bus: bus.NewMessageBus(),
	}
	p := NewPipeline(al)

	sessMgr := session.NewSessionManager(t.TempDir())
	agent := &AgentInstance{
		ID:       "main",
		Tools:    reg,
		Sessions: sessMgr,
	}
	ts := &turnState{
		agent:      agent,
		channel:    "discord",
		chatID:     "123",
		sessionKey: "sk-parallel",
		opts:       processOptions{NoHistory: true},
	}
	exec := newTurnExecution(agent, ts.opts, nil, "", []providers.Message{{Role: "user", Content: "check"}})
	exec.normalizedToolCalls = []providers.ToolCall{
		{ID: "call-1", Name: "mcp_git-sys_sys_get_vitals"},
		{ID: "call-2", Name: "mcp_ecosystem_wl_list_audios"},
		{ID: "call-3", Name: "mcp_state_state_get_prefs"},
	}

	start := time.Now()
	ctrl := p.ExecuteTools(context.Background(), context.Background(), ts, exec, 1)
	elapsed := time.Since(start)

	if ctrl != ToolControlBreak && ctrl != ToolControlContinue {
		t.Fatalf("unexpected ctrl: %v", ctrl)
	}
	if elapsed >= 200*time.Millisecond {
		t.Fatalf("expected concurrent execution (<200ms), got %v", elapsed)
	}

	// Verify exact deterministic order of tool messages appended after initial user message.
	if len(exec.messages) != 4 {
		t.Fatalf("len(exec.messages) = %d, want 4", len(exec.messages))
	}
	want := []struct {
		id      string
		content string
	}{
		{"call-1", "vitals-ok"},
		{"call-2", "audios-ok"},
		{"call-3", "prefs-ok"},
	}
	for i, w := range want {
		msg := exec.messages[i+1]
		if msg.Role != "tool" || msg.ToolCallID != w.id || msg.Content != w.content {
			t.Fatalf("msg[%d] = (%s, %s, %q), want (tool, %s, %q)", i+1, msg.Role, msg.ToolCallID, msg.Content, w.id, w.content)
		}
	}
}
