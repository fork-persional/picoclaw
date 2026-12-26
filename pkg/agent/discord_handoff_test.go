package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
)

func TestDiscordWorkSessionIdleAndChannelHandoff(t *testing.T) {
	al, _, _, _, cleanup := newTestAgentLoop(t)
	defer cleanup()
	agent := al.registry.GetDefaultAgent()
	inbound := func(chat, content string) bus.InboundMessage {
		return bus.NormalizeInboundMessage(bus.InboundMessage{
			Context: bus.InboundContext{Channel: "discord", ChatID: chat, ChatType: "channel", SpaceID: "guild", SenderID: "owner"},
			Content: content,
		})
	}
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	first := al.assignDiscordSession(inbound("wave", "đồng bộ Truyện audio"), now)
	if first.SessionKey == "" {
		t.Fatal("expected a session key")
	}
	agent.Sessions.AddMessage(first.SessionKey, "user", first.Content)
	agent.Sessions.AddMessage(first.SessionKey, "assistant", "Nguồn đã chọn là Truyện audio của Đức Anh.")
	if err := agent.Sessions.Save(first.SessionKey); err != nil {
		t.Fatal(err)
	}

	last := now.Add(2 * time.Hour)
	continuation := al.assignDiscordSession(inbound("wave", "làm thêm mục này"), last)
	if continuation.SessionKey != first.SessionKey {
		t.Fatal("exactly two hours must keep the same session")
	}
	other := al.assignDiscordSession(inbound("jira", "đồng bộ Truyện audio"), last)
	if other.SessionKey == continuation.SessionKey || discordHandoffForPrompt(agent, other) != "" {
		t.Fatal("a different channel must use separate history")
	}

	// New loop instance has no in-memory continuity state. The channel file remains authoritative.
	restarted := &AgentLoop{registry: al.registry, cfg: al.cfg}
	afterIdle := restarted.assignDiscordSession(inbound("wave", "tra cứu Truyện audio hôm trước"), last.Add(3*24*time.Hour))
	if afterIdle.SessionKey == first.SessionKey || afterIdle.SessionKey == "" {
		t.Fatal("long inactivity must create a new session")
	}
	if got := agent.Sessions.GetHistory(afterIdle.SessionKey); len(got) != 0 {
		t.Fatalf("a new session must not replay the old conversation: %v", got)
	}
	if got := discordHandoffForPrompt(agent, afterIdle); !strings.Contains(got, "Truyện audio của Đức Anh") {
		t.Fatalf("expected archived channel context, got %q", got)
	}
	if got := discordHandoffForPrompt(agent, other); got != "" {
		t.Fatalf("archived WaveLink history leaked to Jira: %q", got)
	}
}

func TestScheduledWaveLinkReplyUsesConfirmedCounters(t *testing.T) {
	if got := scheduledWaveLinkReply(`{"status":"busy","skipped":"busy"}`, false); got != "" {
		t.Fatalf("contention should produce no scheduled notification, got %q", got)
	}
	got := scheduledWaveLinkReply(`{"status":"timed_out","imported_count":4,"pending_remaining":12}`, false)
	for _, text := range []string{"hết thời gian", "Đã nhập **4**", "Đã biết đang chờ **12**"} {
		if !strings.Contains(got, text) {
			t.Fatalf("missing %q in %q", text, got)
		}
	}
	if strings.Contains(got, "chạy nền") || strings.Contains(got, "phút") {
		t.Fatalf("unconfirmed progress in %q", got)
	}
}

func TestDiscordConversationSendsHistoryAndNewRequestToAgent(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = t.TempDir()
	cfg.Agents.Defaults.ModelName = "test-model"
	provider := &recordingProvider{}
	al := NewAgentLoop(cfg, bus.NewMessageBus(), provider)
	send := func(chat, content string) {
		t.Helper()
		msg := bus.NormalizeInboundMessage(bus.InboundMessage{
			Context: bus.InboundContext{Channel: "discord", ChatID: chat, ChatType: "channel", SenderID: "owner"},
			Content: content,
		})
		if _, err := al.processMessage(context.Background(), msg); err != nil {
			t.Fatal(err)
		}
	}
	promptHas := func(text string) bool {
		for _, msg := range provider.lastMessages {
			if strings.Contains(msg.Content, text) {
				return true
			}
		}
		return false
	}

	send("wave", "Mã nội bộ của dự án là ZX-451.")
	send("wave", "Liệt kê tài nguyên đã trao đổi.")
	if !promptHas("ZX-451") || !promptHas("Liệt kê tài nguyên") {
		t.Fatal("same-channel request did not receive both prior history and current message")
	}
	send("jira", "Liệt kê tài nguyên đã trao đổi.")
	if promptHas("ZX-451") {
		t.Fatal("another Discord channel received WaveLink conversation history")
	}
}
