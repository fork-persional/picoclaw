package discord

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/bwmarrin/discordgo"
)

const memoStackWebURL = "https://notestephen.vercel.app"

type memoVoteUIPayload struct {
	ProposedTitle string               `json:"proposed_title"`
	Related       []memoVoteUIRelated  `json:"related"`
}

type memoVoteUIRelated struct {
	Title   string `json:"title"`
	Preview string `json:"preview,omitempty"`
}

func (c *DiscordChannel) handleMemoComponent(s *discordgo.Session, ic *discordgo.InteractionCreate, _ *discordgo.User, parts []string, values []string) {
	if len(parts) == 0 {
		return
	}
	switch parts[0] {
	case "list":
		acct := ""
		if len(parts) >= 2 {
			acct = parts[1]
		}
		c.showMemoListCard(s, ic, acct, "", true, false)
	case "acct_pick":
		if len(values) == 1 {
			c.showMemoListCard(s, ic, values[0], "", true, false)
		}
	case "read_pick":
		if len(values) == 1 {
			acct := ""
			if len(parts) >= 2 {
				acct = parts[1]
			}
			c.showMemoDetailCard(s, ic, acct, values[0], true)
		}
	case "accounts":
		c.showMemoAccountsCard(s, ic, true, false)
	case "del_ask":
		if len(parts) < 2 {
			return
		}
		token := parts[1]
		entry, ok := c.ensureUIStore().getDraft(token)
		if !ok {
			c.sendInteractionCard(s, ic, uiErrorEmbed("Phiên đã hết hạn", "Hãy mở lại ghi chú rồi thực hiện thao tác."), true, false)
			return
		}
		if !c.deferComponentUpdate(s, ic) {
			return
		}
		title := uiStr(entry.Data, "title")
		embed := uiEmbed(
			"🗑️ Xác nhận chuyển vào thùng rác",
			fmt.Sprintf("Bạn có chắc muốn chuyển ghi chú **%s** vào thùng rác MemoStack không?\nBạn vẫn có thể khôi phục lại ngay sau đó.", uiOneLine(title, 120)),
			uiColorWarn,
			nil,
			"Thao tác xóa mềm an toàn — có thể khôi phục",
		)
		c.sendInteractionCard(s, ic, embed, true, true, uiActionRow(
			uiButton("ui:memo:del_ok:"+token, "Xác nhận chuyển vào thùng rác", discordgo.DangerButton),
			uiButton("ui:memo:list:"+uiStr(entry.Data, "account"), "Quay lại", discordgo.SecondaryButton),
		))
	case "del_ok":
		if len(parts) < 2 {
			return
		}
		c.runMemoDeleteConfirm(s, ic, parts[1])
	case "restore":
		if len(parts) < 2 {
			return
		}
		c.runMemoRestore(s, ic, parts[1])
	case "dup":
		if len(parts) < 3 {
			return
		}
		c.handleMemoCreateDupChoice(s, ic, parts[1], parts[2])
	}
}

func (c *DiscordChannel) showMemoAccountsCard(s *discordgo.Session, ic *discordgo.InteractionCreate, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("memo_accounts", nil)
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải danh sách tài khoản MemoStack", err.Error()), ephemeral, deferred)
		return
	}
	webURL := uiStr(out, "web_url")
	if webURL == "" {
		webURL = memoStackWebURL
	}
	accs := uiSlice(out, "accounts")
	var desc string
	var opts []discordgo.SelectMenuOption
	if len(accs) == 0 {
		desc = "Chưa có tài khoản MemoStack nào được kết nối.\nBấm **Thêm tài khoản** bên dưới để liên kết an toàn qua biểu mẫu ẩn."
	} else {
		var lines []string
		for _, raw := range accs {
			m, _ := raw.(map[string]any)
			alias := uiStr(m, "alias")
			email := uiStr(m, "email")
			isDef := uiBool(m, "is_default")
			badge := ""
			if isDef {
				badge = " · **Mặc định**"
			}
			lines = append(lines, fmt.Sprintf("• **%s** (%s)%s", alias, email, badge))
			if alias != "" {
				opts = append(opts, discordgo.SelectMenuOption{
					Label:       uiOneLine(alias, 95),
					Value:       alias,
					Description: uiOneLine(email, 95),
				})
			}
		}
		desc = strings.Join(lines, "\n")
	}
	embed := uiEmbed("👤 Tài khoản MemoStack đã kết nối", desc, uiColorSky, nil, "Mọi thông tin đăng nhập được mã hóa trên máy chủ")
	var rows []discordgo.MessageComponent
	if len(opts) > 0 {
		rows = append(rows, uiSelectMenuRow("ui:memo:acct_pick", "Chọn tài khoản để xem ghi chú...", opts))
	}
	rows = append(rows, uiActionRow(
		uiButton("ui:modal:memo-connect", "Thêm tài khoản", discordgo.PrimaryButton),
		uiButton("ui:memo:list", "Xem ghi chú gần đây", discordgo.SecondaryButton),
		uiLinkButton("Mở MemoStack", webURL),
	))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, rows...)
}

func (c *DiscordChannel) showMemoListCard(s *discordgo.Session, ic *discordgo.InteractionCreate, account, tag string, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("memo_list", map[string]any{
		"account": account,
		"tag":     tag,
		"limit":   12,
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tải ghi chú MemoStack", err.Error()), ephemeral, deferred,
			uiActionRow(uiButton("ui:modal:memo-connect", "Kết nối MemoStack", discordgo.PrimaryButton)))
		return
	}

	alias := uiStr(out, "account")
	webURL := uiStr(out, "web_url")
	if webURL == "" {
		webURL = memoStackWebURL
	}
	notes := uiSlice(out, "notes")
	accs := uiSlice(out, "accounts")

	title := "📝 Ghi chú MemoStack gần đây"
	if alias != "" {
		title += " · " + alias
	}
	if tag != "" {
		title += " (" + tag + ")"
	}

	var lines []string
	var noteOpts []discordgo.SelectMenuOption
	for _, raw := range notes {
		m, _ := raw.(map[string]any)
		id := uiStr(m, "id")
		nt := uiStr(m, "title")
		if nt == "" {
			nt = "(Không tiêu đề)"
		}
		folder := uiStr(m, "folder")
		pinMark := ""
		if uiBool(m, "is_pinned") {
			pinMark = "📌 "
		}
		folderPart := ""
		if folder != "" {
			folderPart = " · _" + folder + "_"
		}
		lines = append(lines, fmt.Sprintf("• %s**%s**%s", pinMark, uiOneLine(nt, 85), folderPart))
		if id != "" && len(id) <= 100 && len(noteOpts) < 25 {
			optDesc := "Bấm để đọc chi tiết"
			if folder != "" {
				optDesc = "Thư mục: " + folder
			} else if preview := uiStr(m, "content"); preview != "" {
				optDesc = uiOneLine(preview, 90)
			}
			noteOpts = append(noteOpts, discordgo.SelectMenuOption{
				Label:       uiOneLine(nt, 95),
				Value:       id,
				Description: uiOneLine(optDesc, 95),
			})
		}
	}
	desc := "Chưa có ghi chú nào trong mục này."
	if len(lines) > 0 {
		desc = strings.Join(lines, "\n") + "\n\nChọn tên ghi chú trong danh sách bên dưới để đọc hoặc chỉnh sửa."
	}

	embed := uiEmbed(title, desc, uiColorSky, nil, fmt.Sprintf("Hiển thị %d ghi chú · Dữ liệu nhạy cảm được tự động che", len(notes)))
	var rows []discordgo.MessageComponent
	if len(noteOpts) > 0 {
		rows = append(rows, uiSelectMenuRow("ui:memo:read_pick:"+alias, "Chọn ghi chú để đọc chi tiết...", noteOpts))
	}
	if len(accs) > 1 {
		var acctOpts []discordgo.SelectMenuOption
		for _, raw := range accs {
			m, _ := raw.(map[string]any)
			a := uiStr(m, "alias")
			if a == "" {
				continue
			}
			acctOpts = append(acctOpts, discordgo.SelectMenuOption{
				Label:       "Tài khoản: " + uiOneLine(a, 80),
				Value:       a,
				Description: uiOneLine(uiStr(m, "email"), 95),
				Default:     a == alias,
			})
		}
		if len(acctOpts) > 1 {
			rows = append(rows, uiSelectMenuRow("ui:memo:acct_pick", "Đổi tài khoản MemoStack...", acctOpts))
		}
	}
	rows = append(rows, uiActionRow(
		uiButton("ui:modal:memo-add:"+alias, "Tạo ghi chú mới", discordgo.SuccessButton),
		uiButton("ui:modal:memo-search:"+alias, "Tìm ghi chú", discordgo.PrimaryButton),
		uiButton("ui:memo:list:"+alias, "Làm mới", discordgo.SecondaryButton),
		uiLinkButton("Mở MemoStack", webURL),
	))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, rows...)
}

func (c *DiscordChannel) showMemoReadPicker(s *discordgo.Session, ic *discordgo.InteractionCreate, account string, fromComponent, ephemeral bool) {
	c.showMemoListCard(s, ic, account, "", fromComponent, ephemeral)
}

func (c *DiscordChannel) showMemoSearchCard(s *discordgo.Session, ic *discordgo.InteractionCreate, account, query string, fromComponent, ephemeral bool) {
	var deferred bool
	if fromComponent {
		deferred = c.deferComponentUpdate(s, ic)
	} else {
		deferred = c.deferInteractionResponse(s, ic, ephemeral)
	}
	out, err := callUIAPI("memo_search", map[string]any{
		"account": account,
		"query":   query,
		"limit":   10,
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Tìm kiếm MemoStack thất bại", err.Error()), ephemeral, deferred,
			uiActionRow(uiButton("ui:modal:memo-search:"+account, "Tìm lại", discordgo.PrimaryButton)))
		return
	}
	alias := uiStr(out, "account")
	webURL := uiStr(out, "web_url")
	if webURL == "" {
		webURL = memoStackWebURL
	}
	notes := uiSlice(out, "notes")
	var lines []string
	var opts []discordgo.SelectMenuOption
	for _, raw := range notes {
		m, _ := raw.(map[string]any)
		id := uiStr(m, "id")
		nt := uiStr(m, "title")
		if nt == "" {
			nt = "(Không tiêu đề)"
		}
		preview := uiOneLine(uiStr(m, "content"), 95)
		if preview != "" {
			lines = append(lines, fmt.Sprintf("• **%s**\n  _%s_", uiOneLine(nt, 85), preview))
		} else {
			lines = append(lines, fmt.Sprintf("• **%s**", uiOneLine(nt, 85)))
		}
		if id != "" && len(id) <= 100 && len(opts) < 25 {
			opts = append(opts, discordgo.SelectMenuOption{
				Label:       uiOneLine(nt, 95),
				Value:       id,
				Description: uiOneLine(preview, 95),
			})
		}
	}
	desc := fmt.Sprintf("Không tìm thấy ghi chú nào liên quan tới **%s**.", uiOneLine(query, 80))
	if len(lines) > 0 {
		desc = strings.Join(lines, "\n\n")
	}
	embed := uiEmbed("🔎 Tìm ghi chú · "+uiOneLine(query, 60), desc, uiColorSky, nil, fmt.Sprintf("Tìm thấy %d kết quả", len(notes)))
	var rows []discordgo.MessageComponent
	if len(opts) > 0 {
		rows = append(rows, uiSelectMenuRow("ui:memo:read_pick:"+alias, "Chọn ghi chú để đọc đầy đủ...", opts))
	}
	rows = append(rows, uiActionRow(
		uiButton("ui:modal:memo-search:"+alias, "Tìm từ khóa khác", discordgo.PrimaryButton),
		uiButton("ui:modal:memo-add:"+alias, "Tạo ghi chú mới", discordgo.SuccessButton),
		uiButton("ui:memo:list:"+alias, "Danh sách gần đây", discordgo.SecondaryButton),
		uiLinkButton("Mở MemoStack", webURL),
	))
	c.sendInteractionCard(s, ic, embed, ephemeral, deferred, rows...)
}

func (c *DiscordChannel) showMemoDetailCard(s *discordgo.Session, ic *discordgo.InteractionCreate, account, idOrTitle string, fromComponent bool) {
	// Always keep note details ephemeral to protect privacy in channels.
	var deferred bool
	if fromComponent {
		deferred = c.deferInteractionResponse(s, ic, true)
	} else {
		deferred = c.deferInteractionResponse(s, ic, true)
	}
	out, err := callUIAPI("memo_read", map[string]any{
		"account": account,
		"id":      idOrTitle,
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể mở ghi chú", err.Error()), true, deferred,
			uiActionRow(
				uiButton("ui:memo:list:"+account, "Chọn từ danh sách", discordgo.PrimaryButton),
				uiButton("ui:modal:memo-search:"+account, "Tìm theo tên", discordgo.SecondaryButton),
			))
		return
	}
	alias := uiStr(out, "account")
	note := uiMap(out, "note")
	noteID := uiStr(note, "id")
	title := uiStr(note, "title")
	if title == "" {
		title = "(Không tiêu đề)"
	}
	content := uiStr(note, "content")
	if content == "" {
		content = "_(Ghi chú chưa có nội dung)_"
	}
	folder := uiStr(note, "folder")
	noteURL := uiStr(note, "web_url")
	if noteURL == "" {
		noteURL = memoStackWebURL
	}
	hasSecrets := uiBool(note, "has_secrets")

	var fields []*discordgo.MessageEmbedField
	if folder != "" {
		fields = append(fields, &discordgo.MessageEmbedField{Name: "Thư mục", Value: folder, Inline: true})
	}
	if alias != "" {
		fields = append(fields, &discordgo.MessageEmbedField{Name: "Tài khoản", Value: alias, Inline: true})
	}
	if tags := uiSlice(note, "tags"); len(tags) > 0 {
		var ts []string
		for _, t := range tags {
			if str, ok := t.(string); ok && str != "" {
				ts = append(ts, str)
			}
		}
		if len(ts) > 0 {
			fields = append(fields, &discordgo.MessageEmbedField{Name: "Nhãn", Value: strings.Join(ts, ", "), Inline: true})
		}
	}

	footer := "Hiển thị riêng tư chỉ mình bạn thấy"
	if hasSecrets {
		footer = "Thông tin nhạy cảm đã được tự động che · Mở MemoStack để xem đầy đủ"
	}
	embed := uiEmbed("📄 "+uiOneLine(title, 180), uiTruncate(content, 3400), uiColorSky, fields, footer)

	token := c.ensureUIStore().putDraft("memo_note", map[string]any{
		"id":      noteID,
		"account": alias,
		"title":   title,
		"content": content,
	})

	var btns []discordgo.MessageComponent
	if !hasSecrets && noteID != "" {
		btns = append(btns, uiButton("ui:modal:memo-edit:"+token, "Sửa ghi chú", discordgo.PrimaryButton))
	}
	if !hasSecrets && noteID != "" {
		btns = append(btns, uiButton("ui:memo:del_ask:"+token, "Chuyển vào thùng rác", discordgo.DangerButton))
	}
	btns = append(btns, uiButton("ui:memo:list:"+alias, "Danh sách ghi chú", discordgo.SecondaryButton))
	btns = append(btns, uiLinkButton("Mở trên MemoStack", noteURL))

	c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(btns...))
}

func (c *DiscordChannel) runMemoCreateCard(s *discordgo.Session, ic *discordgo.InteractionCreate, account, title, content string, tags []string, forceCreate bool) {
	deferred := c.deferInteractionResponse(s, ic, true)
	out, err := callUIAPI("memo_create", map[string]any{
		"account":      account,
		"title":        title,
		"content":      content,
		"tags":         tags,
		"force_create": forceCreate,
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tạo ghi chú MemoStack", err.Error()), true, deferred,
			uiActionRow(uiButton("ui:modal:memo-add:"+account, "Thử tạo lại", discordgo.PrimaryButton)))
		return
	}
	alias := uiStr(out, "account")
	if uiStr(out, "status") == "needs_confirmation" {
		related := uiSlice(out, "related_notes")
		token := c.ensureUIStore().putDraft("memo_create_dup", map[string]any{
			"account": alias,
			"title":   title,
			"content": content,
			"tags":    tags,
			"related": related,
		})
		var desc strings.Builder
		desc.WriteString(fmt.Sprintf("Đã tìm thấy ghi chú liên quan tới **%s** trong MemoStack:\n\n", uiOneLine(title, 100)))
		var editBtns []discordgo.MessageComponent
		for i, raw := range related {
			m, _ := raw.(map[string]any)
			rt := uiStr(m, "title")
			if rt == "" {
				rt = "(Không tiêu đề)"
			}
			rp := uiOneLine(uiStr(m, "preview"), 90)
			desc.WriteString(fmt.Sprintf("%d. **%s**\n", i+1, uiOneLine(rt, 90)))
			if rp != "" {
				desc.WriteString(fmt.Sprintf("   _%s_\n", rp))
			}
			if i < 2 {
				editBtns = append(editBtns, uiButton(fmt.Sprintf("ui:memo:dup:edit%d:%s", i, token), "Cập nhật: "+uiOneLine(rt, 42), discordgo.PrimaryButton))
			}
		}
		desc.WriteString("\nBạn muốn cập nhật vào ghi chú sẵn có hay vẫn tạo ghi chú mới?")
		embed := uiEmbed("📋 Phát hiện ghi chú tương tự", desc.String(), uiColorWarn, nil, "Chọn trực tiếp bằng nút bấm bên dưới")
		editBtns = append(editBtns,
			uiButton("ui:memo:dup:create:"+token, "Vẫn tạo ghi chú mới", discordgo.SuccessButton),
			uiButton("ui:memo:dup:cancel:"+token, "Hủy", discordgo.SecondaryButton),
		)
		c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(editBtns...))
		return
	}

	note := uiMap(out, "note")
	noteURL := uiStr(note, "web_url")
	if noteURL == "" {
		noteURL = memoStackWebURL
	}
	embed := uiSuccessEmbed(
		"Đã tạo ghi chú mới trên MemoStack",
		fmt.Sprintf("Đã lưu ghi chú **%s** thành công.", uiOneLine(title, 140)),
		"Tài khoản: "+alias,
	)
	c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
		uiLinkButton("Mở trên MemoStack", noteURL),
		uiButton("ui:memo:list:"+alias, "Xem danh sách ghi chú", discordgo.PrimaryButton),
		uiButton("ui:modal:memo-add:"+alias, "Tạo thêm ghi chú", discordgo.SecondaryButton),
	))
}

func (c *DiscordChannel) handleMemoCreateDupChoice(s *discordgo.Session, ic *discordgo.InteractionCreate, choice, token string) {
	if !c.deferComponentUpdate(s, ic) {
		return
	}
	entry, ok := c.ensureUIStore().getDraft(token)
	if !ok {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Phiên xác nhận đã hết hạn", "Hãy bấm Tạo ghi chú mới để thực hiện lại."), true, true,
			uiActionRow(uiButton("ui:modal:memo-add", "Tạo ghi chú mới", discordgo.PrimaryButton)))
		return
	}
	c.ensureUIStore().deleteDraft(token)

	account := uiStr(entry.Data, "account")
	title := uiStr(entry.Data, "title")
	content := uiStr(entry.Data, "content")
	tags, _ := entry.Data["tags"].([]string)

	if choice == "cancel" {
		embed := uiEmbed("Đã hủy thao tác", "Không có thay đổi nào được thực hiện trên MemoStack.", uiColorPrimary, nil, "")
		c.sendInteractionCard(s, ic, embed, true, true, uiActionRow(uiButton("ui:memo:list:"+account, "Xem danh sách ghi chú", discordgo.SecondaryButton)))
		return
	}
	if choice == "create" {
		out, err := callUIAPI("memo_create", map[string]any{
			"account":      account,
			"title":        title,
			"content":      content,
			"tags":         tags,
			"force_create": true,
		})
		if err != nil {
			c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tạo ghi chú mới", err.Error()), true, true)
			return
		}
		note := uiMap(out, "note")
		noteURL := uiStr(note, "web_url")
		if noteURL == "" {
			noteURL = memoStackWebURL
		}
		embed := uiSuccessEmbed("Đã tạo ghi chú mới", fmt.Sprintf("Đã tạo mới ghi chú **%s** trong MemoStack.", uiOneLine(title, 140)), "")
		c.sendInteractionCard(s, ic, embed, true, true, uiActionRow(
			uiLinkButton("Mở trên MemoStack", noteURL),
			uiButton("ui:memo:list:"+account, "Danh sách ghi chú", discordgo.SecondaryButton),
		))
		return
	}

	idx := 0
	if choice == "edit1" {
		idx = 1
	}
	related, _ := entry.Data["related"].([]any)
	if idx >= len(related) {
		idx = 0
	}
	if len(related) == 0 {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không tìm thấy ghi chú cũ", "Hãy thử lại từ danh sách ghi chú."), true, true)
		return
	}
	targetMap, _ := related[idx].(map[string]any)
	targetID := uiStr(targetMap, "id")
	targetTitle := uiStr(targetMap, "title")
	if title != "" {
		targetTitle = title
	}
	out, err := callUIAPI("memo_update", map[string]any{
		"account": account,
		"id":      targetID,
		"title":   targetTitle,
		"content": content,
		"tags":    tags,
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Cập nhật ghi chú thất bại", err.Error()), true, true)
		return
	}
	note := uiMap(out, "note")
	noteURL := uiStr(note, "web_url")
	if noteURL == "" {
		noteURL = memoStackWebURL
	}
	embed := uiSuccessEmbed("Đã cập nhật ghi chú sẵn có", fmt.Sprintf("Đã cập nhật ghi chú **%s** trong MemoStack.", uiOneLine(targetTitle, 140)), "")
	c.sendInteractionCard(s, ic, embed, true, true, uiActionRow(
		uiLinkButton("Mở trên MemoStack", noteURL),
		uiButton("ui:memo:list:"+account, "Danh sách ghi chú", discordgo.SecondaryButton),
	))
}

func (c *DiscordChannel) runMemoEditSubmit(s *discordgo.Session, ic *discordgo.InteractionCreate, token, title, content string) {
	deferred := c.deferInteractionResponse(s, ic, true)
	entry, ok := c.ensureUIStore().getDraft(token)
	if !ok {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Biểu mẫu đã hết hạn", "Hãy mở lại ghi chú và bấm Sửa ghi chú."), true, deferred)
		return
	}
	account := uiStr(entry.Data, "account")
	noteID := uiStr(entry.Data, "id")
	out, err := callUIAPI("memo_update", map[string]any{
		"account": account,
		"id":      noteID,
		"title":   title,
		"content": content,
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Cập nhật ghi chú thất bại", err.Error()), true, deferred)
		return
	}
	note := uiMap(out, "note")
	noteURL := uiStr(note, "web_url")
	if noteURL == "" {
		noteURL = memoStackWebURL
	}
	embed := uiSuccessEmbed("Đã cập nhật ghi chú", fmt.Sprintf("Ghi chú **%s** đã được lưu thay đổi trên MemoStack.", uiOneLine(title, 140)), "")
	c.sendInteractionCard(s, ic, embed, true, deferred, uiActionRow(
		uiLinkButton("Mở trên MemoStack", noteURL),
		uiButton("ui:memo:list:"+account, "Xem danh sách ghi chú", discordgo.SecondaryButton),
	))
}

func (c *DiscordChannel) runMemoDeleteConfirm(s *discordgo.Session, ic *discordgo.InteractionCreate, token string) {
	if !c.deferComponentUpdate(s, ic) {
		return
	}
	entry, ok := c.ensureUIStore().getDraft(token)
	if !ok {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Phiên đã hết hạn", "Hãy mở lại ghi chú nếu bạn vẫn muốn xóa."), true, true)
		return
	}
	account := uiStr(entry.Data, "account")
	noteID := uiStr(entry.Data, "id")
	out, err := callUIAPI("memo_delete", map[string]any{
		"account": account,
		"id":      noteID,
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể chuyển vào thùng rác", err.Error()), true, true)
		return
	}
	note := uiMap(out, "note")
	title := uiStr(note, "title")
	if title == "" {
		title = uiStr(entry.Data, "title")
	}
	embed := uiSuccessEmbed("Đã chuyển vào thùng rác", fmt.Sprintf("Ghi chú **%s** đã được chuyển vào thùng rác MemoStack.", uiOneLine(title, 140)), "Bấm Khôi phục nếu muốn hoàn tác")
	c.sendInteractionCard(s, ic, embed, true, true, uiActionRow(
		uiButton("ui:memo:restore:"+token, "Khôi phục lại", discordgo.PrimaryButton),
		uiButton("ui:memo:list:"+account, "Danh sách ghi chú", discordgo.SecondaryButton),
	))
}

func (c *DiscordChannel) runMemoRestore(s *discordgo.Session, ic *discordgo.InteractionCreate, token string) {
	if !c.deferComponentUpdate(s, ic) {
		return
	}
	entry, ok := c.ensureUIStore().getDraft(token)
	if !ok {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Phiên đã hết hạn", "Bạn có thể khôi phục trực tiếp trong Thùng rác trên MemoStack."), true, true,
			uiActionRow(uiLinkButton("Mở MemoStack", memoStackWebURL)))
		return
	}
	account := uiStr(entry.Data, "account")
	noteID := uiStr(entry.Data, "id")
	out, err := callUIAPI("memo_restore", map[string]any{
		"account": account,
		"id":      noteID,
	})
	if err != nil {
		c.sendInteractionCard(s, ic, uiErrorEmbed("Khôi phục ghi chú thất bại", err.Error()), true, true)
		return
	}
	note := uiMap(out, "note")
	title := uiStr(note, "title")
	if title == "" {
		title = uiStr(entry.Data, "title")
	}
	embed := uiSuccessEmbed("Đã khôi phục ghi chú", fmt.Sprintf("Ghi chú **%s** đã được đưa trở lại danh sách hoạt động.", uiOneLine(title, 140)), "")
	c.sendInteractionCard(s, ic, embed, true, true, uiActionRow(
		uiButton("ui:memo:list:"+account, "Xem danh sách ghi chú", discordgo.PrimaryButton),
		uiLinkButton("Mở MemoStack", memoStackWebURL),
	))
}

// buildMemoVoteDiscordCard turns AgentLoop's duplicate-note confirmation into a real interactive Embed + Buttons card.
func buildMemoVoteDiscordCard(rawJSON string) (*discordgo.MessageEmbed, []discordgo.MessageComponent, bool) {
	var p memoVoteUIPayload
	if err := json.Unmarshal([]byte(strings.TrimSpace(rawJSON)), &p); err != nil || len(p.Related) == 0 {
		return nil, nil, false
	}
	var desc strings.Builder
	if strings.TrimSpace(p.ProposedTitle) != "" {
		desc.WriteString(fmt.Sprintf("Ghi chú bạn muốn lưu (**%s**) có nội dung gần với các ghi chú sau trong MemoStack:\n\n", uiOneLine(p.ProposedTitle, 100)))
	} else {
		desc.WriteString("Phát hiện ghi chú liên quan đã tồn tại trong MemoStack:\n\n")
	}
	var btns []discordgo.MessageComponent
	for i, n := range p.Related {
		title := strings.TrimSpace(n.Title)
		if title == "" {
			title = "(Không tiêu đề)"
		}
		desc.WriteString(fmt.Sprintf("%d. **%s**\n", i+1, uiOneLine(title, 90)))
		if prev := uiOneLine(n.Preview, 100); prev != "" {
			desc.WriteString(fmt.Sprintf("   _%s_\n", prev))
		}
		if i < 3 {
			lbl := "Cập nhật: " + uiOneLine(title, 40)
			btns = append(btns, uiButton(fmt.Sprintf("ui:mv:edit:%d", i), lbl, discordgo.PrimaryButton))
		}
	}
	desc.WriteString("\nChọn trực tiếp phương án bằng nút bấm bên dưới *(hiệu lực trong 5 phút)*.")

	embed := uiEmbed("📋 Phát hiện ghi chú tương tự trong MemoStack", desc.String(), uiColorWarn, nil, "Bấm nút để cập nhật ghi chú cũ, tạo mới hoặc hủy")
	actionBtns := uiActionRow(
		uiButton("ui:mv:create", "Vẫn tạo ghi chú mới", discordgo.SuccessButton),
		uiButton("ui:mv:cancel", "Hủy thao tác", discordgo.SecondaryButton),
	)
	var rows []discordgo.MessageComponent
	if len(btns) > 0 {
		rows = append(rows, uiActionRow(btns...))
	}
	rows = append(rows, actionBtns)
	return embed, rows, true
}

func (c *DiscordChannel) handleMemoVoteComponent(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, parts []string) {
	if len(parts) == 0 {
		return
	}
	var choiceText, label string
	switch parts[0] {
	case "edit":
		idx := 0
		if len(parts) >= 2 {
			fmt.Sscanf(parts[1], "%d", &idx)
		}
		if idx <= 0 {
			choiceText = "sửa 1"
		} else {
			choiceText = fmt.Sprintf("sửa %d", idx+1)
		}
		label = "Đang cập nhật vào ghi chú đã chọn..."
	case "create":
		choiceText = "tạo mới"
		label = "Đang tạo ghi chú mới trong MemoStack..."
	case "cancel":
		choiceText = "hủy"
		label = "Đang hủy thao tác ghi chú..."
	default:
		return
	}
	if c.deferComponentUpdate(s, ic) {
		embed := uiEmbed("⏳ Đã ghi nhận lựa chọn", label, uiColorPrimary, nil, "Kết quả sẽ hiển thị ngay bên dưới")
		c.sendInteractionCard(s, ic, embed, false, true)
	}
	c.dispatchSlashCommand(ic, user, choiceText)
}
