package discord

import (
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
)

const wavelinkWebURL = "https://wavelink-audio-app.zhost.education/home"

func (c *DiscordChannel) handleMediaComponent(s *discordgo.Session, ic *discordgo.InteractionCreate, _ *discordgo.User, parts []string, values []string) {
	if len(parts) == 0 {
		return
	}
	switch parts[0] {
	case "yt":
		if len(parts) < 2 {
			return
		}
		switch parts[1] {
		case "list":
			c.showYouTubeListCard(s, ic, true, false)
		case "unwatch_menu":
			c.showYouTubeUnwatchPicker(s, ic, true, false)
		case "unwatch_pick":
			if len(values) == 1 {
				c.runYouTubeUnwatchCard(s, ic, values[0], true)
			}
		case "sync":
			force := len(parts) >= 3 && parts[2] == "force"
			c.showYouTubeSyncCard(s, ic, "", force, true, false)
		}
	case "wl":
		if len(parts) < 2 {
			return
		}
		switch parts[1] {
		case "stats":
			c.showWaveLinkStatsCard(s, ic, true, false)
		case "list":
			search := ""
			if len(parts) >= 3 {
				search = parts[2]
			}
			c.showWaveLinkListCard(s, ic, search, true, false)
		}
	}
}

func (c *DiscordChannel) showYouTubeListCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("yt_list", nil)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải danh sách nguồn YouTube", err.Error()), ephemeral, deferred,
			uiActionRow(uiButton("ui:media:yt:list", "Thử lại", discordgo.PrimaryButton)))
		return
	}

	pls := uiSlice(out, "watched_playlists")
	recent := uiSlice(out, "recent_imports")
	webURL := uiStr(out, "wavelink_url")
	if webURL == "" {
		webURL = wavelinkWebURL
	}

	var desc strings.Builder
	var unwatchOpts []discordgo.SelectMenuOption

	if len(pls) == 0 {
		desc.WriteString("Hiện chưa có nguồn YouTube nào đang theo dõi.\nBấm **Theo dõi thêm** bên dưới để chọn danh sách phát hoặc Video đã thích.")
	} else {
		desc.WriteString(fmt.Sprintf("Đang theo dõi **%d nguồn YouTube**:\n", len(pls)))
		for _, raw := range pls {
			m, _ := raw.(map[string]any)
			pid := uiStr(m, "id")
			title := uiStr(m, "title")
			if title == "" {
				title = "Danh sách phát YouTube"
			}
			sealed := uiInt(m, "sealed_chunks")
			total := uiInt(m, "total_chunks")
			chunkNote := ""
			if total > 0 {
				chunkNote = fmt.Sprintf(" · Đã đồng bộ %d/%d nhóm", sealed, total)
			}
			desc.WriteString(fmt.Sprintf("• **%s**%s\n", uiOneLine(title, 90), chunkNote))
			if pid != "" && len(pid) <= 100 && len(unwatchOpts) < 25 {
				unwatchOpts = append(unwatchOpts, discordgo.SelectMenuOption{
					Label:       uiOneLine(title, 95),
					Value:       pid,
					Description: "Chọn để ngừng theo dõi nguồn này",
				})
			}
		}
	}

	var fields []*discordgo.MessageEmbedField
	if len(recent) > 0 {
		var rLines []string
		for i := 0; i < min(len(recent), 5); i++ {
			m, _ := recent[i].(map[string]any)
			t := uiStr(m, "title")
			if t == "" {
				t = "Bài âm thanh"
			}
			st := uiStr(m, "status")
			badge := "✅"
			switch st {
			case "duplicate":
				badge = "🔁"
			case "failed":
				badge = "⚠️"
			}
			rLines = append(rLines, fmt.Sprintf("%s %s", badge, uiOneLine(t, 85)))
		}
		fields = append(fields, &discordgo.MessageEmbedField{
			Name:  "Đồng bộ gần đây vào WaveLink",
			Value: strings.Join(rLines, "\n"),
		})
	}

	footer := "Tự động đồng bộ định kỳ vào WaveLink"
	if acct := uiStr(out, "youtube_account"); acct != "" {
		footer = "Tài khoản mặc định: " + acct
	}
	embed := uiEmbed("📺 Nguồn YouTube đang theo dõi", strings.TrimSpace(desc.String()), uiColorPurple, fields, footer)

	var rows []discordgo.MessageComponent
	if len(unwatchOpts) > 0 {
		rows = append(rows, uiSelectMenuRow("ui:media:yt:unwatch_pick", "Ngừng theo dõi một nguồn YouTube...", unwatchOpts))
	}
	rows = append(rows, uiActionRow(
		uiButton("ui:media:yt:sync", "Đồng bộ ngay", discordgo.PrimaryButton),
		uiButton("ui:go:yt-watch", "Theo dõi thêm", discordgo.SuccessButton),
		uiButton("ui:media:yt:list", "Làm mới", discordgo.SecondaryButton),
		uiLinkButton("Mở WaveLink", webURL),
	))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, rows...)
}

func (c *DiscordChannel) showYouTubeUnwatchPicker(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("yt_list", nil)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải danh sách nguồn YouTube", err.Error()), ephemeral, deferred)
		return
	}
	pls := uiSlice(out, "watched_playlists")
	if len(pls) == 0 {
		embed := uiEmbed("📺 Chưa có nguồn YouTube nào", "Hiện không có danh sách phát YouTube nào đang được theo dõi.", uiColorPrimary, nil, "")
		c.sendInteractionCard(s, ic, embed, ephemeral, deferred,
			uiActionRow(uiButton("ui:go:yt-watch", "Theo dõi nguồn mới", discordgo.PrimaryButton)))
		return
	}
	var opts []discordgo.SelectMenuOption
	for _, raw := range pls {
		m, _ := raw.(map[string]any)
		pid := uiStr(m, "id")
		title := uiStr(m, "title")
		if title == "" {
			title = "Danh sách phát YouTube"
		}
		if pid != "" && len(pid) <= 100 {
			opts = append(opts, discordgo.SelectMenuOption{
				Label:       uiOneLine(title, 95),
				Value:       pid,
				Description: "Bấm để ngừng theo dõi nguồn này",
			})
		}
	}
	embed := uiEmbed(
		"🛑 Ngừng theo dõi nguồn YouTube",
		"Chọn tên danh sách phát hoặc Video đã thích từ menu thả xuống để ngừng đồng bộ tự động.",
		uiColorWarn,
		nil,
		"Các bài đã nhập sẵn vào WaveLink vẫn được giữ nguyên",
	)
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred,
		uiSelectMenuRow("ui:media:yt:unwatch_pick", "Chọn nguồn muốn ngừng theo dõi...", opts),
		uiActionRow(
			uiButton("ui:media:yt:list", "Xem danh sách đang theo dõi", discordgo.SecondaryButton),
			uiButton("ui:go:yt-watch", "Theo dõi thêm", discordgo.SecondaryButton),
		))
}

func (c *DiscordChannel) runYouTubeUnwatchCard(s *discordgo.Session, ic *discordgo.InteractionCreate, playlist string, fromComponent bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, false)
	}
	out, err := callUIAPI("yt_unwatch", map[string]any{"playlist": playlist})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể ngừng theo dõi nguồn YouTube", err.Error()), false, deferred,
			uiActionRow(uiButton("ui:media:yt:unwatch_menu", "Chọn lại", discordgo.SecondaryButton)))
		return
	}
	title := uiStr(out, "title")
	if title == "" {
		title = "Danh sách phát YouTube"
	}
	removed := uiBool(out, "removed")
	var embed *discordgo.MessageEmbed
	if removed {
		embed = uiSuccessEmbed("Đã ngừng theo dõi nguồn YouTube", fmt.Sprintf("Hệ thống đã dừng tự động đồng bộ nguồn **%s**.", uiOneLine(title, 120)), "Các bài đã có trên WaveLink không bị ảnh hưởng")
	} else {
		embed = uiEmbed("ℹ️ Nguồn không còn trong danh sách", fmt.Sprintf("Nguồn **%s** hiện không nằm trong danh sách đang theo dõi.", uiOneLine(title, 120)), uiColorPrimary, nil, "")
	}
	c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(
		uiButton("ui:media:yt:list", "Xem nguồn còn lại", discordgo.PrimaryButton),
		uiButton("ui:go:yt-watch", "Theo dõi nguồn khác", discordgo.SecondaryButton),
	))
}

func (c *DiscordChannel) showYouTubeSyncCard(s *discordgo.Session, ic *discordgo.InteractionCreate, playlist string, forceRescan, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPIWithTimeout("yt_sync", map[string]any{
		"playlist":     playlist,
		"force_rescan": forceRescan,
	}, 150*time.Second)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Đồng bộ YouTube thất bại", err.Error()), ephemeral, deferred,
			uiActionRow(uiButton("ui:media:yt:sync", "Thử đồng bộ lại", discordgo.PrimaryButton)))
		return
	}
	scanned := uiInt(out, "playlists_scanned")
	imported := uiInt(out, "imported_count")
	dups := uiInt(out, "duplicate_count")
	failed := uiInt(out, "failed_count")
	pending := uiInt(out, "pending_remaining")
	webURL := uiStr(out, "wavelink_url")
	if webURL == "" {
		webURL = wavelinkWebURL
	}

	var lines []string
	results := uiSlice(out, "results")
	for i := 0; i < min(len(results), 8); i++ {
		m, _ := results[i].(map[string]any)
		title := uiStr(m, "title")
		if title == "" {
			title = "Video YouTube"
		}
		switch uiStr(m, "status") {
		case "duplicate":
			lines = append(lines, fmt.Sprintf("• **%s** — Đã có sẵn", uiOneLine(title, 80)))
		case "failed":
			lines = append(lines, fmt.Sprintf("• **%s** — Chưa nhập được", uiOneLine(title, 80)))
		default:
			if u := uiStr(m, "web_url"); u != "" {
				lines = append(lines, fmt.Sprintf("• [%s](%s) — Đã nhập mới", uiOneLine(title, 80), u))
			} else {
				lines = append(lines, fmt.Sprintf("• **%s** — Đã nhập mới", uiOneLine(title, 80)))
			}
		}
	}
	desc := "Không phát hiện video mới nào cần nhập thêm."
	if len(lines) > 0 {
		desc = strings.Join(lines, "\n")
	} else if scanned == 0 {
		desc = "Chưa có nguồn YouTube nào đang được theo dõi."
	}

	color := uiColorSuccess
	if failed > 0 {
		color = uiColorWarn
	}
	fields := []*discordgo.MessageEmbedField{
		{Name: "Nguồn đã quét", Value: fmt.Sprintf("**%d** nguồn", scanned), Inline: true},
		{Name: "Đã nhập mới", Value: fmt.Sprintf("**%d** bài", imported), Inline: true},
		{Name: "Đã có sẵn", Value: fmt.Sprintf("**%d** bài", dups), Inline: true},
	}
	if pending > 0 || failed > 0 {
		fields = append(fields, &discordgo.MessageEmbedField{
			Name:   "Ghi chú thêm",
			Value:  fmt.Sprintf("Đang chờ lượt sau: **%d** · Lỗi: **%d**", pending, failed),
			Inline: false,
		})
	}

	embed := uiEmbed("🎵 Kết quả đồng bộ YouTube → WaveLink", desc, color, fields, "Hoàn tất đồng bộ vào thư viện WaveLink")
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, uiActionRow(
		uiButton("ui:media:yt:sync", "Đồng bộ lại", discordgo.PrimaryButton),
		uiButton("ui:media:yt:sync:force", "Quét lại toàn bộ", discordgo.SecondaryButton),
		uiButton("ui:media:yt:list", "Nguồn theo dõi", discordgo.SecondaryButton),
		uiLinkButton("Mở WaveLink", webURL),
	))
}

func (c *DiscordChannel) showWaveLinkStatsCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("wl_stats", nil)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể xem thống kê WaveLink", err.Error()), ephemeral, deferred,
			uiActionRow(uiButton("ui:modal:wl-connect", "Kết nối tài khoản WaveLink", discordgo.PrimaryButton)))
		return
	}
	webURL := uiStr(out, "web_url")
	if webURL == "" {
		webURL = wavelinkWebURL
	}
	statsMap := uiMap(out, "stats")
	if dataMap := uiMap(statsMap, "data"); dataMap != nil {
		statsMap = dataMap
	}

	totalAudios := int(firstNumericField(statsMap, "totalAudios", "total_audios", "audioCount", "audios"))
	totalCats := int(firstNumericField(statsMap, "totalCategories", "total_categories", "categoryCount", "categories"))
	totalTags := int(firstNumericField(statsMap, "totalTags", "total_tags", "tagCount", "tags"))
	totalViews := int(firstNumericField(statsMap, "totalViews", "total_views", "views"))

	fields := []*discordgo.MessageEmbedField{
		{Name: "Tổng số bài âm thanh", Value: fmt.Sprintf("**%d** bài", totalAudios), Inline: true},
		{Name: "Danh mục", Value: fmt.Sprintf("**%d** nhóm", totalCats), Inline: true},
		{Name: "Thẻ phân loại", Value: fmt.Sprintf("**%d** thẻ", totalTags), Inline: true},
	}
	if totalViews > 0 {
		fields = append(fields, &discordgo.MessageEmbedField{
			Name:   "Lượt nghe",
			Value:  fmt.Sprintf("**%d** lượt", totalViews),
			Inline: true,
		})
	}
	embed := uiEmbed("🎧 Thống kê thư viện WaveLink", "Tổng quan kho âm thanh và truyện nghe trên WaveLink.", uiColorPurple, fields, "Chọn thao tác bên dưới để duyệt hoặc nhập thêm bài")
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, uiActionRow(
		uiButton("ui:media:wl:list", "Xem thư viện", discordgo.PrimaryButton),
		uiButton("ui:modal:wl-import", "Nhập bài YouTube", discordgo.SuccessButton),
		uiButton("ui:media:yt:sync", "Đồng bộ YouTube", discordgo.SecondaryButton),
		uiLinkButton("Mở WaveLink", webURL),
	))
}

func (c *DiscordChannel) showWaveLinkListCard(s *discordgo.Session, ic *discordgo.InteractionCreate, search string, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("wl_list", map[string]any{"search": search, "limit": 10})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải thư viện WaveLink", err.Error()), ephemeral, deferred)
		return
	}
	webURL := uiStr(out, "web_url")
	if webURL == "" {
		webURL = wavelinkWebURL
	}
	items := extractWaveLinkAudioSlice(out["data"])

	title := "🎵 Thư viện âm thanh WaveLink"
	if strings.TrimSpace(search) != "" {
		title = fmt.Sprintf("🔎 Kết quả WaveLink · %s", uiOneLine(search, 50))
	}
	var desc string
	if len(items) == 0 {
		desc = "Không tìm thấy bài âm thanh nào phù hợp."
	} else {
		var lines []string
		for _, raw := range items {
			m, _ := raw.(map[string]any)
			t := uiStr(m, "title")
			if t == "" {
				t = "Bài âm thanh"
			}
			author := uiStr(m, "author")
			if author == "" {
				author = uiStr(m, "authorName")
			}
			dur := uiStr(m, "formattedDuration")
			if dur == "" {
				dur = uiStr(m, "formatted_duration")
			}
			cat := uiStr(m, "categoryName")
			if cat == "" {
				cat = uiStr(m, "category_name")
			}
			if cat == "" {
				if cm := uiMap(m, "category"); cm != nil {
					cat = uiStr(cm, "name")
				}
			}
			var meta []string
			if author != "" {
				meta = append(meta, author)
			}
			if dur != "" {
				meta = append(meta, dur)
			}
			if cat != "" {
				meta = append(meta, cat)
			}
			metaSuffix := ""
			if len(meta) > 0 {
				metaSuffix = " · _" + uiOneLine(strings.Join(meta, " · "), 70) + "_"
			}
			itemURL := uiStr(m, "web_url")
			if itemURL == "" {
				if id := uiInt(m, "id"); id > 0 {
					itemURL = fmt.Sprintf("https://wavelink-audio-app.zhost.education/player/%d", id)
				}
			}
			if itemURL != "" {
				lines = append(lines, fmt.Sprintf("• [%s](%s)%s", uiOneLine(t, 75), itemURL, metaSuffix))
			} else {
				lines = append(lines, fmt.Sprintf("• **%s**%s", uiOneLine(t, 75), metaSuffix))
			}
		}
		desc = strings.Join(lines, "\n")
	}

	embed := uiEmbed(title, desc, uiColorPurple, nil, fmt.Sprintf("Hiển thị %d bài mới nhất", len(items)))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, uiActionRow(
		uiButton("ui:modal:wl-search", "Tìm bài hát", discordgo.PrimaryButton),
		uiButton("ui:modal:wl-import", "Nhập bài YouTube", discordgo.SuccessButton),
		uiButton("ui:media:wl:stats", "Thống kê", discordgo.SecondaryButton),
		uiLinkButton("Mở WaveLink", webURL),
	))
}

func extractWaveLinkAudioSlice(data any) []any {
	switch v := data.(type) {
	case []any:
		return v
	case map[string]any:
		for _, k := range []string{"data", "audios", "items"} {
			if arr, ok := v[k].([]any); ok {
				return arr
			}
			if sub, ok := v[k].(map[string]any); ok {
				for _, sk := range []string{"audios", "items", "data"} {
					if arr, ok := sub[sk].([]any); ok {
						return arr
					}
				}
			}
		}
	}
	return nil
}

func (c *DiscordChannel) runWaveLinkImportCard(s *discordgo.Session, ic *discordgo.InteractionCreate, rawURL string) {
	deferred := c.deferInteractionResponse(s, ic, false)
	out, err := callUIAPIWithTimeout("wl_import", map[string]any{"url": rawURL}, 60*time.Second)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Nhập video vào WaveLink thất bại", err.Error()), false, deferred,
			uiActionRow(
				uiButton("ui:modal:wl-import", "Thử nhập lại", discordgo.PrimaryButton),
				uiButton("ui:modal:wl-connect", "Kiểm tra tài khoản", discordgo.SecondaryButton),
			))
		return
	}
	res := uiMap(out, "result")
	title := uiStr(res, "title")
	if title == "" {
		title = "Bài âm thanh mới"
	}
	author := uiStr(res, "author")
	cat := uiStr(res, "category_name")
	dur := uiStr(res, "duration")
	itemURL := uiStr(res, "web_url")
	if itemURL == "" {
		itemURL = wavelinkWebURL
	}
	dup := uiBool(res, "duplicate")

	heading := "✅ Đã nhập vào WaveLink"
	if dup {
		heading = "🔁 Bài này đã có sẵn trên WaveLink"
	}
	var fields []*discordgo.MessageEmbedField
	if author != "" {
		fields = append(fields, &discordgo.MessageEmbedField{Name: "Kênh / Tác giả", Value: author, Inline: true})
	}
	if cat != "" {
		fields = append(fields, &discordgo.MessageEmbedField{Name: "Danh mục", Value: cat, Inline: true})
	}
	if dur != "" {
		fields = append(fields, &discordgo.MessageEmbedField{Name: "Thời lượng", Value: dur, Inline: true})
	}
	if tags := uiSlice(res, "tags"); len(tags) > 0 {
		var tList []string
		for _, t := range tags {
			if ts, ok := t.(string); ok && ts != "" {
				tList = append(tList, ts)
			}
		}
		if len(tList) > 0 {
			fields = append(fields, &discordgo.MessageEmbedField{Name: "Thẻ phân loại", Value: strings.Join(tList, ", "), Inline: false})
		}
	}

	embed := uiEmbed(heading, fmt.Sprintf("**%s**", uiOneLine(title, 180)), uiColorSuccess, fields, "Sẵn sàng nghe trên trình phát WaveLink")
	c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(
		uiLinkButton("Nghe trên WaveLink", itemURL),
		uiButton("ui:modal:wl-import", "Nhập bài khác", discordgo.PrimaryButton),
		uiButton("ui:media:wl:list", "Xem thư viện", discordgo.SecondaryButton),
	))
}
