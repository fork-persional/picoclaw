package discord

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bwmarrin/discordgo"
)

const (
	uiBackPrefix     = "ui:back:"
	uiTransferPrefix = "ui:transfer:"
	uiResumePrefix   = "ui:resume:"
)

func isEphemeralUIMessage(ic *discordgo.InteractionCreate) bool {
	return ic.Message != nil && ic.Message.Flags&discordgo.MessageFlagsEphemeral != 0
}

type uiAction func(*discordgo.Session, *discordgo.InteractionCreate, *discordgo.User)

type uiChannelAction struct {
	command, owner, guild, origin string
	text                          string
	run                           uiAction
	used                          atomic.Bool
}

type uiPreviousView struct {
	owner, channel string
	content        string
	embeds         []*discordgo.MessageEmbed
	components     []discordgo.MessageComponent
	ephemeral      bool
	isHub          bool
	hubCat         string
}

func isHubRows(rows []discordgo.MessageComponent) bool {
	for _, r := range rows {
		ar, ok := r.(discordgo.ActionsRow)
		if !ok {
			continue
		}
		for _, child := range ar.Components {
			if sm, ok := child.(discordgo.SelectMenu); ok && sm.CustomID == "ui:hub:cat" {
				return true
			}
		}
	}
	return false
}

func extractHubCategory(embeds []*discordgo.MessageEmbed, rows []discordgo.MessageComponent) (string, bool) {
	hubMatched := isHubRows(rows)
	if !hubMatched {
		for _, e := range embeds {
			if e != nil && strings.Contains(e.Title, "Bảng điều khiển trung tâm") {
				hubMatched = true
				break
			}
		}
	}
	if !hubMatched {
		return "", false
	}
	for _, r := range rows {
		ar, ok := r.(discordgo.ActionsRow)
		if !ok {
			continue
		}
		for _, child := range ar.Components {
			sm, ok := child.(discordgo.SelectMenu)
			if !ok || sm.CustomID != "ui:hub:cat" {
				continue
			}
			for _, opt := range sm.Options {
				if opt.Default && opt.Value != "" {
					return opt.Value, true
				}
			}
		}
	}
	return "", true
}

func findExistingBackToken(rows []discordgo.MessageComponent) string {
	for _, r := range rows {
		ar, ok := r.(discordgo.ActionsRow)
		if !ok {
			continue
		}
		for _, child := range ar.Components {
			if b, ok := child.(discordgo.Button); ok && strings.HasPrefix(b.CustomID, uiBackPrefix) {
				return strings.TrimPrefix(b.CustomID, uiBackPrefix)
			}
		}
	}
	return ""
}

func (c *DiscordChannel) withUIBack(ic *discordgo.InteractionCreate, rows []discordgo.MessageComponent) []discordgo.MessageComponent {
	if ic.Message == nil || (ic.Type != discordgo.InteractionMessageComponent && ic.Type != discordgo.InteractionModalSubmit) {
		return rows
	}
	// Never append a Back button onto the main Control Hub dashboard itself.
	if isHubRows(rows) {
		return rows
	}

	user := ic.User
	if ic.Member != nil && ic.Member.User != nil {
		user = ic.Member.User
	}

	button := uiButton(uiBackPrefix, "← Quay lại", discordgo.SecondaryButton)
	if user != nil {
		if hubCat, isHub := extractHubCategory(ic.Message.Embeds, ic.Message.Components); isHub {
			if hubCat == "" {
				hubCat = c.defaultHubCategoryForChannel(ic.ChannelID)
			}
			view := uiPreviousView{
				owner: user.ID, channel: ic.ChannelID, ephemeral: isEphemeralUIMessage(ic),
				isHub: true, hubCat: hubCat,
			}
			token := c.ensureUIStore().putDraft("ui-back", map[string]any{"view": view})
			button.CustomID = uiBackPrefix + token
			button.Label = "← Trang chính"
		} else if existingTok := findExistingBackToken(ic.Message.Components); existingTok != "" {
			if entry, ok := c.ensureUIStore().getDraft(existingTok); ok {
				if prev, pok := entry.Data["view"].(uiPreviousView); pok && prev.isHub && prev.owner == user.ID && prev.channel == ic.ChannelID {
					// Keep Back pinned straight to the root Control Hub instead of chaining tab-by-tab.
					button.CustomID = uiBackPrefix + existingTok
					button.Label = "← Trang chính"
				}
			}
		}
		if button.CustomID == uiBackPrefix && (ic.Message.Content != "" || len(ic.Message.Embeds) > 0 || len(ic.Message.Components) > 0) {
			view := uiPreviousView{
				owner: user.ID, channel: ic.ChannelID, content: ic.Message.Content,
				embeds: ic.Message.Embeds, components: ic.Message.Components, ephemeral: isEphemeralUIMessage(ic),
			}
			token := c.ensureUIStore().putDraft("ui-back", map[string]any{"view": view})
			button.CustomID = uiBackPrefix + token
		}
	}

	// Replace the older fixed-destination Back buttons with the single Back/Home button.
	clean := make([]discordgo.MessageComponent, 0, 5)
	for _, component := range rows {
		row := component.(discordgo.ActionsRow)
		children := make([]discordgo.MessageComponent, 0, len(row.Components))
		for _, child := range row.Components {
			if b, ok := child.(discordgo.Button); ok && (strings.HasPrefix(b.Label, "Quay lại") || strings.Contains(b.Label, "Trang chính")) && b.Style != discordgo.LinkButton {
				continue
			}
			children = append(children, child)
		}
		if len(children) > 0 {
			clean = append(clean, uiActionRow(children...))
		}
	}
	for i := len(clean) - 1; i >= 0; i-- {
		row := clean[i].(discordgo.ActionsRow)
		if len(row.Components) < 5 && row.Components[0].Type() == discordgo.ButtonComponent {
			clean[i] = uiActionRow(append(row.Components, button)...)
			return clean
		}
	}
	if len(clean) == 5 {
		clean = clean[:4]
	}
	return append(clean, uiActionRow(button))
}

func (c *DiscordChannel) restoreUIView(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, token string) {
	entry, _ := c.ensureUIStore().getDraft(token)
	view, ok := entry.Data["view"].(uiPreviousView)
	// An expired view or root Hub marker always re-renders a fresh Control Hub in place.
	if !ok {
		embed, rows := buildControlHubCard(c.defaultHubCategoryForChannel(ic.ChannelID))
		c.updateUIView(s, ic, "", []*discordgo.MessageEmbed{embed}, rows)
		return
	}
	if view.owner != user.ID || view.channel != ic.ChannelID ||
		(view.ephemeral && !isEphemeralUIMessage(ic)) {
		c.respondInteractionText(s, ic, "Bạn không có quyền mở giao diện này.", true)
		return
	}
	if view.isHub {
		cat := view.hubCat
		if cat == "" {
			cat = c.defaultHubCategoryForChannel(ic.ChannelID)
		}
		embed, rows := buildControlHubCard(cat)
		c.updateUIView(s, ic, "", []*discordgo.MessageEmbed{embed}, rows)
		return
	}
	c.updateUIView(s, ic, view.content, view.embeds, view.components)
}

func (c *DiscordChannel) updateUIView(s *discordgo.Session, ic *discordgo.InteractionCreate, content string, embeds []*discordgo.MessageEmbed, rows []discordgo.MessageComponent) {
	if err := s.InteractionRespond(ic.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseUpdateMessage,
		Data: &discordgo.InteractionResponseData{
			Content: content, Embeds: embeds, Components: rows,
			AllowedMentions: &discordgo.MessageAllowedMentions{},
		},
	}); err != nil {
		c.respondInteractionText(s, ic, "Không thể mở lại giao diện trước. Hãy thử lại.", true)
	}
}

func (c *DiscordChannel) requiresCommandChannel(guild, channel, command string) bool {
	return guild != "" && c.policy != nil && !c.policy.isCommandAllowed(channel, command)
}

func (c *DiscordChannel) commandChannelPrompt(guild, origin, owner, cmd, text string, run uiAction) (*discordgo.MessageEmbed, []discordgo.MessageComponent) {
	request := &uiChannelAction{command: cmd, owner: owner, guild: guild, origin: origin, text: text, run: run}
	token := c.ensureUIStore().putDraft("ui-transfer", map[string]any{"request": request})
	embed := uiEmbed("📍 Chuyển kênh để thực hiện",
		fmt.Sprintf("Chọn kênh để tiếp tục **%s**.", friendlyCommandName(cmd)), uiColorWarn, nil, "")
	channels := c.policy.cmdToChans[cmd]
	embed.Description += "\n" + c.policy.allowedChannelsHint(cmd)
	if len(channels) == 1 {
		return embed, []discordgo.MessageComponent{uiActionRow(
			uiButton(uiTransferPrefix+token+":"+channels[0], "Chuyển kênh", discordgo.PrimaryButton),
		)}
	}
	if len(channels) <= 5 {
		buttons := make([]discordgo.MessageComponent, 0, len(channels))
		for _, channel := range channels {
			buttons = append(buttons, uiButton(uiTransferPrefix+token+":"+channel,
				"Chuyển đến "+c.commandChannelName(channel), discordgo.PrimaryButton))
		}
		return embed, []discordgo.MessageComponent{uiActionRow(buttons...)}
	}
	options := make([]discordgo.SelectMenuOption, 0, min(25, len(channels)))
	for _, channel := range channels {
		options = append(options, discordgo.SelectMenuOption{
			Label: uiTruncate(c.commandChannelName(channel), 100), Value: channel,
		})
		if len(options) == 25 {
			break
		}
	}
	return embed, []discordgo.MessageComponent{uiSelectMenuRow(uiTransferPrefix+token, "Chuyển kênh…", options)}
}

func (c *DiscordChannel) commandChannelName(id string) string {
	if c.session != nil && c.session.State != nil {
		if channel, err := c.session.State.Channel(id); err == nil && channel.Name != "" {
			return "#" + channel.Name
		}
	}
	if name := c.policy.ProtectedChannels[id]; name != "" {
		return name
	}
	return "kênh " + id
}

func discordChannelLink(guild, channel, message string) string {
	url := "https://discord.com/channels/" + guild + "/" + channel
	if message != "" {
		url += "/" + message
	}
	return url
}

func (c *DiscordChannel) offerCommandChannel(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, cmd, text string, run uiAction, deferred bool) {
	embed, rows := c.commandChannelPrompt(ic.GuildID, ic.ChannelID, user.ID, cmd, text, run)
	c.sendInteractionCard(s, ic, embed, true, deferred, rows...)
}

func (c *DiscordChannel) transferUICommand(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, id string, values []string) {
	token, target, _ := strings.Cut(id, ":")
	if target == "" && len(values) == 1 {
		target = values[0]
	}
	entry, _ := c.ensureUIStore().getDraft(token)
	request, _ := entry.Data["request"].(*uiChannelAction)
	if request == nil || request.owner != user.ID || request.guild != ic.GuildID || request.origin != ic.ChannelID ||
		target == "" || target == ic.ChannelID || c.policy == nil || !c.policy.isManagedCommand(request.command) ||
		!c.policy.isCommandAllowed(target, request.command) {
		c.respondInteractionText(s, ic, "Yêu cầu chuyển kênh đã hết hạn hoặc bạn không có quyền sử dụng.", true)
		return
	}
	if !request.used.CompareAndSwap(false, true) {
		c.respondInteractionText(s, ic, "Yêu cầu này đã được tiếp nhận.", true)
		return
	}
	if !c.deferInteractionResponse(s, ic, true) {
		request.used.Store(false)
		return
	}

	messageID, err := c.deliverUICommand(s, ic, user, request, target)
	if err != nil {
		request.used.Store(false)
		c.sendInteractionCard(s, ic, uiErrorEmbed("Chưa thể chuyển kênh", "Hãy kiểm tra quyền truy cập kênh đích hoặc chọn kênh khác."), true, true)
		return
	}
	c.ensureUIStore().deleteDraft(token)
	description := fmt.Sprintf("Đã gửi **%s** đến <#%s>.", friendlyCommandName(request.command), target)
	if request.run != nil {
		description += " Mở tin nhắn ở kênh đích rồi bấm **Tiếp tục**."
	}
	c.sendInteractionCard(s, ic, uiSuccessEmbed("Đã chuyển yêu cầu", description, ""), true, true,
		uiActionRow(uiLinkButton("Mở kênh đích", discordChannelLink(ic.GuildID, target, messageID))))
}

func (c *DiscordChannel) deliverUICommand(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, request *uiChannelAction, target string) (string, error) {
	ctx, cancel := context.WithTimeout(c.ctx, 8*time.Second)
	defer cancel()
	opt := discordgo.WithContext(ctx)
	channel, err := s.State.Channel(target)
	if err != nil {
		channel, err = s.Channel(target, opt)
	}
	if err != nil || channel == nil || channel.GuildID != ic.GuildID ||
		(channel.Type != discordgo.ChannelTypeGuildText && channel.Type != discordgo.ChannelTypeGuildNews) {
		return "", fmt.Errorf("invalid destination channel")
	}
	perms, err := s.UserChannelPermissions(user.ID, target, opt)
	if err != nil || perms&discordgo.PermissionViewChannel == 0 {
		return "", fmt.Errorf("destination is not accessible to the requester")
	}

	if request.run == nil {
		botPerms, permErr := s.UserChannelPermissions(c.botUserID, target, opt)
		const required = discordgo.PermissionViewChannel | discordgo.PermissionSendMessages
		if permErr != nil || botPerms&required != required {
			return "", fmt.Errorf("bot cannot send in destination")
		}
		routed := *ic.Interaction
		routed.ChannelID = target
		if request.command != "clear-chat" {
			c.ensureUIStore().setPendingCommand(target, request.command)
		}
		if err := c.dispatchSlashCommand(&discordgo.InteractionCreate{Interaction: &routed}, user, request.text); err != nil {
			return "", err
		}
		return "", nil
	}

	resume := &uiChannelAction{command: request.command, owner: user.ID, guild: ic.GuildID, origin: target, run: request.run}
	token := c.ensureUIStore().putDraft("ui-resume", map[string]any{"request": resume})
	msg, err := s.ChannelMessageSendComplex(target, &discordgo.MessageSend{
		Embeds: []*discordgo.MessageEmbed{uiEmbed("Yêu cầu được chuyển đến kênh này",
			"Bấm **Tiếp tục** để mở **"+friendlyCommandName(request.command)+"**.", uiColorPrimary, nil, "")},
		Components: []discordgo.MessageComponent{uiActionRow(
			uiButton(uiResumePrefix+token, "Tiếp tục", discordgo.PrimaryButton),
			uiLinkButton("Quay lại kênh trước", discordChannelLink(ic.GuildID, ic.ChannelID, sourceMessageLinkID(ic))),
		)},
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}, opt)
	if err != nil {
		c.ensureUIStore().deleteDraft(token)
		return "", err
	}
	return msg.ID, nil
}

func sourceMessageLinkID(ic *discordgo.InteractionCreate) string {
	if ic.Message != nil && !isEphemeralUIMessage(ic) {
		return ic.Message.ID
	}
	return ""
}

func (c *DiscordChannel) resumeUICommand(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, token string) {
	entry, _ := c.ensureUIStore().getDraft(token)
	request, _ := entry.Data["request"].(*uiChannelAction)
	if request == nil || request.owner != user.ID || request.guild != ic.GuildID || request.origin != ic.ChannelID ||
		c.requiresCommandChannel(ic.GuildID, ic.ChannelID, request.command) || !request.used.CompareAndSwap(false, true) {
		c.respondInteractionText(s, ic, "Yêu cầu đã dùng, hết hạn hoặc bạn không có quyền sử dụng.", true)
		return
	}
	c.ensureUIStore().deleteDraft(token)
	request.run(s, ic, user)
}
