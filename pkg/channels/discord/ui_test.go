package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
)

func assertDiscordComponentsValid(t *testing.T, contextName string, rows []discordgo.MessageComponent) {
	t.Helper()
	if len(rows) > 5 {
		t.Fatalf("%s: exceeds 5 ActionRows (got %d)", contextName, len(rows))
	}
	seenIDs := make(map[string]bool)
	for rowIdx, rowComp := range rows {
		ar, ok := rowComp.(discordgo.ActionsRow)
		if !ok {
			t.Fatalf("%s row %d: expected ActionsRow, got %T", contextName, rowIdx, rowComp)
		}
		if len(ar.Components) == 0 || len(ar.Components) > 5 {
			t.Fatalf("%s row %d: invalid component count %d", contextName, rowIdx, len(ar.Components))
		}
		for compIdx, comp := range ar.Components {
			switch item := comp.(type) {
			case discordgo.Button:
				if n := utf8.RuneCountInString(item.Label); n < 1 || n > 80 {
					t.Fatalf("%s row %d btn %d: label rune len %d out of [1,80]: %q", contextName, rowIdx, compIdx, n, item.Label)
				}
				if item.Style == discordgo.LinkButton {
					if len(item.URL) == 0 || len(item.URL) > 512 {
						t.Fatalf("%s row %d btn %d: link URL invalid: %q", contextName, rowIdx, compIdx, item.URL)
					}
					if item.CustomID != "" {
						t.Fatalf("%s row %d btn %d: link button must not set CustomID", contextName, rowIdx, compIdx)
					}
				} else {
					if len(item.CustomID) == 0 || len(item.CustomID) > 100 {
						t.Fatalf("%s row %d btn %d: custom_id len %d out of [1,100]: %q", contextName, rowIdx, compIdx, len(item.CustomID), item.CustomID)
					}
					if seenIDs[item.CustomID] {
						t.Fatalf("%s: duplicate component CustomID %q", contextName, item.CustomID)
					}
					seenIDs[item.CustomID] = true
				}
			case discordgo.SelectMenu:
				if len(item.CustomID) == 0 || len(item.CustomID) > 100 {
					t.Fatalf("%s row %d select: custom_id len %d out of [1,100]", contextName, rowIdx, len(item.CustomID))
				}
				if seenIDs[item.CustomID] {
					t.Fatalf("%s: duplicate select CustomID %q", contextName, item.CustomID)
				}
				seenIDs[item.CustomID] = true
				if len(item.Options) == 0 || len(item.Options) > 25 {
					t.Fatalf("%s row %d select %q: options len %d out of [1,25]", contextName, rowIdx, item.CustomID, len(item.Options))
				}
				seenVals := make(map[string]bool)
				for oi, opt := range item.Options {
					if len(opt.Value) == 0 || len(opt.Value) > 100 {
						t.Fatalf("%s select %q opt %d: value len invalid: %q", contextName, item.CustomID, oi, opt.Value)
					}
					if seenVals[opt.Value] {
						t.Fatalf("%s select %q: duplicate option value %q", contextName, item.CustomID, opt.Value)
					}
					seenVals[opt.Value] = true
					if n := utf8.RuneCountInString(opt.Label); n < 1 || n > 100 {
						t.Fatalf("%s select %q opt %d: label rune len %d invalid: %q", contextName, item.CustomID, oi, n, opt.Label)
					}
					if utf8.RuneCountInString(opt.Description) > 100 {
						t.Fatalf("%s select %q opt %d: description > 100 runes", contextName, item.CustomID, oi)
					}
				}
			default:
				t.Fatalf("%s row %d comp %d: unexpected component type %T", contextName, rowIdx, compIdx, comp)
			}
		}
	}
}

func assertDiscordEmbedValid(t *testing.T, contextName string, embed *discordgo.MessageEmbed) {
	t.Helper()
	if embed == nil {
		t.Fatalf("%s: embed is nil", contextName)
	}
	if utf8.RuneCountInString(embed.Title) > 256 {
		t.Fatalf("%s: embed title > 256 runes", contextName)
	}
	if utf8.RuneCountInString(embed.Description) > 4096 {
		t.Fatalf("%s: embed description > 4096 runes", contextName)
	}
	if len(embed.Fields) > 25 {
		t.Fatalf("%s: embed fields > 25 (%d)", contextName, len(embed.Fields))
	}
	for i, f := range embed.Fields {
		if utf8.RuneCountInString(f.Name) == 0 || utf8.RuneCountInString(f.Name) > 256 {
			t.Fatalf("%s field %d: invalid name length", contextName, i)
		}
		if utf8.RuneCountInString(f.Value) == 0 || utf8.RuneCountInString(f.Value) > 1024 {
			t.Fatalf("%s field %d: invalid value length", contextName, i)
		}
	}
}

func TestAllSlashCommandsAreInteractiveAndUserFriendly(t *testing.T) {
	cmds := fxzGuildSlashCommands()
	if len(cmds) < 50 {
		t.Fatalf("expected full FXZ slash command registry, got %d", len(cmds))
	}
	seen := make(map[string]bool)
	for _, cmd := range cmds {
		if cmd.Name == "" || seen[cmd.Name] {
			t.Fatalf("invalid or duplicate slash command: %q", cmd.Name)
		}
		seen[cmd.Name] = true
		if n := utf8.RuneCountInString(cmd.Description); n < 1 || n > 100 {
			t.Fatalf("command /%s description length %d out of [1,100]: %q", cmd.Name, n, cmd.Description)
		}
		if friendly := friendlyCommandName(cmd.Name); friendly == "" || friendly == "Tính năng trợ lý" {
			t.Fatalf("command /%s missing dedicated Vietnamese friendlyCommandName (got %q)", cmd.Name, friendly)
		}
		// Ensure NO command forces users to type raw IDs or mandatory args up front (everything opens a picker or modal).
		for _, opt := range cmd.Options {
			if opt.Required {
				t.Fatalf("command /%s option %q must be optional so users get an interactive dropdown/modal UI", cmd.Name, opt.Name)
			}
			if n := utf8.RuneCountInString(opt.Description); n < 1 || n > 100 {
				t.Fatalf("command /%s option %q description length %d out of [1,100]", cmd.Name, opt.Name, n)
			}
		}
	}
}

func TestControlHubAndSystemCardsObeyLimitsAndHideRawCommands(t *testing.T) {
	for _, cat := range hubCategories() {
		embed, rows := buildControlHubCard(cat.Key)
		assertDiscordEmbedValid(t, "hub:"+cat.Key, embed)
		assertDiscordComponentsValid(t, "hub:"+cat.Key, rows)
		if strings.Contains(embed.Description, "/") {
			t.Fatalf("hub:%s embed description should not contain raw slash commands: %q", cat.Key, embed.Description)
		}
	}

	policy := &discordChannelPolicy{AllowedCommandsByChannel: map[string][]string{"123456": {"np-logs"}}}
	policy.buildIndex()
	ch := &DiscordChannel{policy: policy}
	wrongEmb, wrongRows := ch.commandChannelPrompt("guild", "source", "owner", "np-logs", "/np-logs", nil)
	assertDiscordEmbedValid(t, "wrong-channel", wrongEmb)
	assertDiscordComponentsValid(t, "wrong-channel", wrongRows)
	if strings.Contains(wrongEmb.Description, "/np-logs") {
		t.Fatalf("wrong channel card must display human feature name instead of raw /np-logs: %q", wrongEmb.Description)
	}
	if !strings.Contains(wrongEmb.Description, friendlyCommandName("np-logs")) {
		t.Fatalf("wrong channel card missing human feature name: %q", wrongEmb.Description)
	}

	secretEmb, secretRows := buildSecretRedactedAlertCard()
	assertDiscordEmbedValid(t, "secret-redacted", secretEmb)
	assertDiscordComponentsValid(t, "secret-redacted", secretRows)
	for _, rawCmd := range []string{"/np-unlock", "/np-set-pin", "/memo-connect", "/wl-connect", "/google-connect"} {
		if strings.Contains(secretEmb.Description, rawCmd) {
			t.Fatalf("secret redaction card must use buttons instead of raw command %q: %q", rawCmd, secretEmb.Description)
		}
	}

	for _, aiCmd := range []string{"daily-report", "morning", "evening", "jira", "lark", "reflect"} {
		rows := friendlyAIActionRow(aiCmd)
		if len(rows) == 0 {
			t.Fatalf("expected interactive follow-up buttons for AI command %q", aiCmd)
		}
		assertDiscordComponentsValid(t, "ai-row:"+aiCmd, rows)
		notice := friendlyDispatchNotice(aiCmd)
		if strings.Contains(notice, "/"+aiCmd) {
			t.Fatalf("dispatch notice for %q leaked raw command syntax: %q", aiCmd, notice)
		}
	}
}

func TestAllExtraUIModalSpecsWithinDiscord45CharLimit(t *testing.T) {
	names := []string{
		"yt-public-url", "wl-import", "wl-search",
		"memo-search", "memo-add",
		"watch-repo", "watch-pr", "pr-review",
		"save-note", "notes-search",
		"weather-custom", "weather-set",
		"router-paste",
	}
	for _, name := range names {
		cid, title, rows, ok := uiExtraModalSpec(name, "sample")
		if !ok || len(cid) == 0 || len(cid) > 100 {
			t.Fatalf("uiExtraModalSpec(%q) invalid customID %q (ok=%v)", name, cid, ok)
		}
		if n := utf8.RuneCountInString(title); n < 1 || n > 45 {
			t.Fatalf("modal %q title rune length %d out of [1,45]: %q", name, n, title)
		}
		if len(rows) == 0 || len(rows) > 5 {
			t.Fatalf("modal %q row count %d out of [1,5]", name, len(rows))
		}
		for _, r := range rows {
			ar := r.(discordgo.ActionsRow)
			for _, comp := range ar.Components {
				ti := comp.(discordgo.TextInput)
				if n := utf8.RuneCountInString(ti.Label); n < 1 || n > 45 {
					t.Fatalf("modal %q field %q label rune length %d out of [1,45]: %q", name, ti.CustomID, n, ti.Label)
				}
			}
		}
	}
}

func TestMemoVoteCardAndDiscordUIStoreAndStreamButtons(t *testing.T) {
	raw, _ := json.Marshal(memoVoteUIPayload{
		ProposedTitle: "Ý tưởng giao diện Discord mới",
		Related: []memoVoteUIRelated{
			{Title: "Kế hoạch UI Discord", Preview: "Thay toàn bộ mã lệnh bằng nút bấm"},
			{Title: "Danh sách tính năng bot", Preview: "Tổng hợp 62 lệnh tương tác"},
		},
	})
	embed, rows, ok := buildMemoVoteDiscordCard(string(raw))
	if !ok {
		t.Fatal("expected valid memo vote Discord card")
	}
	assertDiscordEmbedValid(t, "memo-vote", embed)
	assertDiscordComponentsValid(t, "memo-vote", rows)
	if !strings.Contains(embed.Description, "Kế hoạch UI Discord") || strings.Contains(embed.Description, "Nhắn 1") {
		t.Fatalf("memo vote card should present note titles and button UX, got:\n%s", embed.Description)
	}

	// Verify bounded draft store never exceeds 64 items and pending command is one-shot.
	store := newDiscordUIStore()
	for i := 0; i < 80; i++ {
		store.putDraft("memo", map[string]any{"idx": i})
	}
	if len(store.drafts) > 64 {
		t.Fatalf("expected uiStore drafts bounded <= 64, got %d", len(store.drafts))
	}
	store.setPendingCommand("chan-ui", "morning")
	if got := store.takePendingCommand("chan-ui"); got != "morning" {
		t.Fatalf("takePendingCommand = %q, want morning", got)
	}
	if got := store.takePendingCommand("chan-ui"); got != "" {
		t.Fatalf("expected one-shot consumption, got %q", got)
	}

	// Verify discordStreamer.Finalize attaches interactive buttons for pending AI command on the final chunk.
	ch := &DiscordChannel{uiStore: newDiscordUIStore()}
	ch.uiStore.setPendingCommand("chan-stream", "daily-report")
	var gotComponents []discordgo.MessageComponent
	st := &discordStreamer{
		ch:     ch,
		chatID: "chan-stream",
		msgID:  "msg-stream-1",
		editFn: func(_ context.Context, _, _, _ string) error { return nil },
		editWithComponentsFn: func(_ context.Context, _, _, _ string, comps []discordgo.MessageComponent) error {
			gotComponents = comps
			return nil
		},
	}
	if err := st.Finalize(context.Background(), "Báo cáo tổng hợp hôm nay đã sẵn sàng."); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	if len(gotComponents) == 0 {
		t.Fatal("expected interactive action buttons attached on streamed final message")
	}
	assertDiscordComponentsValid(t, "stream-final-buttons", gotComponents)
	if fmt.Sprintf("%T", gotComponents[0]) != "discordgo.ActionsRow" {
		t.Fatalf("unexpected component type: %T", gotComponents[0])
	}
}
