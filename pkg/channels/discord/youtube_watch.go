package discord

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/bwmarrin/discordgo"

	"github.com/sipeed/picoclaw/pkg/logger"
)

const ytWatchPath = "/internal/youtube/watch"

func (c *DiscordChannel) handleYouTubeWatchSlash(s *discordgo.Session, ic *discordgo.InteractionCreate, data discordgo.ApplicationCommandInteractionData) {
	if !c.deferInteractionResponse(s, ic, true) {
		return
	}
	var playlist, title string
	for _, opt := range data.Options {
		switch opt.Name {
		case "playlist":
			playlist = strings.TrimSpace(opt.StringValue())
		case "title":
			title = strings.TrimSpace(opt.StringValue())
		}
	}
	if playlist != "" {
		c.saveYouTubeWatch(s, ic, "", playlist, title)
		return
	}
	c.showYouTubeWatchAccounts(s, ic, 0)
}

func (c *DiscordChannel) handleYouTubeWatchComponent(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User) {
	data, source := ic.MessageComponentData(), ic.Message
	if c.requiresCommandChannel(ic.GuildID, ic.ChannelID, "yt-watch") {
		c.offerCommandChannel(s, ic, user, "yt-watch", "", func(s *discordgo.Session, ic *discordgo.InteractionCreate, _ *discordgo.User) {
			if c.deferInteractionResponse(s, ic, true) {
				c.runYouTubeWatchComponent(s, ic, data, source)
			}
		}, false)
		return
	}
	if c.deferComponentUpdate(s, ic) {
		c.runYouTubeWatchComponent(s, ic, data, source)
	}
}

func (c *DiscordChannel) runYouTubeWatchComponent(s *discordgo.Session, ic *discordgo.InteractionCreate, data discordgo.MessageComponentInteractionData, source *discordgo.Message) {
	action, param, _ := strings.Cut(strings.TrimPrefix(data.CustomID, "yt-watch:"), ":")
	switch action {
	case "accounts":
		offset, _ := strconv.Atoi(param)
		c.showYouTubeWatchAccounts(s, ic, offset)
	case "connect":
		out, err := callVaultInternalAPI(ytWatchPath, map[string]string{
			"action": "connect", "guild_id": ic.GuildID, "channel_id": ic.ChannelID,
		})
		if err != nil {
			c.showYouTubeWatchError(s, ic, err)
			return
		}
		loginURL := youtubeWatchField(out, "login_url")
		embed := uiEmbed(
			"🔗 Thêm tài khoản YouTube",
			"Bấm **Đăng nhập Google** để cấp quyền đọc YouTube và chọn kênh muốn theo dõi.\nSau khi hoàn tất, quay lại đây và bấm **Xem tài khoản** để chọn danh sách phát.",
			uiColorPrimary,
			nil,
			"Hỗ trợ theo dõi nhiều kênh YouTube riêng biệt",
		)
		c.editYouTubeWatchEmbed(s, ic, embed,
			uiActionRow(
				uiLinkButton("Đăng nhập Google", loginURL),
				youtubeWatchButton("accounts", "Xem tài khoản"),
			))
	case "account":
		if len(data.Values) == 1 {
			c.showYouTubeWatchSources(s, ic, data.Values[0], "")
		}
	case "source":
		if len(data.Values) != 1 {
			return
		}
		kind, value, ok := strings.Cut(data.Values[0], ":")
		if !ok {
			return
		}
		switch kind {
		case "page":
			c.showYouTubeWatchSources(s, ic, param, value)
		case "watch":
			c.saveYouTubeWatch(s, ic, param, value, youtubeWatchOptionLabel(source, data.CustomID, data.Values[0]))
		}
	}
}

func (c *DiscordChannel) showYouTubeWatchAccounts(s *discordgo.Session, ic *discordgo.InteractionCreate, offset int) {
	out, err := callVaultInternalAPI(ytWatchPath, map[string]string{"action": "accounts"})
	if err != nil {
		c.showYouTubeWatchError(s, ic, err)
		return
	}
	accounts, _ := out["accounts"].([]any)
	const perPage = 25
	if offset < 0 || offset >= len(accounts) {
		offset = 0
	}
	end := min(offset+perPage, len(accounts))
	var options []discordgo.SelectMenuOption
	for _, raw := range accounts[offset:end] {
		item, _ := raw.(map[string]any)
		id := youtubeWatchField(item, "id")
		label := youtubeWatchField(item, "label")
		if label == "" {
			label = "Tài khoản YouTube"
		}
		if id != "" {
			options = append(options, discordgo.SelectMenuOption{
				Label:       truncateYouTubeWatchText(label, 100),
				Value:       id,
				Description: "Xem danh sách phát và Video đã thích",
			})
		}
	}
	buttons := []discordgo.MessageComponent{
		discordgo.Button{Style: discordgo.PrimaryButton, CustomID: "yt-watch:connect", Label: "Thêm tài khoản YouTube"},
		uiButton("ui:modal:yt-public-url", "Dán link công khai", discordgo.SecondaryButton),
		uiButton("ui:media:yt:list", "Nguồn đang theo dõi", discordgo.SecondaryButton),
	}
	if offset > 0 {
		buttons = append(buttons, youtubeWatchButton("accounts:"+strconv.Itoa(max(0, offset-perPage)), "Trang trước"))
	}
	if end < len(accounts) {
		buttons = append(buttons, youtubeWatchButton("accounts:"+strconv.Itoa(end), "Trang sau"))
	}
	row := uiActionRow(buttons...)
	if len(options) == 0 {
		embed := uiEmbed(
			"📺 Theo dõi nguồn YouTube",
			"Thêm tài khoản YouTube để chọn danh sách phát riêng tư hoặc **Video đã thích**.\nVới danh sách phát công khai, bạn có thể bấm **Dán link công khai** bên dưới.",
			uiColorPurple,
			nil,
			"Tự động nhập bài hát mới sang WaveLink",
		)
		c.editYouTubeWatchEmbed(s, ic, embed, row)
		return
	}
	embed := uiEmbed(
		"📺 Theo dõi nguồn YouTube",
		"Chọn tài khoản YouTube từ danh sách bên dưới để duyệt **Video đã thích** và các danh sách phát.\nHoặc bấm **Dán link công khai** nếu bạn muốn thêm nhanh một playlist công khai.",
		uiColorPurple,
		nil,
		"Hỗ trợ nhiều tài khoản YouTube cùng lúc",
	)
	c.editYouTubeWatchEmbed(s, ic, embed,
		youtubeWatchMenu("account", "Chọn tài khoản YouTube...", options),
		row)
}

func (c *DiscordChannel) showYouTubeWatchSources(s *discordgo.Session, ic *discordgo.InteractionCreate, account, page string) {
	out, err := callVaultInternalAPI(ytWatchPath, map[string]string{"action": "playlists", "account_id": account, "page_token": page})
	if err != nil {
		c.showYouTubeWatchError(s, ic, err)
		return
	}
	if boundID := youtubeWatchField(out, "account_id"); boundID != "" {
		account = boundID
	}
	var options []discordgo.SelectMenuOption
	if likes, _ := out["likes"].(bool); likes && page == "" {
		options = append(options, discordgo.SelectMenuOption{
			Label: "Video đã thích", Value: "watch:liked-videos", Description: "Tự động theo dõi các video bạn bấm Thích",
		})
	}
	playlists, _ := out["playlists"].([]any)
	for _, raw := range playlists {
		item, _ := raw.(map[string]any)
		id, title := youtubeWatchField(item, "playlist_id"), youtubeWatchField(item, "title")
		if title == "" {
			title = "Danh sách phát"
		}
		if id == "" || len(id)+len("watch:") > 100 {
			continue
		}
		privacy := map[string]string{"public": "Công khai", "private": "Riêng tư", "unlisted": "Không công khai"}[youtubeWatchField(item, "privacy")]
		if privacy == "" {
			privacy = "YouTube"
		}
		count, _ := item["item_count"].(float64)
		options = append(options, discordgo.SelectMenuOption{Label: truncateYouTubeWatchText(title, 100), Value: "watch:" + id, Description: fmt.Sprintf("%s · %d video", privacy, int(count))})
	}
	if next := youtubeWatchField(out, "next_page_token"); next != "" && len(next)+len("page:") <= 100 {
		options = append(options, discordgo.SelectMenuOption{Label: "Xem thêm danh sách phát", Value: "page:" + next})
	}
	back := uiActionRow(
		youtubeWatchButton("accounts", "Đổi tài khoản"),
		uiButton("ui:media:yt:list", "Nguồn đang theo dõi", discordgo.SecondaryButton),
	)
	channelTitle := truncateYouTubeWatchText(youtubeWatchField(out, "channel"), 100)
	if channelTitle == "" {
		channelTitle = "Kênh YouTube"
	}
	if len(options) == 0 {
		embed := uiEmbed("📺 "+channelTitle, "Tài khoản này chưa có danh sách phát nào để theo dõi.", uiColorWarn, nil, "")
		c.editYouTubeWatchEmbed(s, ic, embed, back)
		return
	}
	embed := uiEmbed(
		"📺 "+channelTitle,
		fmt.Sprintf("Chọn danh sách phát hoặc **Video đã thích** để tự động đồng bộ vào **WaveLink**.\nKết quả đồng bộ sẽ được thông báo tại <#%s>.", ic.ChannelID),
		uiColorPurple,
		nil,
		"Hỗ trợ cả danh sách công khai lẫn riêng tư",
	)
	c.editYouTubeWatchEmbed(s, ic, embed, youtubeWatchMenu("source:"+account, "Chọn nguồn YouTube để theo dõi...", options), back)
}

func (c *DiscordChannel) saveYouTubeWatch(s *discordgo.Session, ic *discordgo.InteractionCreate, account, playlist, title string) {
	out, err := callVaultInternalAPI(ytWatchPath, map[string]string{
		"action": "watch", "account_id": account, "playlist": playlist, "title": title, "channel_id": ic.ChannelID,
	})
	if err != nil {
		c.showYouTubeWatchError(s, ic, err)
		return
	}
	watchedTitle := truncateYouTubeWatchText(youtubeWatchField(out, "title"), 150)
	if watchedTitle == "" {
		watchedTitle = "Danh sách phát YouTube"
	}
	notifyCh := youtubeWatchField(out, "notify_channel_id")
	if notifyCh == "" {
		notifyCh = ic.ChannelID
	}
	embed := uiSuccessEmbed(
		"Đã bật theo dõi nguồn YouTube",
		fmt.Sprintf("Hệ thống đang theo dõi **%s**.\nMọi video mới sẽ tự động nhập vào **WaveLink** và báo kết quả tại <#%s>.", watchedTitle, notifyCh),
		"Dùng các nút bên dưới để đồng bộ ngay hoặc quản lý nguồn",
	)
	c.editYouTubeWatchEmbed(s, ic, embed, uiActionRow(
		uiButton("ui:media:yt:sync", "Đồng bộ ngay", discordgo.PrimaryButton),
		youtubeWatchButton("accounts", "Theo dõi thêm"),
		uiButton("ui:media:yt:list", "Quản lý nguồn", discordgo.SecondaryButton),
		uiLinkButton("Mở WaveLink", wavelinkWebURL),
	))
}

func (c *DiscordChannel) showYouTubeWatchError(s *discordgo.Session, ic *discordgo.InteractionCreate, err error) {
	embed := uiErrorEmbed("Chưa thể hoàn tất thao tác YouTube", truncateYouTubeWatchText(err.Error(), 400))
	c.editYouTubeWatchEmbed(s, ic, embed, uiActionRow(
		youtubeWatchButton("accounts", "Quay lại danh sách tài khoản"),
		uiButton("ui:go:google-connect", "Kiểm tra kết nối Google", discordgo.SecondaryButton),
	))
}

func (c *DiscordChannel) editYouTubeWatchEmbed(s *discordgo.Session, ic *discordgo.InteractionCreate, embed *discordgo.MessageEmbed, components ...discordgo.MessageComponent) {
	empty := ""
	embeds := []*discordgo.MessageEmbed{embed}
	cleanRows := c.withUIBack(ic, filterNonEmptyRows(components...))
	if _, err := s.InteractionResponseEdit(ic.Interaction, &discordgo.WebhookEdit{
		Content:         &empty,
		Embeds:          &embeds,
		Components:      &cleanRows,
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}); err != nil {
		logger.WarnCF("discord", "Failed to edit YouTube watch interaction; retrying without components", map[string]any{"error": err.Error()})
		noComps := []discordgo.MessageComponent{}
		_, _ = s.InteractionResponseEdit(ic.Interaction, &discordgo.WebhookEdit{
			Content:         &empty,
			Embeds:          &embeds,
			Components:      &noComps,
			AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
		})
	}
}

func youtubeWatchMenu(action, placeholder string, options []discordgo.SelectMenuOption) discordgo.ActionsRow {
	return uiSelectMenuRow("yt-watch:"+action, placeholder, options)
}

func youtubeWatchButton(action, label string) discordgo.Button {
	return discordgo.Button{Style: discordgo.SecondaryButton, CustomID: "yt-watch:" + action, Label: label}
}

func youtubeWatchField(obj map[string]any, key string) string {
	value, _ := obj[key].(string)
	return value
}

func youtubeWatchOptionLabel(msg *discordgo.Message, customID, value string) string {
	if msg == nil {
		return ""
	}
	for _, component := range msg.Components {
		row, ok := component.(*discordgo.ActionsRow)
		if !ok {
			continue
		}
		for _, child := range row.Components {
			menu, ok := child.(*discordgo.SelectMenu)
			if !ok || menu.CustomID != customID {
				continue
			}
			for _, option := range menu.Options {
				if option.Value == value {
					return option.Label
				}
			}
		}
	}
	return ""
}

func truncateYouTubeWatchText(text string, limit int) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit-1]) + "…"
}
