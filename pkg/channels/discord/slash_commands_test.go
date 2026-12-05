package discord

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
)

func TestDiscordChannelPolicyAndSlashBuild(t *testing.T) {
	dir := t.TempDir()
	policyPath := filepath.Join(dir, "policy.json")
	err := os.WriteFile(policyPath, []byte(`{
		"guild_id": "1578704224639000586",
		"allowed_commands_by_channel": {
			"1578718984151236692": ["check-server", "ram"],
			"1578736497278844988": ["watch-repo", "pr-limit"]
		}
	}`), 0o600)
	if err != nil {
		t.Fatalf("write policy failed: %v", err)
	}

	p, err := loadDiscordChannelPolicy(policyPath)
	if err != nil || p == nil {
		t.Fatalf("loadDiscordChannelPolicy failed: %v", err)
	}

	if !p.isCommandAllowed("1578718984151236692", "check-server") {
		t.Fatal("expected /check-server allowed in check-server channel")
	}
	if p.isCommandAllowed("1578718984151236692", "watch-repo") {
		t.Fatal("expected /watch-repo denied in check-server channel")
	}
	if !strings.Contains(p.allowedChannelsHint("watch-repo"), "<#1578736497278844988>") {
		t.Fatalf("unexpected channel hint: %s", p.allowedChannelsHint("watch-repo"))
	}

	cmdText := buildSlashCommandText(discordgo.ApplicationCommandInteractionData{
		Name: "watch-pr",
		Options: []*discordgo.ApplicationCommandInteractionDataOption{
			{Type: discordgo.ApplicationCommandOptionString, Name: "repo", Value: "TranDucAnh3103/fxz-harness"},
			{Type: discordgo.ApplicationCommandOptionInteger, Name: "number", Value: float64(12)},
		},
	})
	if cmdText != `/watch-pr repo="TranDucAnh3103/fxz-harness" number=12` {
		t.Fatalf("unexpected slash command text: %s", cmdText)
	}
}

func TestGuildSlashCommandCountWithinDiscordLimit(t *testing.T) {
	cmds := fxzGuildSlashCommands()
	if len(cmds) == 0 || len(cmds) > 100 {
		t.Fatalf("expected 1..100 guild slash commands, got %d", len(cmds))
	}

	seen := make(map[string]bool, len(cmds))
	for _, c := range cmds {
		seen[c.Name] = true
	}
	for _, required := range []string{"memory", "forget", "reflect"} {
		if !seen[required] {
			t.Fatalf("expected slash command %q to be registered", required)
		}
	}
}
