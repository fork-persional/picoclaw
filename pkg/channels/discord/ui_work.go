package discord

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
)

const nineRouterWebURL = "https://9router.stephen.id.vn/dashboard"

var routerProviderOptions = []struct {
	Value string
	Label string
	Desc  string
}{
	{"antigravity", "Antigravity (Google AI)", "Kết nối tài khoản Google Antigravity"},
	{"gemini-cli", "Gemini CLI (Google)", "Kết nối tài khoản Google Gemini CLI"},
	{"claude", "Claude (Anthropic)", "Kết nối tài khoản Claude OAuth"},
	{"codex", "Codex (OpenAI ChatGPT)", "Kết nối tài khoản OpenAI Codex"},
	{"github", "GitHub Copilot", "Kết nối GitHub Copilot (Device Flow)"},
	{"kiro", "Kiro", "Kết nối nhà cung cấp Kiro"},
	{"kimi", "Kimi", "Kết nối nhà cung cấp Kimi"},
	{"qoder", "Qoder", "Kết nối nhà cung cấp Qoder"},
	{"minimax-code", "MiniMax Code", "Kết nối nhà cung cấp MiniMax Code"},
	{"glm", "GLM (Z.ai)", "Kết nối nhà cung cấp GLM"},
}

func (c *DiscordChannel) handleWorkComponent(s *discordgo.Session, ic *discordgo.InteractionCreate, _ *discordgo.User, parts []string, values []string) {
	if len(parts) == 0 {
		return
	}
	switch parts[0] {
	case "weather":
		if len(parts) >= 2 && parts[1] == "set" && len(parts) >= 3 {
			c.runSetWeatherCard(s, ic, strings.ReplaceAll(parts[2], "_", ", "))
			return
		}
		if len(parts) >= 2 && parts[1] == "pick" && len(values) == 1 {
			c.runSetWeatherCard(s, ic, values[0])
			return
		}
		c.showWeatherCard(s, ic, "", true, false)

	case "quota":
		c.showQuotaCard(s, ic, true, false)

	case "gh":
		if len(parts) < 2 {
			return
		}
		switch parts[1] {
		case "list":
			c.showWatchListCard(s, ic, true, false)
		case "unwatch_repo_pick":
			if len(values) == 1 {
				c.runUnwatchRepoCard(s, ic, values[0], true)
			}
		case "unwatch_pr_pick":
			if len(values) == 1 {
				repo, numStr, ok := strings.Cut(values[0], "#")
				if ok {
					num, _ := strconv.Atoi(numStr)
					c.runUnwatchPRCard(s, ic, repo, num, true)
				}
			}
		case "review_pick":
			if len(values) == 1 {
				repo, numStr, ok := strings.Cut(values[0], "#")
				if ok {
					num, _ := strconv.Atoi(numStr)
					c.showPRReviewCard(s, ic, repo, num, true, false)
				}
			}
		case "watch_pr_now":
			if len(parts) >= 3 {
				repo, numStr, ok := strings.Cut(parts[2], "#")
				if ok {
					num, _ := strconv.Atoi(numStr)
					c.runWatchPRCard(s, ic, repo, num)
				}
			}
		case "limit":
			if len(parts) >= 3 {
				lim, _ := strconv.Atoi(parts[2])
				c.runPRLimitCard(s, ic, lim, true)
			} else {
				c.showPRLimitCard(s, ic, true, false)
			}
		}

	case "mem":
		if len(parts) < 2 {
			return
		}
		switch parts[1] {
		case "cat":
			if len(values) == 1 {
				cat := values[0]
				if cat == "all" {
					cat = ""
				}
				c.showMemoryCard(s, ic, cat, true, false)
			}
		case "list":
			cat := ""
			if len(parts) >= 3 {
				cat = parts[2]
			}
			c.showMemoryCard(s, ic, cat, true, false)
		case "forget_pick":
			if len(values) == 1 {
				c.runForgetMemoryCard(s, ic, values[0], true)
			}
		}

	case "notes":
		if len(parts) < 2 {
			return
		}
		switch parts[1] {
		case "cat":
			if len(values) == 1 {
				cat := values[0]
				if cat == "all" {
					cat = ""
				}
				c.showNotesCard(s, ic, "", cat, true, false)
			}
		case "list":
			c.showNotesCard(s, ic, "", "", true, false)
		case "add_cat":
			if len(values) == 1 {
				c.openUIModal(s, ic, "save-note", values[0])
			}
		}
	}
}

// --- Weather ---

func (c *DiscordChannel) showWeatherCard(s *discordgo.Session, ic *discordgo.InteractionCreate, locations string, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("weather_get", map[string]any{"locations": locations})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể xem dự báo thời tiết", err.Error()), ephemeral, deferred,
			uiActionRow(uiButton("ui:work:weather", "Thử lại", discordgo.PrimaryButton)))
		return
	}
	rep := uiMap(out, "report")
	locs := uiSlice(rep, "locations")
	var fields []*discordgo.MessageEmbedField
	for _, raw := range locs {
		m, _ := raw.(map[string]any)
		locName := uiStr(m, "location")
		temp := uiFloat(m, "current_temp_c")
		cond := uiStr(m, "current_condition")
		minC := uiFloat(m, "today_min_c")
		maxC := uiFloat(m, "today_max_c")
		rain := uiInt(m, "rain_chance_pct")
		wind := uiFloat(m, "wind_kmh")
		val := fmt.Sprintf("**%.1f°C** · %s\nThấp/Cao: **%.0f–%.0f°C** · Mưa: **%d%%** · Gió: **%.0f km/h**", temp, cond, minC, maxC, rain, wind)
		if tCond := uiStr(m, "tomorrow_condition"); tCond != "" {
			val += fmt.Sprintf("\nNgày mai: **%.0f–%.0f°C** · %s (%d%% mưa)", uiFloat(m, "tomorrow_min_c"), uiFloat(m, "tomorrow_max_c"), tCond, uiInt(m, "tomorrow_rain_pct"))
		}
		fields = append(fields, &discordgo.MessageEmbedField{Name: "📍 " + locName, Value: val, Inline: false})
	}
	desc := ""
	if len(fields) == 0 {
		desc = "Chưa có dữ liệu thời tiết cho khu vực đã chọn."
	}
	embed := uiEmbed("🌦️ Dự báo thời tiết hôm nay", desc, uiColorSky, fields, "Cập nhật lúc "+uiStr(rep, "checked_at"))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, uiActionRow(
		uiButton("ui:work:weather", "Làm mới", discordgo.PrimaryButton),
		uiButton("ui:modal:weather-custom", "Xem khu vực khác", discordgo.SecondaryButton),
		uiButton("ui:go:set-weather", "Đổi khu vực mặc định", discordgo.SecondaryButton),
	))
}

func (c *DiscordChannel) showSetWeatherPicker(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent bool) {
	opts := []discordgo.SelectMenuOption{
		{Label: "Thủ Đức & Quận 1 (TP.HCM)", Value: "Thủ Đức, Quận 1", Description: "Khu vực mặc định tại TP.HCM"},
		{Label: "TP. Hồ Chí Minh", Value: "TP.HCM", Description: "Dự báo chung khu vực TP.HCM"},
		{Label: "Hà Nội", Value: "Hà Nội", Description: "Dự báo khu vực Thủ đô Hà Nội"},
		{Label: "Đà Nẵng", Value: "Đà Nẵng", Description: "Dự báo khu vực Đà Nẵng"},
		{Label: "Đà Lạt", Value: "Đà Lạt", Description: "Dự báo khu vực Đà Lạt"},
	}
	embed := uiEmbed(
		"📍 Cài đặt khu vực thời tiết mặc định",
		"Chọn nhanh khu vực mặc định từ danh sách hoặc bấm **Tự nhập khu vực** để điền địa điểm bất kỳ.",
		uiColorSky,
		nil,
		"Áp dụng cho dự báo thời tiết và bản tin hằng ngày",
	)
	c.sendInteractionCard(s, ic, embed, true, fromComponent && c.deferComponentUpdate(s, ic),
		uiSelectMenuRow("ui:work:weather:pick", "Chọn khu vực mặc định...", opts),
		uiActionRow(
			uiButton("ui:modal:weather-set", "Tự nhập khu vực", discordgo.PrimaryButton),
			uiButton("ui:work:weather", "Xem thời tiết ngay", discordgo.SecondaryButton),
		))
}

func (c *DiscordChannel) runSetWeatherCard(s *discordgo.Session, ic *discordgo.InteractionCreate, locations string) {
	deferred := c.deferInteractionResponse(s, ic, false)
	out, err := callUIAPI("weather_set", map[string]any{"locations": locations})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể lưu khu vực thời tiết", err.Error()), false, deferred)
		return
	}
	saved := uiStr(out, "saved_locations")
	embed := uiSuccessEmbed("Đã cập nhật khu vực thời tiết", fmt.Sprintf("Khu vực mặc định mới: **%s**.", saved), "Sẽ tự động dùng cho các bản tin thời tiết tiếp theo")
	c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(
		uiButton("ui:work:weather", "Xem thời tiết ngay", discordgo.PrimaryButton),
		uiButton("ui:modal:weather-set", "Đổi lại khu vực", discordgo.SecondaryButton),
	))
}

// --- 9Router Quota & OAuth ---

func (c *DiscordChannel) showQuotaCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("router_quota", nil)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể kiểm tra hạn mức AI", err.Error()), ephemeral, deferred,
			uiActionRow(
				uiButton("ui:work:quota", "Thử lại", discordgo.PrimaryButton),
				uiLinkButton("Mở bảng 9Router", nineRouterWebURL),
			))
		return
	}
	dashURL := uiStr(out, "dashboard_url")
	if dashURL == "" {
		dashURL = nineRouterWebURL
	}
	summary := uiMap(out, "summary")
	totalAccts := uiInt(summary, "total_accounts")
	cards := uiSlice(out, "by_account")

	var attention, healthy []string
	hasRed := false
	for _, raw := range cards {
		m, _ := raw.(map[string]any)
		handle := uiStr(m, "handle")
		prov := uiStr(m, "provider")
		st := uiStr(m, "status")
		pp := uiMap(m, "primary_pool")
		pct := uiInt(pp, "pct")
		mc := uiInt(pp, "model_count")
		rst := uiStr(pp, "reset_ict")
		msum := uiStr(pp, "models_summary")
		others := uiSlice(m, "other_pools")
		var otherStrs []string
		for _, o := range others {
			if osStr, ok := o.(string); ok && osStr != "" {
				otherStrs = append(otherStrs, osStr)
			}
		}

		label := handle
		if prov != "" && !strings.EqualFold(prov, "Antigravity") {
			label = fmt.Sprintf("%s · %s", handle, prov)
		}
		if st == "ok" {
			extra := ""
			if len(otherStrs) > 0 {
				extra = " _(" + strings.Join(otherStrs, " · ") + ")_"
			}
			healthy = append(healthy, fmt.Sprintf("• **%s** — **%d%%**%s", label, pct, extra))
		} else {
			badge := "🟡"
			if st == "red" {
				badge = "🔴"
				hasRed = true
			}
			rstPart := ""
			if rst != "" {
				rstPart = " · làm mới " + rst
			}
			line := fmt.Sprintf("%s **%s** — **%d%%** (%d mô hình%s)", badge, label, pct, mc, rstPart)
			if msum != "" {
				line += "\n  _" + uiOneLine(msum, 90) + "_"
			}
			attention = append(attention, line)
		}
	}

	color := uiColorSuccess
	if hasRed {
		color = uiColorDanger
	} else if len(attention) > 0 {
		color = uiColorWarn
	}

	var fields []*discordgo.MessageEmbedField
	if len(attention) > 0 {
		fields = append(fields, &discordgo.MessageEmbedField{
			Name:  fmt.Sprintf("⚠️ Cần chú ý (%d)", len(attention)),
			Value: strings.Join(attention, "\n"),
		})
	}
	if len(healthy) > 0 {
		fields = append(fields, &discordgo.MessageEmbedField{
			Name:  fmt.Sprintf("🟢 Ổn định (%d)", len(healthy)),
			Value: strings.Join(healthy, "\n"),
		})
	}
	desc := ""
	if len(fields) == 0 {
		desc = "Chưa có tài khoản AI nào được kết nối trên 9Router."
	}

	embed := uiEmbed(fmt.Sprintf("⚡ Hạn mức AI 9Router · %d tài khoản", totalAccts), desc, color, fields, "Cập nhật lúc "+uiStr(out, "checked_at"))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, uiActionRow(
		uiButton("ui:work:quota", "Làm mới", discordgo.PrimaryButton),
		uiButton("ui:go:router-oauth", "Thêm tài khoản OAuth", discordgo.SuccessButton),
		uiButton("ui:modal:router-add-key", "Thêm API Key", discordgo.SecondaryButton),
		uiLinkButton("Mở bảng 9Router", dashURL),
	))
}

func (c *DiscordChannel) handleRouterComponent(s *discordgo.Session, ic *discordgo.InteractionCreate, _ *discordgo.User, parts []string, values []string) {
	if len(parts) == 0 {
		return
	}
	switch parts[0] {
	case "pick":
		if len(values) == 1 {
			c.startRouterOAuthCard(s, ic, values[0], true)
		}
	case "picker":
		c.showRouterOAuthPicker(s, ic, true)
	}
}

func (c *DiscordChannel) showRouterOAuthPicker(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent bool) {
	opts := make([]discordgo.SelectMenuOption, 0, len(routerProviderOptions))
	for _, p := range routerProviderOptions {
		opts = append(opts, discordgo.SelectMenuOption{
			Label:       p.Label,
			Value:       p.Value,
			Description: p.Desc,
		})
	}
	embed := uiEmbed(
		"🔑 Kết nối nhà cung cấp AI (9Router)",
		"Chọn nhà cung cấp AI từ danh sách bên dưới để lấy liên kết đăng nhập 1 chạm.",
		uiColorPrimary,
		nil,
		"Hỗ trợ kết nối nhiều tài khoản xoay vòng tự động",
	)
	c.sendInteractionCard(s, ic, embed, true, fromComponent && c.deferComponentUpdate(s, ic),
		uiSelectMenuRow("ui:router:pick", "Chọn nhà cung cấp AI...", opts),
		uiActionRow(
			uiButton("ui:modal:router-add-key", "Thêm API Key thủ công", discordgo.SecondaryButton),
			uiButton("ui:work:quota", "Xem hạn mức hiện tại", discordgo.SecondaryButton),
		))
}

func (c *DiscordChannel) startRouterOAuthCard(s *discordgo.Session, ic *discordgo.InteractionCreate, provider string, fromComponent bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, true)
	}
	out, err := callVaultInternalAPI("/internal/vault/router/oauth-start", map[string]string{
		"provider":   provider,
		"channel_id": ic.ChannelID,
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể khởi tạo kết nối AI", err.Error()), true, deferred,
			uiActionRow(uiButton("ui:router:picker", "Chọn nhà cung cấp khác", discordgo.PrimaryButton)))
		return
	}
	provLabel := uiStr(out, "provider_label")
	if provLabel == "" {
		provLabel = provider
	}
	flowType := uiStr(out, "flow_type")
	authURL := uiStr(out, "auth_url")
	portalURL := uiStr(out, "portal_url")
	userCode := uiStr(out, "user_code")
	sid := uiStr(out, "session_id")

	var desc string
	var fields []*discordgo.MessageEmbedField
	if flowType == "device" {
		desc = fmt.Sprintf("Mở trang đăng nhập **%s** bằng nút bên dưới và nhập mã xác nhận. Hệ thống đang tự động chờ hoàn tất.", provLabel)
		if userCode != "" {
			fields = append(fields, &discordgo.MessageEmbedField{Name: "Mã xác nhận thiết bị", Value: "**`" + userCode + "`**", Inline: true})
		}
	} else {
		desc = fmt.Sprintf("1. Bấm **Đăng nhập %s** bên dưới để cấp quyền.\n2. Sau khi đăng nhập xong, nếu trình duyệt chuyển về trang `localhost`, hãy bấm **Dán link hoàn tất** để lưu ngay vào 9Router.", provLabel)
	}
	embed := uiEmbed("🔑 Kết nối "+provLabel+" → 9Router", desc, uiColorPrimary, fields, "Phiên đăng nhập có hiệu lực 15 phút")

	var row1 []discordgo.MessageComponent
	if authURL != "" {
		row1 = append(row1, uiLinkButton("Đăng nhập "+provLabel, authURL))
	}
	if portalURL != "" {
		row1 = append(row1, uiLinkButton("Mở cổng hỗ trợ", portalURL))
	}
	if flowType != "device" && sid != "" {
		row1 = append(row1, uiButton("ui:modal:router-paste:"+sid, "Dán link hoàn tất", discordgo.PrimaryButton))
	}
	row2 := uiActionRow(
		uiButton("ui:router:picker", "Đổi nhà cung cấp", discordgo.SecondaryButton),
		uiButton("ui:work:quota", "Xem hạn mức AI", discordgo.SecondaryButton),
	)
	c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(row1...), row2)
}

func (c *DiscordChannel) runRouterOAuthFinishCard(s *discordgo.Session, ic *discordgo.InteractionCreate, sid, callbackURL string) {
	deferred := c.deferInteractionResponse(s, ic, true)
	out, err := callVaultInternalAPI("/internal/vault/router/oauth-finish", map[string]string{
		"session_id":   sid,
		"callback_url": callbackURL,
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Hoàn tất kết nối AI thất bại", err.Error()), true, deferred,
			uiActionRow(
				uiButton("ui:modal:router-paste:"+sid, "Dán lại link", discordgo.PrimaryButton),
				uiButton("ui:router:picker", "Tạo phiên mới", discordgo.SecondaryButton),
			))
		return
	}
	msg := uiStr(out, "message")
	if msg == "" {
		msg = "Đã kết nối tài khoản AI vào 9Router thành công."
	}
	embed := uiSuccessEmbed("Kết nối nhà cung cấp AI thành công", msg, "Tài khoản mới đã sẵn sàng phục vụ")
	c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
		uiButton("ui:work:quota", "Xem hạn mức AI ngay", discordgo.PrimaryButton),
		uiLinkButton("Mở bảng 9Router", nineRouterWebURL),
	))
}

// --- GitHub Watch & PR ---

func (c *DiscordChannel) showWatchListCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("watch_list", nil)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải danh sách theo dõi GitHub", err.Error()), ephemeral, deferred)
		return
	}
	repos := uiSlice(out, "watched_repos")
	prs := uiSlice(out, "watched_prs")
	limit := uiInt(out, "pr_daily_limit")

	var fields []*discordgo.MessageEmbedField
	if len(repos) > 0 {
		var rLines []string
		for _, raw := range repos {
			m, _ := raw.(map[string]any)
			r := uiStr(m, "repo")
			rLines = append(rLines, fmt.Sprintf("• [%s](https://github.com/%s)", r, r))
		}
		fields = append(fields, &discordgo.MessageEmbedField{
			Name:  fmt.Sprintf("📦 Kho mã nguồn đang theo dõi (%d)", len(repos)),
			Value: strings.Join(rLines, "\n"),
		})
	}
	if len(prs) > 0 {
		var pLines []string
		for _, raw := range prs {
			m, _ := raw.(map[string]any)
			r := uiStr(m, "repo")
			n := uiInt(m, "pr_number")
			cnt := uiInt(m, "today_count")
			pLines = append(pLines, fmt.Sprintf("• [%s · PR #%d](https://github.com/%s/pull/%d) — hôm nay **%d/%d** lượt", r, n, r, n, cnt, limit))
		}
		fields = append(fields, &discordgo.MessageEmbedField{
			Name:  fmt.Sprintf("🔀 Pull Request theo dõi riêng (%d)", len(prs)),
			Value: strings.Join(pLines, "\n"),
		})
	}
	desc := ""
	if len(fields) == 0 {
		desc = "Chưa có kho mã nguồn hoặc Pull Request nào đang được theo dõi."
	}
	embed := uiEmbed("🔀 Danh sách theo dõi GitHub", desc, uiColorPrimary, fields, fmt.Sprintf("Giới hạn thông báo hiện tại: %d lượt/PR mỗi ngày", limit))

	row1 := uiActionRow(
		uiButton("ui:modal:watch-repo", "Theo dõi Repo", discordgo.SuccessButton),
		uiButton("ui:modal:watch-pr", "Theo dõi PR", discordgo.PrimaryButton),
		uiButton("ui:go:pr-review", "Xem chi tiết PR", discordgo.SecondaryButton),
		uiButton("ui:work:gh:limit", fmt.Sprintf("Giới hạn (%d/ngày)", limit), discordgo.SecondaryButton),
	)
	row2 := uiActionRow(
		uiButton("ui:go:unwatch-repo", "Bỏ theo dõi Repo", discordgo.SecondaryButton),
		uiButton("ui:go:unwatch-pr", "Bỏ theo dõi PR", discordgo.SecondaryButton),
		uiButton("ui:work:gh:list", "Làm mới", discordgo.SecondaryButton),
	)
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, row1, row2)
}

func (c *DiscordChannel) runWatchRepoCard(s *discordgo.Session, ic *discordgo.InteractionCreate, repo string) {
	deferred := c.deferInteractionResponse(s, ic, false)
	out, err := callUIAPI("watch_repo", map[string]any{"repo": repo})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể theo dõi kho GitHub", err.Error()), false, deferred,
			uiActionRow(uiButton("ui:modal:watch-repo", "Nhập lại", discordgo.PrimaryButton)))
		return
	}
	norm := uiStr(out, "repo")
	embed := uiSuccessEmbed("Đã thêm kho theo dõi GitHub", fmt.Sprintf("Hệ thống sẽ tự động thông báo khi có Pull Request hoặc commit mới trên **%s**.", norm), "")
	c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(
		uiLinkButton("Mở trên GitHub", "https://github.com/"+norm),
		uiButton("ui:work:gh:list", "Danh sách theo dõi", discordgo.PrimaryButton),
		uiButton("ui:modal:watch-repo", "Thêm repo khác", discordgo.SecondaryButton),
	))
}

func (c *DiscordChannel) showUnwatchRepoPicker(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("watch_list", nil)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải danh sách kho", err.Error()), ephemeral, deferred)
		return
	}
	repos := uiSlice(out, "watched_repos")
	if len(repos) == 0 {
		c.sendInteractionCard(s, ic, uiEmbed("📦 Chưa có kho nào đang theo dõi", "Danh sách kho theo dõi hiện đang trống.", uiColorPrimary, nil, ""), ephemeral, deferred,
			uiActionRow(uiButton("ui:modal:watch-repo", "Theo dõi Repo mới", discordgo.PrimaryButton)))
		return
	}
	var opts []discordgo.SelectMenuOption
	for _, raw := range repos {
		m, _ := raw.(map[string]any)
		r := uiStr(m, "repo")
		if r != "" {
			opts = append(opts, discordgo.SelectMenuOption{Label: uiOneLine(r, 95), Value: r, Description: "Bấm để ngừng theo dõi kho này"})
		}
	}
	embed := uiEmbed("🛑 Bỏ theo dõi kho mã nguồn", "Chọn kho GitHub bạn muốn ngừng nhận thông báo từ menu bên dưới.", uiColorWarn, nil, "")
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred,
		uiSelectMenuRow("ui:work:gh:unwatch_repo_pick", "Chọn kho muốn bỏ theo dõi...", opts),
		uiActionRow(uiButton("ui:work:gh:list", "Quay lại danh sách", discordgo.SecondaryButton)))
}

func (c *DiscordChannel) runUnwatchRepoCard(s *discordgo.Session, ic *discordgo.InteractionCreate, repo string, fromComponent bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, false)
	}
	out, err := callUIAPI("unwatch_repo", map[string]any{"repo": repo})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Bỏ theo dõi kho thất bại", err.Error()), false, deferred)
		return
	}
	norm := uiStr(out, "repo")
	embed := uiSuccessEmbed("Đã bỏ theo dõi kho GitHub", fmt.Sprintf("Hệ thống đã dừng theo dõi kho **%s**.", norm), "")
	c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(
		uiButton("ui:work:gh:list", "Xem danh sách còn lại", discordgo.PrimaryButton),
		uiButton("ui:modal:watch-repo", "Theo dõi repo khác", discordgo.SecondaryButton),
	))
}

func (c *DiscordChannel) runWatchPRCard(s *discordgo.Session, ic *discordgo.InteractionCreate, repo string, prNumber int) {
	deferred := c.deferInteractionResponse(s, ic, false)
	out, err := callUIAPI("watch_pr", map[string]any{"repo": repo, "pr_number": prNumber})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể theo dõi Pull Request", err.Error()), false, deferred,
			uiActionRow(uiButton("ui:modal:watch-pr", "Nhập lại", discordgo.PrimaryButton)))
		return
	}
	norm := uiStr(out, "repo")
	num := uiInt(out, "pr_number")
	embed := uiSuccessEmbed("Đã theo dõi Pull Request", fmt.Sprintf("Đang theo dõi **PR #%d** trên kho **%s**.", num, norm), "")
	c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(
		uiLinkButton("Mở trên GitHub", fmt.Sprintf("https://github.com/%s/pull/%d", norm, num)),
		uiButton("ui:work:gh:list", "Danh sách theo dõi", discordgo.PrimaryButton),
	))
}

func (c *DiscordChannel) showUnwatchPRPicker(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("watch_list", nil)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải danh sách PR", err.Error()), ephemeral, deferred)
		return
	}
	prs := uiSlice(out, "watched_prs")
	if len(prs) == 0 {
		c.sendInteractionCard(s, ic, uiEmbed("🔀 Chưa có PR theo dõi riêng", "Danh sách Pull Request theo dõi riêng hiện đang trống.", uiColorPrimary, nil, ""), ephemeral, deferred,
			uiActionRow(uiButton("ui:modal:watch-pr", "Theo dõi PR mới", discordgo.PrimaryButton)))
		return
	}
	var opts []discordgo.SelectMenuOption
	for _, raw := range prs {
		m, _ := raw.(map[string]any)
		r := uiStr(m, "repo")
		n := uiInt(m, "pr_number")
		val := fmt.Sprintf("%s#%d", r, n)
		if r != "" && n > 0 && len(val) <= 100 {
			opts = append(opts, discordgo.SelectMenuOption{
				Label:       uiOneLine(fmt.Sprintf("%s · PR #%d", r, n), 95),
				Value:       val,
				Description: "Bấm để ngừng theo dõi Pull Request này",
			})
		}
	}
	embed := uiEmbed("🛑 Bỏ theo dõi Pull Request", "Chọn Pull Request bạn muốn ngừng theo dõi từ danh sách bên dưới.", uiColorWarn, nil, "")
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred,
		uiSelectMenuRow("ui:work:gh:unwatch_pr_pick", "Chọn Pull Request muốn bỏ theo dõi...", opts),
		uiActionRow(uiButton("ui:work:gh:list", "Quay lại danh sách", discordgo.SecondaryButton)))
}

func (c *DiscordChannel) runUnwatchPRCard(s *discordgo.Session, ic *discordgo.InteractionCreate, repo string, num int, fromComponent bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, false)
	}
	out, err := callUIAPI("unwatch_pr", map[string]any{"repo": repo, "pr_number": num})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Bỏ theo dõi PR thất bại", err.Error()), false, deferred)
		return
	}
	norm := uiStr(out, "repo")
	embed := uiSuccessEmbed("Đã bỏ theo dõi Pull Request", fmt.Sprintf("Đã dừng theo dõi **PR #%d** trên kho **%s**.", uiInt(out, "pr_number"), norm), "")
	c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(
		uiButton("ui:work:gh:list", "Xem danh sách theo dõi", discordgo.PrimaryButton),
	))
}

func (c *DiscordChannel) showPRReviewPicker(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, _ := callUIAPI("watch_list", nil)
	prs := uiSlice(out, "watched_prs")
	var opts []discordgo.SelectMenuOption
	for _, raw := range prs {
		m, _ := raw.(map[string]any)
		r := uiStr(m, "repo")
		n := uiInt(m, "pr_number")
		val := fmt.Sprintf("%s#%d", r, n)
		if r != "" && n > 0 && len(val) <= 100 {
			opts = append(opts, discordgo.SelectMenuOption{
				Label:       uiOneLine(fmt.Sprintf("%s · PR #%d", r, n), 95),
				Value:       val,
				Description: "Xem trạng thái, nhánh và thay đổi",
			})
		}
	}
	embed := uiEmbed("🔍 Xem thông tin Pull Request", "Chọn Pull Request đang theo dõi bên dưới hoặc bấm **Nhập link PR** để kiểm tra nhanh bất kỳ PR nào.", uiColorPrimary, nil, "")
	var rows []discordgo.MessageComponent
	if len(opts) > 0 {
		rows = append(rows, uiSelectMenuRow("ui:work:gh:review_pick", "Chọn Pull Request cần xem...", opts))
	}
	rows = append(rows, uiActionRow(
		uiButton("ui:modal:pr-review", "Nhập link / số PR", discordgo.PrimaryButton),
		uiButton("ui:work:gh:list", "Danh sách theo dõi", discordgo.SecondaryButton),
	))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, rows...)
}

func (c *DiscordChannel) showPRReviewCard(s *discordgo.Session, ic *discordgo.InteractionCreate, repo string, prNumber int, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("pr_review", map[string]any{"repo": repo, "pr_number": prNumber})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể đọc thông tin Pull Request", err.Error()), ephemeral, deferred,
			uiActionRow(uiButton("ui:modal:pr-review", "Nhập lại", discordgo.PrimaryButton)))
		return
	}
	pr := uiMap(out, "pr")
	title := uiStr(pr, "title")
	repoName := uiStr(pr, "repo")
	num := uiInt(pr, "number")
	state := uiStr(pr, "state")
	author := uiStr(pr, "author")
	head := uiStr(pr, "head_branch")
	base := uiStr(pr, "base_branch")
	prURL := uiStr(pr, "url")
	files := uiInt(pr, "changed_files")
	adds := uiInt(pr, "additions")
	dels := uiInt(pr, "deletions")

	stateLabel := state
	switch strings.ToLower(state) {
	case "open":
		stateLabel = "🟢 Đang mở"
	case "merged":
		stateLabel = "🟣 Đã gộp"
	case "closed":
		stateLabel = "⚪ Đã đóng"
	}

	embed := uiEmbed(
		fmt.Sprintf("🔀 %s", uiOneLine(title, 180)),
		fmt.Sprintf("Kho mã nguồn: **%s** · Pull Request **#%d**", repoName, num),
		uiColorPrimary,
		[]*discordgo.MessageEmbedField{
			{Name: "Trạng thái", Value: stateLabel, Inline: true},
			{Name: "Tác giả", Value: author, Inline: true},
			{Name: "Thay đổi", Value: fmt.Sprintf("**%d** tệp (+%d / -%d)", files, adds, dels), Inline: true},
			{Name: "Nhánh", Value: fmt.Sprintf("%s → %s", head, base), Inline: false},
		},
		"Thông tin trực tiếp từ GitHub",
	)
	var btns []discordgo.MessageComponent
	if prURL != "" {
		btns = append(btns, uiLinkButton("Mở trên GitHub", prURL))
	}
	watchVal := fmt.Sprintf("%s#%d", repoName, num)
	if len("ui:work:gh:watch_pr_now:"+watchVal) <= 100 {
		btns = append(btns, uiButton("ui:work:gh:watch_pr_now:"+watchVal, "Theo dõi PR này", discordgo.SuccessButton))
	}
	btns = append(btns, uiButton("ui:work:gh:list", "Danh sách theo dõi", discordgo.SecondaryButton))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, uiActionRow(btns...))
}

func (c *DiscordChannel) showPRLimitCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, _ := callUIAPI("watch_list", nil)
	cur := uiInt(out, "pr_daily_limit")
	if cur <= 0 {
		cur = 5
	}
	embed := uiEmbed(
		"🔔 Giới hạn thông báo Pull Request mỗi ngày",
		fmt.Sprintf("Mức hiện tại: **%d lượt/PR/ngày**.\nChọn nhanh mức giới hạn mới bằng nút bấm bên dưới:", cur),
		uiColorPrimary,
		nil,
		"Giúp tránh nhận quá nhiều thông báo lặp lại trong ngày",
	)
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, uiActionRow(
		uiButton("ui:work:gh:limit:3", "3 lượt/ngày", styleIf(cur == 3)),
		uiButton("ui:work:gh:limit:5", "5 lượt/ngày", styleIf(cur == 5)),
		uiButton("ui:work:gh:limit:10", "10 lượt/ngày", styleIf(cur == 10)),
		uiButton("ui:work:gh:limit:15", "15 lượt/ngày", styleIf(cur == 15)),
		uiButton("ui:work:gh:limit:20", "20 lượt/ngày", styleIf(cur == 20)),
	))
}

func (c *DiscordChannel) runPRLimitCard(s *discordgo.Session, ic *discordgo.InteractionCreate, limit int, fromComponent bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, false)
	}
	if _, err := callUIAPI("pr_limit_set", map[string]any{"limit": limit}); err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể đổi giới hạn thông báo", err.Error()), false, deferred)
		return
	}
	embed := uiSuccessEmbed("Đã cập nhật giới hạn thông báo", fmt.Sprintf("Giới hạn mới: tối đa **%d lượt/PR mỗi ngày**.", limit), "")
	c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(
		uiButton("ui:work:gh:limit", "Đổi mức khác", discordgo.SecondaryButton),
		uiButton("ui:work:gh:list", "Xem danh sách theo dõi", discordgo.PrimaryButton),
	))
}

// --- Jira & Lark ---

func (c *DiscordChannel) showJiraCard(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, filter string, fromComponent, ephemeral bool) {
	if filter == "" {
		filter = "active"
	}
	var deferred bool
	wrongChannel := c.requiresCommandChannel(ic.GuildID, ic.ChannelID, "jira")
	if fromComponent && (!wrongChannel || isEphemeralUIMessage(ic)) {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral || wrongChannel)
	}
	if !deferred {
		return
	}
	out, err := callUIAPI("jira_issues", map[string]any{"filter": filter})
	if err == nil && uiBool(out, "fallback_to_agent") {
		if wrongChannel {
			c.offerCommandChannel(s, ic, user, "jira", fmt.Sprintf("/jira filter=%q", filter), nil, deferred)
			return
		}
		c.ensureUIStore().setPendingCommand(ic.ChannelID, "jira")
		embed := uiEmbed("📌 Công việc Jira", fmt.Sprintf("Đang tải danh sách công việc Jira (**%s**), kết quả sẽ hiển thị ngay tại kênh này.", friendlyJiraFilter(filter)), uiColorPrimary, nil, "")
		c.sendInteractionCard(s, ic, embed, ephemeral, deferred)
		c.dispatchSlashCommand(ic, user, fmt.Sprintf("/jira filter=%q", filter))
		return
	}
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải công việc Jira", err.Error()), ephemeral, deferred,
			uiActionRow(uiButton("ui:jira:"+filter, "Thử lại", discordgo.PrimaryButton)))
		return
	}
	issues := uiSlice(out, "issues")
	baseURL := uiStr(out, "base_url")
	var lines []string
	var opts []discordgo.SelectMenuOption
	for _, raw := range issues {
		m, _ := raw.(map[string]any)
		key := uiStr(m, "key")
		summary := uiStr(m, "summary")
		status := uiStr(m, "status")
		prio := uiStr(m, "priority")
		due := uiStr(m, "due_date")
		u := uiStr(m, "url")
		meta := status
		if prio != "" {
			meta += " · " + prio
		}
		if due != "" {
			meta += " · hạn " + due
		}
		if u != "" {
			lines = append(lines, fmt.Sprintf("• [%s](%s)\n  _%s_", uiOneLine(summary, 95), u, meta))
		} else {
			lines = append(lines, fmt.Sprintf("• **%s**\n  _%s_", uiOneLine(summary, 95), meta))
		}
		if key != "" && len(opts) < 25 {
			opts = append(opts, discordgo.SelectMenuOption{
				Label:       uiOneLine(summary, 95),
				Value:       key,
				Description: uiOneLine(meta, 95),
			})
		}
	}
	desc := fmt.Sprintf("Không có công việc Jira nào trong mục **%s**.", friendlyJiraFilter(filter))
	if len(lines) > 0 {
		desc = strings.Join(lines, "\n\n")
	}
	embed := uiEmbed(fmt.Sprintf("📌 Công việc Jira · %s (%d)", friendlyJiraFilter(filter), len(issues)), desc, uiColorSky, nil, "Chọn công việc bên dưới để xem mô tả và bình luận chi tiết")
	var rows []discordgo.MessageComponent
	if len(opts) > 0 {
		rows = append(rows, uiSelectMenuRow("ui:jira:detail", "Xem chi tiết một công việc Jira...", opts))
	}
	filterRow := []discordgo.MessageComponent{
		uiButton("ui:jira:active", "Đang xử lý", styleIf(filter == "active")),
		uiButton("ui:jira:todo", "Cần làm", styleIf(filter == "todo")),
		uiButton("ui:jira:in_progress", "Đang thực hiện", styleIf(filter == "in_progress")),
		uiButton("ui:jira:all", "Tất cả", styleIf(filter == "all")),
	}
	if baseURL != "" {
		filterRow = append(filterRow, uiLinkButton("Mở Jira", baseURL))
	}
	rows = append(rows, uiActionRow(filterRow...))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, rows...)
}

func (c *DiscordChannel) showJiraDetailCard(s *discordgo.Session, ic *discordgo.InteractionCreate, issueKey string, fromComponent bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, false)
	}
	out, err := callUIAPI("jira_detail", map[string]any{"issue_key": issueKey})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể xem chi tiết công việc Jira", err.Error()), false, deferred)
		return
	}
	d := uiMap(out, "detail")
	summary := uiStr(d, "summary")
	desc := uiStr(d, "description_md")
	if desc == "" {
		desc = "_(Không có mô tả chi tiết)_"
	}
	fields := []*discordgo.MessageEmbedField{
		{Name: "Trạng thái", Value: uiStr(d, "status"), Inline: true},
		{Name: "Độ ưu tiên", Value: uiStr(d, "priority"), Inline: true},
	}
	if due := uiStr(d, "due_date"); due != "" {
		fields = append(fields, &discordgo.MessageEmbedField{Name: "Hạn hoàn thành", Value: due, Inline: true})
	}
	if comments := uiSlice(d, "recent_comments"); len(comments) > 0 {
		var cLines []string
		for _, raw := range comments {
			cm, _ := raw.(map[string]any)
			cLines = append(cLines, fmt.Sprintf("• **%s**: %s", uiStr(cm, "author"), uiOneLine(uiStr(cm, "body"), 140)))
		}
		fields = append(fields, &discordgo.MessageEmbedField{Name: "Bình luận gần đây", Value: strings.Join(cLines, "\n")})
	}
	embed := uiEmbed("📌 "+uiOneLine(summary, 180), uiTruncate(desc, 2200), uiColorSky, fields, "Công việc Jira")
	var btns []discordgo.MessageComponent
	if u := uiStr(d, "url"); u != "" {
		btns = append(btns, uiLinkButton("Mở trên Jira", u))
	}
	btns = append(btns, uiButton("ui:jira:active", "Quay lại danh sách", discordgo.SecondaryButton))
	c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(btns...))
}

func (c *DiscordChannel) showLarkCard(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, date string, days int, fromComponent, ephemeral bool) {
	if days < 1 {
		days = 1
	}
	if days > 7 {
		days = 7
	}
	var deferred bool
	wrongChannel := c.requiresCommandChannel(ic.GuildID, ic.ChannelID, "lark")
	if fromComponent && (!wrongChannel || isEphemeralUIMessage(ic)) {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral || wrongChannel)
	}
	if !deferred {
		return
	}
	out, err := callUIAPI("lark_schedule", map[string]any{"date": date, "days": days})
	if err == nil && uiBool(out, "fallback_to_agent") {
		cmd := fmt.Sprintf("/lark days=%d", days)
		if date != "" {
			cmd = fmt.Sprintf("/lark date=%q days=%d", date, days)
		}
		if wrongChannel {
			c.offerCommandChannel(s, ic, user, "lark", cmd, nil, deferred)
			return
		}
		c.ensureUIStore().setPendingCommand(ic.ChannelID, "lark")
		embed := uiEmbed("📅 Lịch học", fmt.Sprintf("Đang tải lịch học (%d ngày tới), kết quả sẽ hiển thị ngay tại kênh này.", days), uiColorPrimary, nil, "")
		c.sendInteractionCard(s, ic, embed, ephemeral, deferred)
		c.dispatchSlashCommand(ic, user, cmd)
		return
	}
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải lịch học", err.Error()), ephemeral, deferred,
			uiActionRow(uiButton(fmt.Sprintf("ui:lark:%d", days), "Thử lại", discordgo.PrimaryButton)))
		return
	}
	sessions := uiSlice(out, "sessions")
	rangeLabel := "Hôm nay"
	if days == 3 {
		rangeLabel = "3 ngày tới"
	} else if days == 7 {
		rangeLabel = "7 ngày tới"
	} else if days > 1 {
		rangeLabel = fmt.Sprintf("%d ngày tới", days)
	}
	var lines []string
	for _, raw := range sessions {
		m, _ := raw.(map[string]any)
		d := uiStr(m, "date")
		sess := uiStr(m, "session")
		course := uiStr(m, "course")
		room := uiStr(m, "room")
		campus := uiStr(m, "campus")
		var meta []string
		if room != "" {
			meta = append(meta, "Phòng "+room)
		}
		if campus != "" {
			meta = append(meta, campus)
		}
		if lnk := uiStr(m, "online_link"); lnk != "" {
			meta = append(meta, "[Vào lớp online]("+lnk+")")
		}
		timePart := d
		if sess != "" {
			timePart += " (" + sess + ")"
		}
		entry := fmt.Sprintf("• **%s** — **%s**", timePart, course)
		if len(meta) > 0 {
			entry += "\n  " + strings.Join(meta, " · ")
		}
		lines = append(lines, entry)
	}
	desc := "Không có lịch học nào trong khoảng thời gian này."
	if len(lines) > 0 {
		desc = strings.Join(lines, "\n\n")
	}
	embed := uiEmbed("📅 Lịch học · "+rangeLabel, desc, uiColorPrimary, nil, fmt.Sprintf("%s → %s", uiStr(out, "start_date"), uiStr(out, "end_date")))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, uiActionRow(
		uiButton("ui:lark:1", "Hôm nay", styleIf(days == 1)),
		uiButton("ui:lark:3", "3 ngày tới", styleIf(days == 3)),
		uiButton("ui:lark:7", "7 ngày tới", styleIf(days == 7)),
		uiButton("ui:go:weather", "Xem thời tiết", discordgo.SecondaryButton),
	))
}

// --- Memory & Notes ---

func (c *DiscordChannel) showMemoryCard(s *discordgo.Session, ic *discordgo.InteractionCreate, category string, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("memory_list", map[string]any{"category": category, "limit": 20})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải trí nhớ tự học", err.Error()), ephemeral, deferred)
		return
	}
	mems := uiSlice(out, "memories")
	obs := uiSlice(out, "observations")

	var lines []string
	var forgetOpts []discordgo.SelectMenuOption
	for _, raw := range mems {
		m, _ := raw.(map[string]any)
		id := uiInt(m, "id")
		cat := friendlyMemoryCategory(uiStr(m, "category"))
		fact := uiStr(m, "fact")
		lines = append(lines, fmt.Sprintf("• **%s** — %s", cat, uiOneLine(fact, 140)))
		if id > 0 && len(forgetOpts) < 25 {
			forgetOpts = append(forgetOpts, discordgo.SelectMenuOption{
				Label:       uiOneLine(fact, 95),
				Value:       strconv.Itoa(id),
				Description: "Nhóm: " + cat + " · Bấm để quên mục này",
			})
		}
	}
	desc := "Trợ lý chưa ghi nhớ thói quen dài hạn nào trong nhóm này."
	if len(lines) > 0 {
		desc = strings.Join(lines, "\n")
	}

	var fields []*discordgo.MessageEmbedField
	if len(obs) > 0 {
		var oLines []string
		for i := 0; i < min(len(obs), 4); i++ {
			m, _ := obs[i].(map[string]any)
			oLines = append(oLines, fmt.Sprintf("• %s — %s", uiStr(m, "obs_date"), uiOneLine(uiStr(m, "summary"), 110)))
		}
		fields = append(fields, &discordgo.MessageEmbedField{
			Name:  "Quan sát gần đây",
			Value: strings.Join(oLines, "\n"),
		})
	}

	catOpts := []discordgo.SelectMenuOption{
		{Label: "Tất cả nhóm", Value: "all", Default: category == ""},
		{Label: "Công việc", Value: "work", Default: category == "work"},
		{Label: "Học tập", Value: "study", Default: category == "study"},
		{Label: "Kỹ thuật", Value: "tech", Default: category == "tech"},
		{Label: "Thói quen", Value: "habit", Default: category == "habit"},
		{Label: "Mục tiêu", Value: "goal", Default: category == "goal"},
		{Label: "Sở thích", Value: "preference", Default: category == "preference"},
	}

	title := "🧠 Trí nhớ tự học"
	if category != "" {
		title += " · " + friendlyMemoryCategory(category)
	}
	embed := uiEmbed(title, desc, uiColorPurple, fields, fmt.Sprintf("%d mục dài hạn · Chọn bên dưới để lọc hoặc xóa mục không còn đúng", len(mems)))
	var rows []discordgo.MessageComponent
	rows = append(rows, uiSelectMenuRow("ui:work:mem:cat", "Lọc theo nhóm trí nhớ...", catOpts))
	if len(forgetOpts) > 0 {
		rows = append(rows, uiSelectMenuRow("ui:work:mem:forget_pick", "Xóa một mục trí nhớ...", forgetOpts))
	}
	rows = append(rows, uiActionRow(
		uiButton("ui:ai:reflect", "Đúc kết gần đây", discordgo.PrimaryButton),
		uiButton("ui:work:mem:list:"+category, "Làm mới", discordgo.SecondaryButton),
	))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, rows...)
}

func (c *DiscordChannel) showForgetMemoryPicker(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("memory_list", map[string]any{"limit": 25})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải danh sách trí nhớ", err.Error()), ephemeral, deferred)
		return
	}
	mems := uiSlice(out, "memories")
	if len(mems) == 0 {
		c.sendInteractionCard(s, ic, uiEmbed("🧠 Chưa có mục trí nhớ nào", "Hiện không có mục trí nhớ dài hạn nào để xóa.", uiColorPrimary, nil, ""), ephemeral, deferred)
		return
	}
	var opts []discordgo.SelectMenuOption
	for _, raw := range mems {
		m, _ := raw.(map[string]any)
		id := uiInt(m, "id")
		fact := uiStr(m, "fact")
		cat := friendlyMemoryCategory(uiStr(m, "category"))
		if id > 0 && len(opts) < 25 {
			opts = append(opts, discordgo.SelectMenuOption{
				Label:       uiOneLine(fact, 95),
				Value:       strconv.Itoa(id),
				Description: "Nhóm: " + cat,
			})
		}
	}
	embed := uiEmbed("🧹 Xóa mục trí nhớ tự học", "Chọn nội dung bạn muốn trợ lý quên đi từ danh sách thả xuống bên dưới.", uiColorWarn, nil, "Thay đổi sẽ được đồng bộ ngay vào bộ nhớ trợ lý")
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred,
		uiSelectMenuRow("ui:work:mem:forget_pick", "Chọn nội dung muốn quên...", opts),
		uiActionRow(uiButton("ui:work:mem:list", "Xem toàn bộ trí nhớ", discordgo.SecondaryButton)))
}

func (c *DiscordChannel) runForgetMemoryCard(s *discordgo.Session, ic *discordgo.InteractionCreate, idStr string, fromComponent bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, false)
	}
	out, err := callUIAPI("memory_forget", map[string]any{"id": idStr})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể xóa mục trí nhớ", err.Error()), false, deferred)
		return
	}
	fact := uiStr(out, "fact")
	removed := uiBool(out, "removed")
	var embed *discordgo.MessageEmbed
	if removed {
		if fact != "" {
			embed = uiSuccessEmbed("Đã xóa mục trí nhớ", fmt.Sprintf("Trợ lý đã quên: **%s**.", uiOneLine(fact, 200)), "Bộ nhớ dài hạn đã được đồng bộ lại")
		} else {
			embed = uiSuccessEmbed("Đã xóa mục trí nhớ", "Mục trí nhớ đã được xóa khỏi hệ thống.", "")
		}
	} else {
		embed = uiEmbed("ℹ️ Không tìm thấy mục trí nhớ", "Mục này có thể đã được xóa trước đó.", uiColorPrimary, nil, "")
	}
	c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(
		uiButton("ui:work:mem:list", "Xem trí nhớ còn lại", discordgo.PrimaryButton),
	))
}

func (c *DiscordChannel) showNotesCard(s *discordgo.Session, ic *discordgo.InteractionCreate, query, category string, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("notes_list", map[string]any{"query": query, "category": category})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải ghi chú đã lưu", err.Error()), ephemeral, deferred)
		return
	}
	notes := uiSlice(out, "notes")
	var lines []string
	for _, raw := range notes {
		m, _ := raw.(map[string]any)
		cat := friendlyNoteCategory(uiStr(m, "category"))
		t := uiStr(m, "title")
		ct := uiOneLine(uiStr(m, "content"), 120)
		lines = append(lines, fmt.Sprintf("• **%s** _(%s)_\n  %s", uiOneLine(t, 80), cat, ct))
	}
	desc := "Chưa có ghi chú nào phù hợp."
	if len(lines) > 0 {
		desc = strings.Join(lines, "\n\n")
	}
	catOpts := []discordgo.SelectMenuOption{
		{Label: "Tất cả nhóm", Value: "all", Default: category == ""},
		{Label: "Học tập", Value: "study", Default: category == "study"},
		{Label: "Kho mã nguồn", Value: "repo", Default: category == "repo"},
		{Label: "Quy tắc", Value: "rule", Default: category == "rule"},
		{Label: "Ghi chú chung", Value: "general", Default: category == "general"},
	}
	title := "📒 Ghi chú hệ thống đã lưu"
	if query != "" {
		title += " · " + uiOneLine(query, 50)
	} else if category != "" {
		title += " · " + friendlyNoteCategory(category)
	}
	embed := uiEmbed(title, desc, uiColorSky, nil, fmt.Sprintf("Tìm thấy %d ghi chú", len(notes)))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred,
		uiSelectMenuRow("ui:work:notes:cat", "Lọc ghi chú theo nhóm...", catOpts),
		uiActionRow(
			uiButton("ui:modal:save-note:general", "Lưu ghi chú mới", discordgo.SuccessButton),
			uiButton("ui:modal:notes-search", "Tìm kiếm", discordgo.PrimaryButton),
			uiButton("ui:work:notes:list", "Làm mới", discordgo.SecondaryButton),
		))
}

func (c *DiscordChannel) showSaveNotePicker(s *discordgo.Session, ic *discordgo.InteractionCreate) {
	opts := []discordgo.SelectMenuOption{
		{Label: "Học tập", Value: "study", Description: "Lịch học bổ sung, ghi chú môn học"},
		{Label: "Kho mã nguồn", Value: "repo", Description: "Ghi chú về dự án, nhánh, triển khai"},
		{Label: "Quy tắc", Value: "rule", Description: "Quy định vận hành và thói quen làm việc"},
		{Label: "Ghi chú chung", Value: "general", Description: "Thông tin cần ghi nhớ khác"},
	}
	embed := uiEmbed("📒 Lưu ghi chú mới", "Chọn nhóm ghi chú từ danh sách bên dưới để mở biểu mẫu nhập tiêu đề và nội dung.", uiColorSky, nil, "")
	c.sendInteractionCard(s, ic, embed, true, false,
		uiSelectMenuRow("ui:work:notes:add_cat", "Chọn nhóm ghi chú...", opts),
		uiActionRow(uiButton("ui:modal:save-note:general", "Nhập nhanh (Ghi chú chung)", discordgo.PrimaryButton)))
}

func (c *DiscordChannel) runSaveNoteCard(s *discordgo.Session, ic *discordgo.InteractionCreate, category, title, content string) {
	deferred := c.deferInteractionResponse(s, ic, false)
	out, err := callUIAPI("notes_save", map[string]any{
		"category": category,
		"title":    title,
		"content":  content,
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể lưu ghi chú", err.Error()), false, deferred)
		return
	}
	embed := uiSuccessEmbed(
		"Đã lưu ghi chú hệ thống",
		fmt.Sprintf("**%s** _(%s)_\n%s", uiOneLine(uiStr(out, "title"), 100), friendlyNoteCategory(uiStr(out, "category")), uiTruncate(uiStr(out, "content"), 400)),
		"Đã lưu an toàn trên máy chủ",
	)
	c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(
		uiButton("ui:work:notes:list", "Xem ghi chú đã lưu", discordgo.PrimaryButton),
		uiButton("ui:modal:save-note:"+category, "Lưu ghi chú khác", discordgo.SecondaryButton),
	))
}

// --- Security & Backup Studio ---

func (c *DiscordChannel) handleNPLockCard(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User) {
	deferred := c.deferInteractionResponse(s, ic, true)
	out, err := callVaultInternalAPI("/internal/vault/pin/lock", map[string]string{"user_id": user.ID})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể khóa phiên Root", err.Error()), true, deferred)
		return
	}
	msg := uiStr(out, "message")
	if msg == "" {
		msg = "Đã khóa lại quyền Root NodePilot ngay lập tức."
	}
	embed := uiSuccessEmbed("Đã khóa phiên quyền Root", msg, "Mọi thao tác điều khiển VPS hiện đã được bảo vệ")
	c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
		uiButton("ui:modal:np-unlock", "Mở khóa lại khi cần", discordgo.PrimaryButton),
		uiButton("ui:infra:np:status", "Tổng quan NodePilot", discordgo.SecondaryButton),
	))
}

func (c *DiscordChannel) handleSecurityComponent(s *discordgo.Session, ic *discordgo.InteractionCreate, _ *discordgo.User, parts []string, values []string) {
	if len(parts) == 0 {
		return
	}
	switch parts[0] {
	case "otp_pick":
		if len(values) == 1 {
			c.runOTPRequestCard(s, ic, values[0], "", true)
		}
	case "otp_send":
		if len(parts) >= 2 {
			c.runOTPRequestCard(s, ic, parts[1], "", true)
		}
	}
}

func (c *DiscordChannel) showOTPRequestPicker(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent bool) {
	opts := []discordgo.SelectMenuOption{
		{Label: "Khôi phục mã PIN Root", Value: "reset_pin", Description: "Gửi OTP để đặt lại mã PIN khi quên"},
		{Label: "Đổi mã PIN Root 2 lớp", Value: "change_pin", Description: "Gửi OTP để đổi sang mã PIN mới"},
		{Label: "Khôi phục bản sao lưu", Value: "restore_backup", Description: "Gửi OTP xác nhận khôi phục Google Drive"},
		{Label: "Đổi mật khẩu tài khoản", Value: "change_password", Description: "Gửi OTP xác nhận thay đổi mật khẩu"},
	}
	embed := uiEmbed(
		"📧 Gửi mã xác nhận OTP về Gmail",
		"Chọn mục đích xác thực từ danh sách bên dưới để nhận mã OTP 6 số về Gmail liên kết.",
		uiColorPrimary,
		nil,
		"Mã OTP có hiệu lực trong 5 phút",
	)
	c.sendInteractionCard(s, ic, embed, true, fromComponent && c.deferComponentUpdate(s, ic),
		uiSelectMenuRow("ui:sec:otp_pick", "Chọn mục đích nhận mã OTP...", opts))
}

func (c *DiscordChannel) runOTPRequestCard(s *discordgo.Session, ic *discordgo.InteractionCreate, purpose, detail string, fromComponent bool) {
	if purpose == "" {
		purpose = "reset_pin"
	}
	if detail == "" {
		detail = "Yêu cầu xác thực cho: " + friendlyOTPPurpose(purpose)
	}
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, true)
	}
	out, err := callVaultInternalAPI("/internal/security/otp-request", map[string]string{
		"purpose": purpose,
		"detail":  detail,
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Gửi mã OTP Gmail thất bại", err.Error()), true, deferred,
			uiActionRow(
				uiButton("ui:go:google-connect", "Kiểm tra kết nối Google", discordgo.PrimaryButton),
				uiButton("ui:sec:otp_send:"+purpose, "Thử gửi lại", discordgo.SecondaryButton),
			))
		return
	}
	msg := uiStr(out, "message")
	embed := uiSuccessEmbed("Đã gửi mã OTP về Gmail", fmt.Sprintf("**Mục đích:** %s\n%s", friendlyOTPPurpose(purpose), msg), "Bấm nút bên dưới ngay khi bạn nhận được mã 6 số")
	var nextBtn discordgo.MessageComponent
	switch purpose {
	case "change_pin":
		nextBtn = uiButton("ui:modal:sec-change-pin", "Nhập OTP & Đổi mã PIN", discordgo.PrimaryButton)
	case "restore_backup":
		nextBtn = uiButton("ui:go:backup-restore", "Mở bảng Khôi phục sao lưu", discordgo.PrimaryButton)
	default:
		nextBtn = uiButton("ui:modal:sec-reset-pin", "Nhập OTP & Đặt lại PIN", discordgo.PrimaryButton)
	}
	c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
		nextBtn,
		uiButton("ui:sec:otp_send:"+purpose, "Gửi lại mã OTP", discordgo.SecondaryButton),
	))
}

func (c *DiscordChannel) handleBackupComponent(s *discordgo.Session, ic *discordgo.InteractionCreate, _ *discordgo.User, parts []string, values []string) {
	if len(parts) == 0 {
		return
	}
	switch parts[0] {
	case "list", "list_refresh":
		target, tier := "all", "daily"
		if len(parts) >= 2 && parts[1] != "" {
			target = parts[1]
		}
		if len(parts) >= 3 && parts[2] != "" {
			tier = parts[2]
		}
		c.showBackupListCard(s, ic, target, tier, true, true)
	case "list_target":
		if len(values) == 1 {
			tier := "daily"
			if len(parts) >= 2 {
				tier = parts[1]
			}
			c.showBackupListCard(s, ic, values[0], tier, true, true)
		}
	case "studio":
		target, tier, mode := "wavelink", "daily", "verify_only"
		if len(parts) >= 2 {
			target = parts[1]
		}
		if len(parts) >= 3 {
			tier = parts[2]
		}
		if len(parts) >= 4 {
			mode = parts[3]
		}
		c.showBackupRestoreStudio(s, ic, target, tier, mode, false, true)
	case "st_target":
		if len(values) == 1 && len(parts) >= 3 {
			c.showBackupRestoreStudio(s, ic, values[0], parts[1], parts[2], false, true)
		}
	case "st_plan":
		if len(values) == 1 && len(parts) >= 2 {
			tier, mode, ok := strings.Cut(values[0], "|")
			if ok {
				c.showBackupRestoreStudio(s, ic, parts[1], tier, mode, false, true)
			}
		}
	case "send_otp":
		target, tier, mode := "wavelink", "daily", "verify_only"
		drop := false
		if len(parts) >= 2 {
			target = parts[1]
		}
		if len(parts) >= 3 {
			tier = parts[2]
		}
		if len(parts) >= 4 {
			mode = parts[3]
		}
		if len(parts) >= 5 && parts[4] == "1" {
			drop = true
		}
		c.sendBackupRestoreOTPCard(s, ic, target, tier, "latest", mode, drop, true)
	}
}

func (c *DiscordChannel) showBackupListCard(s *discordgo.Session, ic *discordgo.InteractionCreate, target, tier string, fromComponent, ephemeral bool) {
	if target == "" {
		target = "all"
	}
	if tier == "" {
		tier = "daily"
	}
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callVaultInternalAPIWithTimeout("/internal/backup/list", map[string]string{
		"target": target,
		"tier":   tier,
	}, 35*time.Second)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải danh sách sao lưu", err.Error()), ephemeral, deferred,
			uiActionRow(uiButton(fmt.Sprintf("ui:backup:list:%s:%s", target, tier), "Thử lại", discordgo.PrimaryButton)))
		return
	}
	hasKey := uiBool(out, "backup_key_configured")
	keyText := "⚠️ Chưa lưu khóa giải mã Age trong Vault"
	if hasKey {
		keyText = "🟢 Đã lưu khóa giải mã Age an toàn trong Vault"
	}
	var fields []*discordgo.MessageEmbedField
	items := uiSlice(out, "items")
	for _, raw := range items {
		m, _ := raw.(map[string]any)
		lbl := uiStr(m, "label")
		errTxt := uiStr(m, "error")
		files := uiSlice(m, "files")
		val := "_(Chưa có bản sao lưu)_"
		if errTxt != "" {
			val = "⚠️ " + uiOneLine(errTxt, 160)
		} else if len(files) > 0 {
			var fl []string
			for _, f := range files {
				if fs, ok := f.(string); ok && fs != "" {
					fl = append(fl, "• "+fs)
				}
			}
			val = strings.Join(fl, "\n")
		}
		fields = append(fields, &discordgo.MessageEmbedField{Name: "💾 " + lbl, Value: val, Inline: false})
	}
	desc := fmt.Sprintf("Chu kỳ đang xem: **%s** · %s", friendlyBackupTier(tier), keyText)
	embed := uiEmbed("☁️ Bản sao lưu Google Drive", desc, uiColorPrimary, fields, "Chọn hệ thống hoặc đổi chu kỳ lưu trữ ngay bên dưới")

	targetOpts := []discordgo.SelectMenuOption{
		{Label: "Tất cả hệ thống", Value: "all", Default: target == "all"},
		{Label: "WaveLink (Âm thanh)", Value: "wavelink", Default: target == "wavelink"},
		{Label: "MemoStack (Ghi chú)", Value: "memostack", Default: target == "memostack"},
		{Label: "Hạ tầng máy chủ", Value: "infra", Default: target == "infra"},
	}
	tierRow := uiActionRow(
		uiButton(fmt.Sprintf("ui:backup:list:%s:daily", target), "Hằng ngày", styleIf(tier == "daily")),
		uiButton(fmt.Sprintf("ui:backup:list:%s:weekly", target), "Hằng tuần", styleIf(tier == "weekly")),
		uiButton(fmt.Sprintf("ui:backup:list:%s:monthly", target), "Hằng tháng", styleIf(tier == "monthly")),
		uiButton(fmt.Sprintf("ui:backup:list_refresh:%s:%s", target, tier), "Làm mới", discordgo.SecondaryButton),
	)
	restoreTarget := target
	if restoreTarget == "all" {
		restoreTarget = "wavelink"
	}
	actRow := uiActionRow(
		uiButton(fmt.Sprintf("ui:backup:studio:%s:%s:verify_only", restoreTarget, tier), "Kiểm tra / Khôi phục", discordgo.PrimaryButton),
		uiButton("ui:modal:backup-set-key", "Lưu khóa giải mã Age", discordgo.SecondaryButton),
	)
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred,
		uiSelectMenuRow("ui:backup:list_target:"+tier, "Chọn hệ thống sao lưu...", targetOpts),
		tierRow,
		actRow)
}

func (c *DiscordChannel) showBackupRestoreStudio(s *discordgo.Session, ic *discordgo.InteractionCreate, target, tier, mode string, drop, fromComponent bool) {
	if target == "" || target == "all" {
		target = "wavelink"
	}
	if tier == "" {
		tier = "daily"
	}
	if mode == "" {
		mode = "verify_only"
	}
	modeLabel := "Chỉ kiểm tra giải mã an toàn (không ghi đè)"
	color := uiColorPrimary
	if mode == "restore" {
		modeLabel = "Khôi phục dữ liệu thật (ghi đè từ bản sao lưu)"
		color = uiColorDanger
	}
	dropFlag := "0"
	if drop {
		dropFlag = "1"
	}

	embed := uiEmbed(
		"🛡️ Bảng Khôi phục & Kiểm tra Sao lưu",
		"1. Chọn **Hệ thống** và **Chu kỳ · Chế độ** bên dưới.\n2. Bấm **Gửi mã OTP về Gmail** nếu bạn chưa có mã 6 số.\n3. Bấm **Nhập OTP & Thực hiện** để mở biểu mẫu bảo mật.",
		color,
		[]*discordgo.MessageEmbedField{
			{Name: "Hệ thống", Value: friendlyBackupTarget(target), Inline: true},
			{Name: "Chu kỳ lưu trữ", Value: friendlyBackupTier(tier), Inline: true},
			{Name: "Chế độ", Value: modeLabel, Inline: false},
		},
		"Bảo vệ 2 lớp bằng mã OTP Gmail và khóa giải mã Age",
	)

	targetOpts := []discordgo.SelectMenuOption{
		{Label: "WaveLink (Cơ sở dữ liệu âm thanh)", Value: "wavelink", Default: target == "wavelink"},
		{Label: "MemoStack (Cơ sở dữ liệu ghi chú)", Value: "memostack", Default: target == "memostack"},
		{Label: "Hạ tầng máy chủ (Cấu hình & dữ liệu)", Value: "infra", Default: target == "infra"},
	}
	planVal := tier + "|" + mode
	planOpts := []discordgo.SelectMenuOption{
		{Label: "Hằng ngày · Chỉ kiểm tra an toàn", Value: "daily|verify_only", Default: planVal == "daily|verify_only"},
		{Label: "Hằng ngày · Khôi phục dữ liệu thật", Value: "daily|restore", Default: planVal == "daily|restore"},
		{Label: "Hằng tuần · Chỉ kiểm tra an toàn", Value: "weekly|verify_only", Default: planVal == "weekly|verify_only"},
		{Label: "Hằng tuần · Khôi phục dữ liệu thật", Value: "weekly|restore", Default: planVal == "weekly|restore"},
		{Label: "Hằng tháng · Chỉ kiểm tra an toàn", Value: "monthly|verify_only", Default: planVal == "monthly|verify_only"},
		{Label: "Hằng tháng · Khôi phục dữ liệu thật", Value: "monthly|restore", Default: planVal == "monthly|restore"},
	}
	btnStyle := discordgo.PrimaryButton
	btnLabel := "Nhập OTP & Kiểm tra ngay"
	if mode == "restore" {
		btnStyle = discordgo.DangerButton
		btnLabel = "Nhập OTP & Khôi phục ngay"
	}

	c.sendInteractionCard(s, ic, embed, true, fromComponent && c.deferComponentUpdate(s, ic),
		uiSelectMenuRow(fmt.Sprintf("ui:backup:st_target:%s:%s", tier, mode), "Chọn hệ thống...", targetOpts),
		uiSelectMenuRow("ui:backup:st_plan:"+target, "Chọn chu kỳ và chế độ...", planOpts),
		uiActionRow(
			uiButton(fmt.Sprintf("ui:backup:send_otp:%s:%s:%s:%s", target, tier, mode, dropFlag), "Gửi mã OTP về Gmail", discordgo.SecondaryButton),
			uiButton(fmt.Sprintf("ui:modal:backup-restore-open:%s:%s:%s:%s", target, tier, mode, dropFlag), btnLabel, btnStyle),
			uiButton("ui:modal:backup-set-key", "Lưu khóa Age", discordgo.SecondaryButton),
			uiButton(fmt.Sprintf("ui:backup:list:%s:%s", target, tier), "Xem bản sao lưu", discordgo.SecondaryButton),
		))
}

func (c *DiscordChannel) sendBackupRestoreOTPCard(s *discordgo.Session, ic *discordgo.InteractionCreate, target, tier, file, mode string, drop, fromComponent bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, true)
	}
	out, err := callVaultInternalAPI("/internal/security/otp-request", map[string]string{
		"purpose": "restore_backup",
		"detail":  fmt.Sprintf("Xác thực sao lưu %s (%s)", friendlyBackupTarget(target), friendlyBackupTier(tier)),
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Gửi mã OTP Gmail thất bại", err.Error()), true, deferred,
			uiActionRow(uiButton("ui:go:google-connect", "Kiểm tra kết nối Google", discordgo.PrimaryButton)))
		return
	}
	dropFlag := "0"
	if drop {
		dropFlag = "1"
	}
	msg := uiStr(out, "message")
	embed := uiSuccessEmbed(
		"Đã gửi mã OTP sao lưu về Gmail",
		fmt.Sprintf("%s\n\n**Hệ thống:** %s · **Chu kỳ:** %s\nBấm ngay nút bên dưới sau khi nhận được mã OTP 6 số để mở biểu mẫu xác nhận.", msg, friendlyBackupTarget(target), friendlyBackupTier(tier)),
		"Không cần gõ lại lệnh — bấm trực tiếp nút bên dưới",
	)
	btnStyle := discordgo.PrimaryButton
	btnLabel := "Nhập OTP & Kiểm tra ngay"
	if mode == "restore" {
		btnStyle = discordgo.DangerButton
		btnLabel = "Nhập OTP & Khôi phục ngay"
	}
	c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
		uiButton(fmt.Sprintf("ui:modal:backup-restore-open:%s:%s:%s:%s", target, tier, mode, dropFlag), btnLabel, btnStyle),
		uiButton(fmt.Sprintf("ui:backup:studio:%s:%s:%s", target, tier, mode), "Đổi tùy chọn", discordgo.SecondaryButton),
	))
}
