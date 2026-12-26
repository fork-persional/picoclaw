package discord

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/sipeed/picoclaw/pkg/logger"
)

const commandButtonPrefix = "fxz_command:"

var commandButtonLabels = map[string]string{
	"sec-verify-pin":       "Xác thực PIN",
	"sec-reset-pin":        "Khôi phục PIN",
	"sec-change-pin":       "Đổi PIN",
	"google-connect":       "Kết nối Google",
	"google-custom-client": "Nhập Google Client",
	"memo-connect":         "Kết nối MemoStack",
	"wl-connect":           "Kết nối WaveLink",
	"router-add-key":       "Thêm API key 9Router",
	"backup-set-key":       "Lưu khóa khôi phục",
	"np-set-pin":           "Đặt PIN NodePilot",
	"np-unlock":            "Mở khóa NodePilot",
}

var commandMention = regexp.MustCompile("(?:^|[\x60\\s(])/(?:[a-z0-9]+-)*[a-z0-9]+")
var commandRecommendation = regexp.MustCompile("(?i)(?:^|[\\s*_])(?:vui lòng|hãy|dùng|chạy|bấm|nhấn|mở|please|use|run|click)(?:[\\s*_:]|$)")

func recommendedCommandButtons(content string) []discordgo.MessageComponent {
	var buttons []discordgo.MessageComponent
	seen := make(map[string]bool)
	fenced := false
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "\x60\x60\x60") {
			fenced = !fenced
			continue
		}
		if fenced || !commandRecommendation.MatchString(line) {
			continue
		}
		for _, mention := range commandMention.FindAllString(line, -1) {
			cmd := mention[strings.IndexByte(mention, '/')+1:]
			label, supported := commandButtonLabels[cmd]
			customID := commandButtonPrefix + cmd
			if cmd == "yt-sync" {
				label, supported = "Thử đồng bộ lại", true
				customID = "ui:go:yt-sync"
			}
			if !supported || seen[cmd] {
				continue
			}
			seen[cmd] = true
			buttons = append(buttons, discordgo.Button{
				Label: label, Style: discordgo.PrimaryButton, CustomID: customID,
			})
			if len(buttons) == 5 {
				return []discordgo.MessageComponent{discordgo.ActionsRow{Components: buttons}}
			}
		}
	}
	if len(buttons) == 0 {
		return nil
	}
	return []discordgo.MessageComponent{discordgo.ActionsRow{Components: buttons}}
}

func (c *DiscordChannel) attachCommandButtons(ctx context.Context, channelID, messageID, content string) {
	if c.session == nil || messageID == "" {
		return
	}
	components := recommendedCommandButtons(content)
	if len(components) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	edit := discordgo.NewMessageEdit(channelID, messageID)
	edit.Components = &components
	if _, err := c.session.ChannelMessageEditComplex(edit, discordgo.WithContext(ctx)); err != nil {
		logger.WarnCF("discord", "Unable to attach command shortcuts", map[string]any{"error": err.Error()})
	}
}

func (c *DiscordChannel) handleCommandButton(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, cmd string) {
	if _, supported := commandButtonLabels[cmd]; !supported {
		c.respondInteractionText(s, ic, "Nút thao tác không hợp lệ.", true)
		return
	}
	if c.requiresCommandChannel(ic.GuildID, ic.ChannelID, cmd) {
		c.offerCommandChannel(s, ic, user, cmd, "", func(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User) {
			c.handleCommandButton(s, ic, user, cmd)
		}, false)
		return
	}
	if !c.maybeHandleSecretSlashCommand(s, ic, user, cmd, discordgo.ApplicationCommandInteractionData{}) {
		c.respondInteractionText(s, ic, "Thao tác này hiện không khả dụng.", true)
	}
}
