package discord

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
)

type vpsTargetOption struct {
	Value string
	Label string
	Desc  string
}

func vpsLogTargets() []vpsTargetOption {
	return []vpsTargetOption{
		{Value: "wavelink-backend", Label: "WaveLink · Ứng dụng âm thanh", Desc: "Nhật ký container WaveLink"},
		{Value: "memostack-api", Label: "MemoStack · Dịch vụ ghi chú", Desc: "Nhật ký API MemoStack"},
		{Value: "memostack-db", Label: "MemoStack DB · Cơ sở dữ liệu", Desc: "Nhật ký MongoDB MemoStack"},
		{Value: "hscc-api", Label: "NodePilot · Quản trị máy chủ", Desc: "Nhật ký dịch vụ NodePilot"},
		{Value: "9router", Label: "9Router · Cổng AI", Desc: "Nhật ký cổng định tuyến AI"},
		{Value: "webhook-bridge", Label: "Cầu kết nối & Webhook", Desc: "Nhật ký webhook và bộ theo dõi"},
		{Value: "picoclaw", Label: "Chronos · Trợ lý Discord", Desc: "Nhật ký trợ lý hội thoại"},
		{Value: "cloudflared-homeserver", Label: "Đường hầm Cloudflare", Desc: "Nhật ký kết nối tên miền"},
		{Value: "nginx", Label: "Cổng định tuyến Nginx", Desc: "Nhật ký máy chủ web"},
		{Value: "mysql", Label: "Cơ sở dữ liệu MySQL", Desc: "Nhật ký máy chủ MySQL"},
		{Value: "homeserver-watchtower", Label: "Watchtower · Tự động cập nhật", Desc: "Nhật ký cập nhật container"},
	}
}

func vpsStackTargets(includeIndividual bool) []vpsTargetOption {
	opts := []vpsTargetOption{
		{Value: "all", Label: "Toàn bộ hệ thống", Desc: "Khởi động đầy đủ dịch vụ & ứng dụng"},
		{Value: "memostack", Label: "MemoStack · Ứng dụng ghi chú", Desc: "Toàn bộ dịch vụ ghi chú MemoStack"},
		{Value: "wavelink", Label: "WaveLink · Ứng dụng âm thanh", Desc: "MySQL và ứng dụng âm thanh WaveLink"},
		{Value: "nodepilot", Label: "NodePilot · Quản trị máy chủ", Desc: "Bảng điều khiển NodePilot"},
		{Value: "tunnels", Label: "Đường dẫn Cloudflare", Desc: "Khởi động lại tên miền truy cập"},
	}
	if includeIndividual {
		opts = append(opts,
			vpsTargetOption{Value: "wavelink-backend", Label: "WaveLink · Container âm thanh", Desc: "Chỉ khởi động lại container WaveLink"},
			vpsTargetOption{Value: "memostack-api", Label: "MemoStack · Container API", Desc: "Chỉ khởi động lại API MemoStack"},
			vpsTargetOption{Value: "hscc-api", Label: "NodePilot · Dịch vụ API", Desc: "Chỉ dịch vụ NodePilot"},
			vpsTargetOption{Value: "9router", Label: "9Router · Cổng AI", Desc: "Chỉ dịch vụ cổng AI"},
			vpsTargetOption{Value: "nginx", Label: "Cổng định tuyến Nginx", Desc: "Chỉ dịch vụ Nginx"},
			vpsTargetOption{Value: "mysql", Label: "Cơ sở dữ liệu MySQL", Desc: "Chỉ dịch vụ MySQL"},
		)
	}
	return opts
}

func (c *DiscordChannel) handleInfraComponent(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, parts []string, values []string) {
	if len(parts) == 0 {
		return
	}
	switch parts[0] {
	case "vitals":
		scope := "all"
		if len(parts) >= 3 && parts[1] == "refresh" {
			scope = parts[2]
		} else if len(parts) >= 2 && parts[1] != "refresh" {
			scope = parts[1]
		}
		c.showServerVitalsCard(s, ic, scope, true, false)
	case "tunnels":
		c.showTunnelsCard(s, ic, true, false)
	case "np":
		view := "status"
		if len(parts) >= 2 {
			view = parts[1]
		}
		switch view {
		case "metrics":
			c.showNPMetricsCard(s, ic, true, false)
		case "audit":
			c.showNPAuditCard(s, ic, true, false)
		case "boot":
			c.showBootHistoryCard(s, ic, true, false)
		default:
			c.showNPStatusCard(s, ic, true, false)
		}
	case "logs":
		if len(parts) >= 2 && parts[1] == "pick" && len(values) == 1 {
			c.showNPLogsView(s, ic, values[0], 35, true, false)
			return
		}
		if len(parts) >= 4 && parts[1] == "refresh" {
			lines, _ := strconv.Atoi(parts[3])
			c.showNPLogsView(s, ic, parts[2], lines, true, false)
			return
		}
		if len(parts) >= 3 {
			lines, _ := strconv.Atoi(parts[2])
			c.showNPLogsView(s, ic, parts[1], lines, true, false)
			return
		}
		c.showNPLogsView(s, ic, "", 35, true, false)
	case "vps":
		if len(parts) < 2 {
			return
		}
		op := parts[1] // start | restart
		if len(parts) >= 3 && parts[2] == "pick" && len(values) == 1 {
			c.runVPSControlCard(s, ic, user, op, values[0], true)
			return
		}
		if len(parts) >= 3 && parts[2] != "pick" {
			c.runVPSControlCard(s, ic, user, op, parts[2], true)
			return
		}
		c.showVPSControlPicker(s, ic, op, true, false)
	}
}

func (c *DiscordChannel) showServerVitalsCard(s *discordgo.Session, ic *discordgo.InteractionCreate, scope string, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("server_vitals", map[string]any{"scope": scope})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể kiểm tra máy chủ", err.Error()), ephemeral, deferred,
			uiActionRow(uiButton("ui:infra:vitals:"+scope, "Thử lại", discordgo.PrimaryButton)))
		return
	}

	vitals := uiMap(out, "vitals")
	checkedAt := uiStr(out, "checked_at")
	cpuPct := uiFloat(vitals, "cpu_used_pct")
	ramUsed := uiInt(vitals, "ram_used_mib")
	ramTotal := uiInt(vitals, "ram_total_mib")
	ramPct := uiFloat(vitals, "ram_used_pct")
	swapFree := uiInt(vitals, "swap_free_mib")
	swapTotal := uiInt(vitals, "swap_total_mib")
	diskUsed := uiFloat(vitals, "disk_used_gib")
	diskTotal := uiFloat(vitals, "disk_total_gib")
	diskPct := uiFloat(vitals, "disk_used_pct")
	svcs := uiMap(vitals, "systemd_services")
	dockers := uiMap(vitals, "docker_containers")

	color := uiColorSuccess
	if ramPct >= 85 || diskPct >= 85 || cpuPct >= 90 {
		color = uiColorWarn
	}

	var title, desc string
	var fields []*discordgo.MessageEmbedField

	switch scope {
	case "ram":
		title = "📊 Tài nguyên máy chủ"
		fields = []*discordgo.MessageEmbedField{
			{Name: "CPU hiện tại", Value: fmt.Sprintf("**%.1f%%**", cpuPct), Inline: true},
			{Name: "Bộ nhớ RAM", Value: fmt.Sprintf("**%d / %d MiB** (%.1f%%)", ramUsed, ramTotal, ramPct), Inline: true},
			{Name: "Bộ nhớ đệm Swap", Value: fmt.Sprintf("Trống **%d / %d MiB**", swapFree, swapTotal), Inline: true},
			{Name: "Dung lượng ổ đĩa", Value: fmt.Sprintf("**%.1f / %.1f GiB** (%.1f%%)", diskUsed, diskTotal, diskPct), Inline: false},
		}
	case "services":
		title = "⚙️ Dịch vụ hệ thống"
		var lines []string
		names := make([]string, 0, len(svcs))
		for k := range svcs {
			names = append(names, k)
		}
		sort.Strings(names)
		okCnt := 0
		for _, k := range names {
			st, _ := svcs[k].(string)
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(st)), "active") {
				okCnt++
			} else {
				color = uiColorWarn
			}
			lines = append(lines, fmt.Sprintf("• **%s** — %s", friendlyServiceName(k), friendlyServiceState(st)))
		}
		if len(lines) == 0 {
			desc = "Chưa ghi nhận dịch vụ nào."
		} else {
			desc = fmt.Sprintf("Đang hoạt động **%d/%d** dịch vụ:\n\n%s", okCnt, len(names), strings.Join(lines, "\n"))
		}
	case "docker":
		title = "🐳 Ứng dụng Docker"
		var lines []string
		names := make([]string, 0, len(dockers))
		for k := range dockers {
			names = append(names, k)
		}
		sort.Strings(names)
		upCnt := 0
		for _, k := range names {
			st, _ := dockers[k].(string)
			low := strings.ToLower(strings.TrimSpace(st))
			if strings.HasPrefix(low, "up") && !strings.Contains(low, "unhealthy") {
				upCnt++
			} else {
				color = uiColorWarn
			}
			lines = append(lines, fmt.Sprintf("• **%s** — %s", friendlyServiceName(k), friendlyServiceState(st)))
		}
		if len(lines) == 0 {
			desc = "Chưa có ứng dụng Docker nào đang chạy."
		} else {
			desc = fmt.Sprintf("Đang hoạt động **%d/%d** ứng dụng:\n\n%s", upCnt, len(names), strings.Join(lines, "\n"))
		}
	default:
		title = "🖥️ Tình trạng máy chủ"
		svcOK, svcTotal := 0, len(svcs)
		var degraded []string
		for k, v := range svcs {
			st, _ := v.(string)
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(st)), "active") {
				svcOK++
			} else {
				degraded = append(degraded, friendlyServiceName(k))
			}
		}
		dkOK, dkTotal := 0, len(dockers)
		for k, v := range dockers {
			st, _ := v.(string)
			low := strings.ToLower(strings.TrimSpace(st))
			if strings.HasPrefix(low, "up") && !strings.Contains(low, "unhealthy") {
				dkOK++
			} else {
				degraded = append(degraded, friendlyServiceName(k))
			}
		}
		if len(degraded) > 0 {
			color = uiColorWarn
			sort.Strings(degraded)
			desc = "⚠️ **Cần kiểm tra:** " + strings.Join(degraded, ", ")
		} else {
			desc = "Toàn bộ dịch vụ và ứng dụng đang vận hành ổn định."
		}
		fields = []*discordgo.MessageEmbedField{
			{Name: "CPU", Value: fmt.Sprintf("**%.1f%%**", cpuPct), Inline: true},
			{Name: "RAM", Value: fmt.Sprintf("**%d / %d MiB** (%.1f%%)", ramUsed, ramTotal, ramPct), Inline: true},
			{Name: "Ổ đĩa", Value: fmt.Sprintf("**%.1f / %.1f GiB** (%.1f%%)", diskUsed, diskTotal, diskPct), Inline: true},
			{Name: "Dịch vụ hệ thống", Value: fmt.Sprintf("**%d/%d** đang chạy", svcOK, svcTotal), Inline: true},
			{Name: "Ứng dụng Docker", Value: fmt.Sprintf("**%d/%d** đang chạy", dkOK, dkTotal), Inline: true},
			{Name: "Swap trống", Value: fmt.Sprintf("**%d / %d MiB**", swapFree, swapTotal), Inline: true},
		}
	}

	embed := uiEmbed(title, desc, color, fields, "Cập nhật lúc "+checkedAt)
	navRow := uiActionRow(
		uiButton("ui:infra:vitals:all", "Tổng quan", styleIf(scope == "all")),
		uiButton("ui:infra:vitals:ram", "RAM & CPU", styleIf(scope == "ram")),
		uiButton("ui:infra:vitals:services", "Dịch vụ", styleIf(scope == "services")),
		uiButton("ui:infra:vitals:docker", "Docker", styleIf(scope == "docker")),
		uiButton("ui:infra:tunnels", "Đường dẫn", discordgo.SecondaryButton),
	)
	actRow := uiActionRow(
		uiButton("ui:infra:vitals:refresh:"+scope, "Làm mới", discordgo.SecondaryButton),
		uiButton("ui:go:np-logs", "Xem nhật ký", discordgo.SecondaryButton),
		uiButton("ui:go:vps-restart", "Khởi động lại", discordgo.SecondaryButton),
		uiLinkButton("Mở NodePilot", "https://nodepilot.stephen.id.vn"),
	)
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, navRow, actRow)
}

func styleIf(active bool) discordgo.ButtonStyle {
	if active {
		return discordgo.PrimaryButton
	}
	return discordgo.SecondaryButton
}

func (c *DiscordChannel) showTunnelsCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("tunnels", nil)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể đọc đường dẫn", err.Error()), ephemeral, deferred)
		return
	}
	tunnels := uiMap(out, "tunnels")
	ordered := []struct{ key, label, web string }{
		{"wavelink", "WaveLink · Âm thanh", "https://wavelink-audio-app.zhost.education/home"},
		{"memostack", "MemoStack · Ghi chú", "https://notestephen.vercel.app"},
		{"nodepilot", "NodePilot · Quản trị", uiStr(tunnels, "nodepilot")},
		{"9router", "9Router · Cổng AI", "https://9router.stephen.id.vn/dashboard"},
	}
	var lines []string
	var linkBtns []discordgo.MessageComponent
	for _, item := range ordered {
		u := item.web
		if u == "" {
			u = uiStr(tunnels, item.key)
		}
		if u != "" {
			lines = append(lines, fmt.Sprintf("• **%s** — [Mở nhanh](%s)", item.label, u))
			shortLbl := strings.Split(item.label, " · ")[0]
			linkBtns = append(linkBtns, uiLinkButton("Mở "+shortLbl, u))
		}
	}
	embed := uiEmbed(
		"🌐 Đường dẫn truy cập nhanh",
		strings.Join(lines, "\n"),
		uiColorSky,
		nil,
		"Tên miền cố định qua Cloudflare Tunnel",
	)
	navRow := uiActionRow(
		uiButton("ui:infra:vitals:all", "Tổng quan máy chủ", discordgo.SecondaryButton),
		uiButton("ui:infra:tunnels", "Làm mới", discordgo.SecondaryButton),
	)
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, uiActionRow(linkBtns...), navRow)
}

func (c *DiscordChannel) showNPStatusCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("np_overview", nil)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể đọc tổng quan NodePilot", err.Error()), ephemeral, deferred)
		return
	}
	unlocked := uiBool(out, "root_unlocked")
	expiry := uiStr(out, "session_expiry")
	svcs := uiMap(out, "systemd_services")
	containers := uiSlice(out, "docker_containers")
	images := uiSlice(out, "docker_images")

	svcOK := 0
	for _, v := range svcs {
		if sVal, ok := v.(string); ok && strings.EqualFold(strings.TrimSpace(sVal), "active") {
			svcOK++
		}
	}
	rootStatus := "🔒 Đang khóa (an toàn)"
	if unlocked {
		rootStatus = "🔓 Đang mở khóa"
		if expiry != "" {
			if ts, err := time.Parse(time.RFC3339, expiry); err == nil {
				rootStatus += " (đến " + ts.Format("02/01 15:04") + ")"
			}
		}
	}

	embed := uiEmbed(
		"🧭 Tổng quan NodePilot",
		"Bảng giám sát dịch vụ, container và quyền điều khiển máy chủ.",
		uiColorPrimary,
		[]*discordgo.MessageEmbedField{
			{Name: "Quyền quản trị Root", Value: rootStatus, Inline: false},
			{Name: "Dịch vụ hệ thống", Value: fmt.Sprintf("**%d/%d** đang chạy", svcOK, len(svcs)), Inline: true},
			{Name: "Container Docker", Value: fmt.Sprintf("**%d** ứng dụng", len(containers)), Inline: true},
			{Name: "Ảnh Docker", Value: fmt.Sprintf("**%d** ảnh lưu trữ", len(images)), Inline: true},
		},
		"Cập nhật lúc "+uiStr(out, "checked_at"),
	)
	pinBtn := uiButton("ui:modal:np-unlock", "Mở khóa Root", discordgo.PrimaryButton)
	if unlocked {
		pinBtn = uiButton("ui:go:np-lock", "Khóa phiên Root", discordgo.DangerButton)
	}
	row1 := uiActionRow(
		pinBtn,
		uiButton("ui:infra:np:metrics", "Lịch sử tải", discordgo.SecondaryButton),
		uiButton("ui:infra:np:audit", "Nhật ký vận hành", discordgo.SecondaryButton),
		uiButton("ui:infra:np:boot", "Lịch sử khởi động", discordgo.SecondaryButton),
	)
	row2 := uiActionRow(
		uiButton("ui:go:np-logs", "Xem nhật ký dịch vụ", discordgo.SecondaryButton),
		uiButton("ui:go:vps-restart", "Khởi động lại", discordgo.SecondaryButton),
		uiButton("ui:infra:np:status", "Làm mới", discordgo.SecondaryButton),
		uiLinkButton("Mở NodePilot", "https://nodepilot.stephen.id.vn"),
	)
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, row1, row2)
}

func (c *DiscordChannel) showNPMetricsCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("np_metrics", map[string]any{"limit": 20})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Chưa đọc được lịch sử tài nguyên", err.Error()), ephemeral, deferred,
			uiActionRow(uiButton("ui:infra:np:status", "Về tổng quan NodePilot", discordgo.SecondaryButton)))
		return
	}
	samples := uiSlice(out, "samples")
	var desc string
	if len(samples) == 0 {
		desc = "Chưa có mẫu dữ liệu tài nguyên nào được ghi nhận gần đây."
	} else {
		var lines []string
		limit := min(len(samples), 8)
		for i := 0; i < limit; i++ {
			row, _ := samples[i].(map[string]any)
			cpu := firstNumericField(row, "cpu_percent", "cpu_pct", "cpu")
			ram := firstNumericField(row, "ram_percent", "mem_percent", "memory_percent", "ram_pct")
			disk := firstNumericField(row, "disk_percent", "disk_pct")
			ts := uiStr(row, "created_at")
			if ts == "" {
				ts = uiStr(row, "timestamp")
			}
			if len(ts) > 16 {
				ts = strings.ReplaceAll(ts[:16], "T", " ")
			}
			lines = append(lines, fmt.Sprintf("• **%s** — CPU **%.1f%%** · RAM **%.1f%%** · Ổ đĩa **%.1f%%**", ts, cpu, ram, disk))
		}
		desc = strings.Join(lines, "\n")
	}
	embed := uiEmbed("📈 Lịch sử tài nguyên NodePilot", desc, uiColorSky, nil, fmt.Sprintf("Hiển thị %d mẫu gần nhất", min(len(samples), 8)))
	row := uiActionRow(
		uiButton("ui:infra:np:metrics", "Làm mới", discordgo.PrimaryButton),
		uiButton("ui:infra:np:status", "Tổng quan NodePilot", discordgo.SecondaryButton),
		uiButton("ui:infra:vitals:all", "Thông số trực tiếp", discordgo.SecondaryButton),
		uiLinkButton("Mở NodePilot", "https://nodepilot.stephen.id.vn"),
	)
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, row)
}

func firstNumericField(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			switch n := v.(type) {
			case float64:
				return n
			case int64:
				return float64(n)
			case int:
				return float64(n)
			}
		}
	}
	return 0
}

func (c *DiscordChannel) showNPAuditCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("np_audit", map[string]any{"limit": 8})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể đọc nhật ký vận hành", err.Error()), ephemeral, deferred)
		return
	}
	audits := uiSlice(out, "audit_events")
	boots := uiSlice(out, "boot_events")
	var parts []string
	if len(audits) > 0 {
		var lines []string
		for i := 0; i < min(len(audits), 6); i++ {
			m, _ := audits[i].(map[string]any)
			act := uiStr(m, "action")
			target := uiStr(m, "target")
			if target != "" {
				target = friendlyServiceName(target)
			}
			ts := uiStr(m, "created_at")
			if len(ts) > 16 {
				ts = strings.ReplaceAll(ts[:16], "T", " ")
			}
			if target != "" {
				lines = append(lines, fmt.Sprintf("• **%s** · %s (%s)", act, target, ts))
			} else {
				lines = append(lines, fmt.Sprintf("• **%s** (%s)", act, ts))
			}
		}
		parts = append(parts, "**Thao tác gần đây**\n"+strings.Join(lines, "\n"))
	}
	if len(boots) > 0 {
		var lines []string
		for i := 0; i < min(len(boots), 4); i++ {
			m, _ := boots[i].(map[string]any)
			at := uiStr(m, "booted_at")
			errs := uiStr(m, "errors_summary")
			status := "🟢 Ổn định"
			if errs != "" {
				status = "⚠️ Có cảnh báo"
			}
			lines = append(lines, fmt.Sprintf("• **%s** — %s", at, status))
		}
		parts = append(parts, "**Lần khởi động gần đây**\n"+strings.Join(lines, "\n"))
	}
	if len(parts) == 0 {
		parts = append(parts, "Chưa có sự kiện vận hành nào được ghi nhận.")
	}
	embed := uiEmbed("📋 Nhật ký vận hành & Sự cố", strings.Join(parts, "\n\n"), uiColorPrimary, nil, "Dữ liệu giám sát từ NodePilot & máy chủ")
	row := uiActionRow(
		uiButton("ui:infra:np:audit", "Làm mới", discordgo.PrimaryButton),
		uiButton("ui:infra:np:boot", "Lịch sử khởi động", discordgo.SecondaryButton),
		uiButton("ui:infra:np:status", "Tổng quan NodePilot", discordgo.SecondaryButton),
		uiLinkButton("Mở NodePilot", "https://nodepilot.stephen.id.vn"),
	)
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, row)
}

func (c *DiscordChannel) showBootHistoryCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("vps_boot_history", map[string]any{"limit": 8})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể đọc lịch sử khởi động", err.Error()), ephemeral, deferred)
		return
	}
	boots := uiSlice(out, "boot_events")
	var desc string
	if len(boots) == 0 {
		desc = "Chưa có lần khởi động nào được ghi nhận."
	} else {
		var lines []string
		for _, raw := range boots {
			m, _ := raw.(map[string]any)
			at := uiStr(m, "booted_at")
			up := uiInt(m, "uptime_sec")
			errs := uiStr(m, "errors_summary")
			status := "🟢 Toàn bộ dịch vụ sẵn sàng"
			if errs != "" {
				status = "⚠️ Cần kiểm tra: " + uiTruncate(errs, 90)
			}
			lines = append(lines, fmt.Sprintf("• **%s** *(uptime %ds)*\n  %s", at, up, status))
		}
		desc = strings.Join(lines, "\n\n")
	}
	embed := uiEmbed("🚀 Lịch sử khởi động máy chủ", desc, uiColorSky, nil, "Ghi nhận tự động mỗi khi máy chủ bật lại")
	row := uiActionRow(
		uiButton("ui:infra:np:boot", "Làm mới", discordgo.PrimaryButton),
		uiButton("ui:infra:vitals:all", "Kiểm tra máy chủ", discordgo.SecondaryButton),
		uiButton("ui:go:vps-start", "Khởi động dịch vụ", discordgo.SecondaryButton),
	)
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, row)
}

func (c *DiscordChannel) showNPLogsView(s *discordgo.Session, ic *discordgo.InteractionCreate, target string, lines int, fromComponent, ephemeral bool) {
	if lines <= 0 {
		lines = 35
	}
	opts := make([]discordgo.SelectMenuOption, 0, len(vpsLogTargets()))
	for _, t := range vpsLogTargets() {
		opts = append(opts, discordgo.SelectMenuOption{
			Label:       t.Label,
			Value:       t.Value,
			Description: t.Desc,
			Default:     strings.EqualFold(t.Value, strings.TrimSpace(target)),
		})
	}
	selectRow := uiSelectMenuRow("ui:infra:logs:pick", "Chọn dịch vụ hoặc ứng dụng để xem nhật ký...", opts)

	if strings.TrimSpace(target) == "" {
		embed := uiEmbed(
			"📜 Xem nhật ký dịch vụ & ứng dụng",
			"Chọn dịch vụ hoặc ứng dụng từ danh sách thả xuống bên dưới để xem nhật ký hoạt động mới nhất.",
			uiColorPrimary,
			nil,
			"Chỉ hỗ trợ đọc nhật ký an toàn của các dịch vụ hệ thống",
		)
		c.sendInteractionCard(s, ic, embed, ephemeral, fromComponent && c.deferComponentUpdate(s, ic), selectRow,
			uiActionRow(uiButton("ui:infra:vitals:services", "Xem trạng thái dịch vụ", discordgo.SecondaryButton)))
		return
	}

	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("np_logs", map[string]any{"target": target, "lines": lines})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không đọc được nhật ký · "+friendlyServiceName(target), err.Error()), ephemeral, deferred, selectRow)
		return
	}
	logText := strings.TrimSpace(uiStr(out, "logs"))
	if logText == "" {
		logText = "(Không có dòng nhật ký mới nào)"
	}
	body := "```\n" + uiTruncate(logText, 3400) + "\n```"
	embed := uiEmbed(
		"📜 Nhật ký · "+friendlyServiceName(target),
		body,
		uiColorPrimary,
		nil,
		fmt.Sprintf("Hiển thị %d dòng gần nhất", lines),
	)
	btnRow := uiActionRow(
		uiButton(fmt.Sprintf("ui:infra:logs:%s:30", target), "30 dòng", styleIf(lines <= 35)),
		uiButton(fmt.Sprintf("ui:infra:logs:%s:60", target), "60 dòng", styleIf(lines > 35 && lines <= 70)),
		uiButton(fmt.Sprintf("ui:infra:logs:%s:100", target), "100 dòng", styleIf(lines > 70)),
		uiButton(fmt.Sprintf("ui:infra:logs:refresh:%s:%d", target, lines), "Làm mới", discordgo.SecondaryButton),
	)
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, selectRow, btnRow)
}

func (c *DiscordChannel) showVPSControlPicker(s *discordgo.Session, ic *discordgo.InteractionCreate, op string, fromComponent, ephemeral bool) {
	isRestart := op == "restart"
	title := "🚀 Khởi động dịch vụ VPS"
	desc := "Chọn hệ thống bạn muốn khởi động từ danh sách thả xuống bên dưới."
	if isRestart {
		title = "🔄 Khởi động lại dịch vụ VPS"
		desc = "Chọn nhóm ứng dụng hoặc dịch vụ cần khởi động lại từ danh sách bên dưới."
	}
	targets := vpsStackTargets(isRestart)
	opts := make([]discordgo.SelectMenuOption, 0, len(targets))
	for _, t := range targets {
		opts = append(opts, discordgo.SelectMenuOption{
			Label:       t.Label,
			Value:       t.Value,
			Description: t.Desc,
		})
	}
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	}
	embed := uiEmbed(title, desc, uiColorPrimary, nil, "Yêu cầu đã mở khóa phiên quyền Root")
	selectRow := uiSelectMenuRow("ui:infra:vps:"+op+":pick", "Chọn hệ thống hoặc dịch vụ...", opts)
	btnRow := uiActionRow(
		uiButton("ui:modal:np-unlock", "Mở khóa quyền Root", discordgo.PrimaryButton),
		uiButton("ui:infra:vitals:all", "Kiểm tra máy chủ", discordgo.SecondaryButton),
	)
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, selectRow, btnRow)
}

func (c *DiscordChannel) runVPSControlCard(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, op, target string, fromComponent bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, false)
	}
	out, err := callUIAPIWithTimeout("vps_control", map[string]any{
		"control_op": op,
		"target":     target,
		"user_id":    user.ID,
	}, 70*time.Second)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Thao tác máy chủ thất bại", err.Error()), false, deferred,
			uiActionRow(
				uiButton("ui:modal:np-unlock", "Mở khóa quyền Root", discordgo.PrimaryButton),
				uiButton("ui:infra:vps:"+op, "Chọn lại dịch vụ", discordgo.SecondaryButton),
			))
		return
	}
	if uiBool(out, "needs_pin") {
		embed := uiEmbed(
			"🔐 Cần mở khóa quyền Root",
			fmt.Sprintf("Thao tác với **%s** cần phiên quyền quản trị đang mở.\nBấm nút **Mở khóa quyền Root** bên dưới để nhập mã PIN 6 số trong biểu mẫu ẩn, sau đó bấm **Thực hiện lại**.", friendlyStackName(target)),
			uiColorWarn,
			nil,
			"Mã PIN luôn được ẩn hoàn toàn khỏi kênh chat",
		)
		row := uiActionRow(
			uiButton("ui:modal:np-unlock", "Mở khóa quyền Root", discordgo.PrimaryButton),
			uiButton("ui:infra:vps:"+op+":"+target, "Thực hiện lại", discordgo.SuccessButton),
			uiButton("ui:infra:vitals:all", "Kiểm tra máy chủ", discordgo.SecondaryButton),
		)
		c.sendInteractionCard(s, ic, embed, true, deferred, row)
		return
	}

	verb := "Khởi động"
	if op == "restart" {
		verb = "Khởi động lại"
	}
	var lines []string
	if steps := uiSlice(out, "steps"); len(steps) > 0 {
		for _, st := range steps {
			if txt, ok := st.(string); ok && strings.TrimSpace(txt) != "" {
				clean := strings.ReplaceAll(strings.ReplaceAll(txt, "[OK] ", "✅ "), "[ERR] ", "❌ ")
				lines = append(lines, "• "+clean)
			}
		}
	} else if state := uiStr(out, "state"); state != "" {
		lines = append(lines, fmt.Sprintf("Trạng thái hiện tại: %s", friendlyServiceState(state)))
	}
	if len(lines) == 0 {
		lines = append(lines, "Đã hoàn tất yêu cầu trên máy chủ.")
	}
	embed := uiSuccessEmbed(
		fmt.Sprintf("%s · %s", verb, friendlyStackName(target)),
		strings.Join(lines, "\n"),
		"Hoàn tất điều khiển dịch vụ",
	)
	row := uiActionRow(
		uiButton("ui:infra:vitals:all", "Kiểm tra máy chủ", discordgo.PrimaryButton),
		uiButton("ui:infra:vps:"+op, "Chọn dịch vụ khác", discordgo.SecondaryButton),
		uiButton("ui:go:np-logs", "Xem nhật ký", discordgo.SecondaryButton),
	)
	c.sendInteractionCard(s, ic, embed, false, deferred, row)
}
