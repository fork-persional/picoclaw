package discord

import (
	"context"
	"strings"
	"testing"
	"unicode"

	runtimeevents "github.com/sipeed/picoclaw/pkg/events"
)

func containsUnicodeEmoji(s string) bool {
	for _, r := range s {
		if r > 0x1F000 && unicode.IsSymbol(r) {
			return true
		}
	}
	return false
}

func TestFriendlyToolPhaseAndNoEmoji(t *testing.T) {
	cases := []struct {
		tool    string
		wantSub string
	}{
		{"tool_search_tool_bm25", "tìm công cụ"},
		{"mcp_jarvis_vps_exec", "VPS"},
		{"mcp_security_sec_verify_root_pin", "bảo mật"},
		{"mcp_jarvis_web_search", "Internet"},
		{"mcp_jarvis_gmail_read", "Gmail"},
		{"mcp_jira_jira_get_my_issues", "Jira"},
		{"mcp_ecosystem_wl_import_youtube", "WaveLink"},
		{"mcp_ecosystem_router_get_quota", "9Router-Go"},
		{"read_file", "mẫu định dạng"},
	}

	for _, tc := range cases {
		title, desc := friendlyToolPhase("Chronos", tc.tool)
		if !strings.HasPrefix(title, "Chronos ") {
			t.Errorf("tool %q title %q missing bot nickname prefix", tc.tool, title)
		}
		if !strings.Contains(title, tc.wantSub) {
			t.Errorf("tool %q title = %q, want substring %q", tc.tool, title, tc.wantSub)
		}
		if containsUnicodeEmoji(title) || containsUnicodeEmoji(desc) {
			t.Errorf("tool %q status contains forbidden Unicode emoji", tc.tool)
		}
		emb := buildStatusEmbed("Chronos", title, desc)
		if emb.Color != statusEmbedColor {
			t.Errorf("embed color = %#x, want %#x", emb.Color, statusEmbedColor)
		}
	}
}

func TestIsInteractiveDiscordEventFiltersBackgroundTurns(t *testing.T) {
	if !isInteractiveDiscordEvent(runtimeevents.Event{
		Scope: runtimeevents.Scope{
			Channel:    "discord",
			ChatID:     "12345",
			SenderID:   "833694103602331688",
			SessionKey: "sk_user",
		},
	}, "99999") {
		t.Fatal("expected normal discord event to be interactive")
	}

	ignored := []runtimeevents.Scope{
		{Channel: "discord", ChatID: "99999", SenderID: "833"},                // transcript channel
		{Channel: "discord", ChatID: "12345", SenderID: "heartbeat"},          // heartbeat
		{Channel: "discord", ChatID: "12345", SenderID: "cron"},               // cron sender
		{Channel: "discord", ChatID: "12345", SessionKey: "agent:cron-daily"}, // cron session
		{Channel: "discord", ChatID: "12345", SessionKey: "voice:1578934659"}, // voice action bridge
		{Channel: "cli", ChatID: "direct", SenderID: "owner"},                 // non-discord
	}
	for i, sc := range ignored {
		if isInteractiveDiscordEvent(runtimeevents.Event{Scope: sc}, "99999") {
			t.Errorf("case %d (%+v) should have been ignored", i, sc)
		}
	}
}

func TestBotDisplayNameUsesCacheFallback(t *testing.T) {
	ch := &DiscordChannel{
		guildNickCache: map[string]string{
			"g1": "Chronos",
		},
	}
	if got := ch.botDisplayName("g1"); got != "Chronos" {
		t.Fatalf("botDisplayName(g1) = %q, want Chronos", got)
	}
	if got := ch.botDisplayName("g2"); got != defaultBotLabel {
		t.Fatalf("botDisplayName(g2) = %q, want %q", got, defaultBotLabel)
	}
}

func TestDecodeEventInfoAndCancel(t *testing.T) {
	p, iter := decodeEventInfo(runtimeevents.Event{
		Attrs: map[string]any{"iteration": 3},
		Payload: struct {
			Tool       string
			ContentLen int
			ToolCalls  int
		}{Tool: "mcp_jarvis_web_search", ContentLen: 42, ToolCalls: 0},
	})
	if iter != 3 || p.Tool != "mcp_jarvis_web_search" || p.ContentLen != 42 {
		t.Fatalf("unexpected decoded payload: %+v iter=%d", p, iter)
	}
	_ = context.Background()
}

func TestDismissStatusMessageConsumesReplyOnce(t *testing.T) {
	ch := &DiscordChannel{
		statusStates: map[string]*chatStatusState{
			"chan-1": {
				turnID:       "turn-1",
				replyToMsgID: "msg-user-123",
			},
		},
	}

	first := ch.dismissStatusMessage(context.Background(), "chan-1")
	if first != "msg-user-123" {
		t.Fatalf("first dismissStatusMessage = %q, want %q", first, "msg-user-123")
	}
	second := ch.dismissStatusMessage(context.Background(), "chan-1")
	if second != "" {
		t.Fatalf("second dismissStatusMessage (chunk 2+) = %q, want empty", second)
	}

	st := ch.statusStates["chan-1"]
	if !st.finalized || st.replyToMsgID != "" {
		t.Fatalf("unexpected status state after dismiss: %+v", st)
	}
}
