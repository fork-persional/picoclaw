package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/sipeed/picoclaw/pkg/channels"
	runtimeevents "github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/logger"
)

const (
	statusEmbedColor   = 0x4F46E5 // Indigo accent per HSCC / FXZ design standard
	statusEditThrottle = 1200 * time.Millisecond
	defaultBotLabel    = "Chronos"
)

type chatStatusState struct {
	mu           sync.Mutex
	turnID       string
	messageID    string
	guildID      string
	replyToMsgID string
	lastStage    string
	lastSentAt   time.Time
	finalized    bool
	cleanupTimer *time.Timer
}

// buildStatusEmbed constructs a compact Indigo embed with zero Unicode emojis.
func buildStatusEmbed(nick, title, detail string) *discordgo.MessageEmbed {
	if strings.TrimSpace(nick) == "" {
		nick = defaultBotLabel
	}
	return &discordgo.MessageEmbed{
		Title:       title,
		Description: detail,
		Color:       statusEmbedColor,
		Footer: &discordgo.MessageEmbedFooter{
			Text: fmt.Sprintf("FXZ harness · %s", nick),
		},
	}
}

// friendlyToolPhase maps raw MCP/built-in tool names into clean Vietnamese operator status phases.
func friendlyToolPhase(nick, toolName string) (string, string) {
	if strings.TrimSpace(nick) == "" {
		nick = defaultBotLabel
	}
	n := strings.ToLower(strings.TrimSpace(toolName))
	if idx := strings.LastIndex(n, "_"); idx >= 0 && strings.HasPrefix(n, "mcp_") {
		// Retain full prefix check below; match substrings directly.
	}

	switch {
	case n == "tool_batch":
		return fmt.Sprintf("%s đang thực thi song song nhiều công cụ...", nick), "Đang gom dữ liệu đa nguồn trong một lượt xử lý."
	case strings.Contains(n, "tool_search"):
		return fmt.Sprintf("%s đang tìm công cụ phù hợp...", nick), "Đang mở khóa công cụ theo ngữ cảnh tác vụ."
	case strings.Contains(n, "weather"):
		return fmt.Sprintf("%s đang tra cứu thời tiết...", nick), "Đang lấy dữ liệu dự báo thời tiết mới nhất."
	case strings.Contains(n, "vps_") || strings.Contains(n, "np_") || strings.Contains(n, "sys_get_vitals") || strings.Contains(n, "sys_get_tunnel"):
		return fmt.Sprintf("%s đang kiểm tra / thao tác trên VPS...", nick), "Đang kết nối tới homeserver310306 để xử lý."
	case strings.Contains(n, "sec_") || strings.Contains(n, "discord_"):
		return fmt.Sprintf("%s đang xử lý bảo mật / quản trị Discord...", nick), "Đang kiểm tra xác thực Zero-Trust & quyền quản trị."
	case strings.Contains(n, "web_search") || strings.Contains(n, "web_fetch") || strings.Contains(n, "http_check") || strings.Contains(n, "rss_"):
		return fmt.Sprintf("%s đang tra cứu thông tin Internet...", nick), "Đang tìm kiếm và trích xuất dữ liệu trực tuyến."
	case strings.Contains(n, "gmail_") || strings.Contains(n, "gcal_"):
		return fmt.Sprintf("%s đang kiểm tra Gmail / Lịch...", nick), "Đang đọc hộp thư hoặc lịch Google Workspace."
	case strings.Contains(n, "jira_") || strings.Contains(n, "lark_") || strings.Contains(n, "git_") || strings.Contains(n, "gh_"):
		return fmt.Sprintf("%s đang lấy dữ liệu Jira / Lark / GitHub...", nick), "Đang tổng hợp thông tin công việc và repository."
	case strings.Contains(n, "wl_") || strings.Contains(n, "yt_") || strings.Contains(n, "memo_"):
		return fmt.Sprintf("%s đang xử lý WaveLink / MemoStack...", nick), "Đang đồng bộ dữ liệu hệ sinh thái dự án."
	case strings.Contains(n, "router_"):
		return fmt.Sprintf("%s đang kiểm tra 9Router-Go...", nick), "Đang đọc quota và trạng thái nhà cung cấp AI."
	case strings.Contains(n, "state_"):
		return fmt.Sprintf("%s đang truy xuất ghi nhớ hệ thống...", nick), "Đang đọc/cập nhật trí nhớ dài hạn SQLite."
	case n == "read_file":
		return fmt.Sprintf("%s đang đọc mẫu định dạng...", nick), "Đang nạp cấu trúc báo cáo chuẩn."
	default:
		return fmt.Sprintf("%s đang thực thi công cụ hỗ trợ...", nick), "Đang lấy dữ liệu để xử lý yêu cầu của bạn."
	}
}

// BotDisplayName implements channels.BotNameProvider using the Discord guild nickname or bot username.
func (c *DiscordChannel) BotDisplayName(chatID string) string {
	return c.botDisplayName(c.guildIDForChat(chatID))
}

func (c *DiscordChannel) botDisplayName(guildID string) string {
	gid := strings.TrimSpace(guildID)
	if gid != "" {
		c.statusMu.RLock()
		cached := c.guildNickCache[gid]
		c.statusMu.RUnlock()
		if cached != "" {
			return cached
		}

		if c.session != nil && c.botUserID != "" {
			var resolved string
			if c.session.State != nil {
				if m, err := c.session.State.Member(gid, c.botUserID); err == nil && m != nil {
					if strings.TrimSpace(m.Nick) != "" {
						resolved = strings.TrimSpace(m.Nick)
					} else if m.User != nil && strings.TrimSpace(m.User.GlobalName) != "" {
						resolved = strings.TrimSpace(m.User.GlobalName)
					} else if m.User != nil && strings.TrimSpace(m.User.Username) != "" {
						resolved = strings.TrimSpace(m.User.Username)
					}
				}
			}
			if resolved == "" {
				if m, err := c.session.GuildMember(gid, c.botUserID); err == nil && m != nil {
					if strings.TrimSpace(m.Nick) != "" {
						resolved = strings.TrimSpace(m.Nick)
					} else if m.User != nil && strings.TrimSpace(m.User.GlobalName) != "" {
						resolved = strings.TrimSpace(m.User.GlobalName)
					} else if m.User != nil && strings.TrimSpace(m.User.Username) != "" {
						resolved = strings.TrimSpace(m.User.Username)
					}
				}
			}
			if resolved != "" {
				c.statusMu.Lock()
				c.guildNickCache[gid] = resolved
				c.statusMu.Unlock()
				return resolved
			}
		}
	}

	if c.session != nil && c.session.State != nil && c.session.State.User != nil {
		if gn := strings.TrimSpace(c.session.State.User.GlobalName); gn != "" {
			return gn
		}
		if un := strings.TrimSpace(c.session.State.User.Username); un != "" {
			return un
		}
	}
	return defaultBotLabel
}

func (c *DiscordChannel) handleGuildMemberUpdate(_ *discordgo.Session, gmu *discordgo.GuildMemberUpdate) {
	if gmu == nil || gmu.Member == nil || gmu.User == nil {
		return
	}
	if c.botUserID == "" || gmu.User.ID != c.botUserID {
		return
	}
	nick := strings.TrimSpace(gmu.Nick)
	if nick == "" {
		nick = strings.TrimSpace(gmu.User.GlobalName)
	}
	if nick == "" {
		nick = strings.TrimSpace(gmu.User.Username)
	}
	if nick != "" {
		c.statusMu.Lock()
		c.guildNickCache[gmu.GuildID] = nick
		c.statusMu.Unlock()
	}
}

func (c *DiscordChannel) guildIDForChat(chatID string) string {
	c.statusMu.RLock()
	gid := c.chatGuildCache[chatID]
	c.statusMu.RUnlock()
	if gid != "" {
		return gid
	}
	if c.session != nil && c.session.State != nil {
		if ch, err := c.session.State.Channel(chatID); err == nil && ch != nil && ch.GuildID != "" {
			c.statusMu.Lock()
			c.chatGuildCache[chatID] = ch.GuildID
			c.statusMu.Unlock()
			return ch.GuildID
		}
	}
	return ""
}

// AttachLiveActionExecutor injects PicoClaw's AgentLoop runner so Gemini Live can execute MCP & VPS tools.
func (c *DiscordChannel) AttachLiveActionExecutor(fn func(ctx context.Context, chatID, senderID, request string) (string, error)) {
	c.statusMu.Lock()
	c.liveActionExec = fn
	c.statusMu.Unlock()
}

// AttachRuntimeEvents subscribes to AgentLoop turn lifecycle events to render a single self-updating Discord Status Embed.
func (c *DiscordChannel) AttachRuntimeEvents(eventBus runtimeevents.Bus) {
	if eventBus == nil {
		return
	}
	c.statusMu.Lock()
	if c.statusSub != nil {
		_ = c.statusSub.Close()
		c.statusSub = nil
	}
	c.statusMu.Unlock()

	sub, err := eventBus.Channel().OfKind(
		runtimeevents.KindAgentTurnStart,
		runtimeevents.KindAgentToolExecStart,
		runtimeevents.KindAgentLLMRequest,
		runtimeevents.KindAgentLLMResponse,
		runtimeevents.KindAgentTurnEnd,
	).Subscribe(c.ctx, runtimeevents.SubscribeOptions{
		Name:         "discord-status-embed-ui",
		Buffer:       64,
		Concurrency:  runtimeevents.Locked,
		Backpressure: runtimeevents.DropOldest,
		PanicPolicy:  runtimeevents.RecoverAndLog,
	}, c.onRuntimeEvent)
	if err != nil {
		logger.WarnCF("discord", "Failed to subscribe live status UI to runtime events", map[string]any{"error": err.Error()})
		return
	}

	c.statusMu.Lock()
	c.statusSub = sub
	c.statusMu.Unlock()
	logger.InfoC("discord", "Discord Live Status Embed UI attached to runtime events")
}

func isInteractiveDiscordEvent(evt runtimeevents.Event, transcriptChannelID string) bool {
	if evt.Scope.Channel != "discord" || strings.TrimSpace(evt.Scope.ChatID) == "" {
		return false
	}
	if transcriptChannelID != "" && evt.Scope.ChatID == transcriptChannelID {
		return false
	}
	senderLower := strings.ToLower(strings.TrimSpace(evt.Scope.SenderID))
	if senderLower == "heartbeat" || senderLower == "cron" {
		return false
	}
	skLower := strings.ToLower(strings.TrimSpace(evt.Scope.SessionKey))
	if skLower == "heartbeat" || strings.HasPrefix(skLower, "agent:cron-") || strings.HasPrefix(skLower, "cron-") || strings.HasPrefix(skLower, "voice:") {
		return false
	}
	return true
}

type decodedEventPayload struct {
	Tool       string `json:"Tool"`
	ContentLen int    `json:"ContentLen"`
	ToolCalls  int    `json:"ToolCalls"`
}

func decodeEventInfo(evt runtimeevents.Event) (decodedEventPayload, int) {
	var p decodedEventPayload
	if evt.Payload != nil {
		if raw, err := json.Marshal(evt.Payload); err == nil {
			_ = json.Unmarshal(raw, &p)
		}
	}
	iter := 0
	if evt.Attrs != nil {
		switch v := evt.Attrs["iteration"].(type) {
		case int:
			iter = v
		case int64:
			iter = int(v)
		case float64:
			iter = int(v)
		}
	}
	return p, iter
}

func (c *DiscordChannel) onRuntimeEvent(ctx context.Context, evt runtimeevents.Event) error {
	if !c.IsRunning() || c.session == nil {
		return nil
	}
	if !isInteractiveDiscordEvent(evt, c.voiceTranscriptChannelID) {
		return nil
	}

	chatID := strings.TrimSpace(evt.Scope.ChatID)
	guildID := strings.TrimSpace(evt.Scope.SpaceID)
	if guildID == "" {
		guildID = c.guildIDForChat(chatID)
	}
	nick := c.botDisplayName(guildID)
	p, iter := decodeEventInfo(evt)

	switch evt.Kind {
	case runtimeevents.KindAgentTurnStart:
		c.upsertStatusEmbed(ctx, chatID, guildID, evt.Scope.TurnID, strings.TrimSpace(evt.Scope.MessageID), "turn_start",
			fmt.Sprintf("%s đang suy nghĩ...", nick),
			"Đang tiếp nhận và phân tích yêu cầu.",
			true)
	case runtimeevents.KindAgentToolExecStart:
		title, desc := friendlyToolPhase(nick, p.Tool)
		c.upsertStatusEmbed(ctx, chatID, guildID, evt.Scope.TurnID, "", "tool:"+p.Tool, title, desc, false)
	case runtimeevents.KindAgentLLMRequest:
		if iter >= 2 {
			c.upsertStatusEmbed(ctx, chatID, guildID, evt.Scope.TurnID, "", fmt.Sprintf("synth:%d", iter),
				fmt.Sprintf("%s đang tổng hợp thông tin...", nick),
				"Đang xâu chuỗi kết quả từ các công cụ đã chạy.",
				false)
		}
	case runtimeevents.KindAgentLLMResponse:
		if p.ToolCalls == 0 && p.ContentLen > 0 {
			c.upsertStatusEmbed(ctx, chatID, guildID, evt.Scope.TurnID, "", "reply",
				fmt.Sprintf("%s đang phản hồi...", nick),
				"Đang hoàn thiện câu trả lời.",
				false)
		}
	case runtimeevents.KindAgentTurnEnd:
		c.scheduleStatusCleanup(chatID, evt.Scope.TurnID)
	}
	return nil
}

func (c *DiscordChannel) getOrCreateChatStatus(chatID string) *chatStatusState {
	c.statusMu.Lock()
	defer c.statusMu.Unlock()
	st, ok := c.statusStates[chatID]
	if !ok {
		st = &chatStatusState{}
		c.statusStates[chatID] = st
	}
	return st
}

func (c *DiscordChannel) upsertStatusEmbed(ctx context.Context, chatID, guildID, turnID, replyToMsgID, stageKey, title, desc string, isTurnStart bool) {
	st := c.getOrCreateChatStatus(chatID)
	var oldMsgID string
	st.mu.Lock()
	if isTurnStart && st.turnID != turnID {
		if st.cleanupTimer != nil {
			st.cleanupTimer.Stop()
			st.cleanupTimer = nil
		}
		if st.messageID != "" && !st.finalized {
			oldMsgID = st.messageID
		}
		st.turnID = turnID
		st.messageID = ""
		st.replyToMsgID = replyToMsgID
		st.finalized = false
		st.lastStage = ""
		st.lastSentAt = time.Time{}
	} else if replyToMsgID != "" && st.replyToMsgID == "" {
		st.replyToMsgID = replyToMsgID
	}
	if st.finalized {
		st.mu.Unlock()
		c.deleteStatusMsgAsync(chatID, oldMsgID)
		return
	}
	if guildID != "" {
		st.guildID = guildID
	}
	if st.turnID == "" {
		st.turnID = turnID
	}
	if st.lastStage == stageKey {
		st.mu.Unlock()
		c.deleteStatusMsgAsync(chatID, oldMsgID)
		return
	}
	if st.messageID != "" && !st.lastSentAt.IsZero() && time.Since(st.lastSentAt) < statusEditThrottle {
		st.mu.Unlock()
		c.deleteStatusMsgAsync(chatID, oldMsgID)
		return
	}
	existingID := st.messageID
	targetGuildID := st.guildID
	st.lastStage = stageKey
	st.lastSentAt = time.Now()
	st.mu.Unlock()

	c.deleteStatusMsgAsync(chatID, oldMsgID)
	nick := c.botDisplayName(targetGuildID)
	embed := buildStatusEmbed(nick, title, desc)

	if c.session == nil {
		return
	}
	opCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if existingID == "" {
		msg, err := c.session.ChannelMessageSendComplex(chatID, &discordgo.MessageSend{
			Embeds: []*discordgo.MessageEmbed{embed},
			Flags:  discordgo.MessageFlagsSuppressNotifications,
		}, discordgo.WithContext(opCtx))
		if err != nil {
			return
		}
		var shouldRecord, shouldDeleteOrphan bool
		st.mu.Lock()
		if st.turnID == turnID && !st.finalized && st.messageID == "" {
			st.messageID = msg.ID
			shouldRecord = true
		} else {
			shouldDeleteOrphan = true
		}
		st.mu.Unlock()
		if shouldRecord && c.BaseChannel != nil {
			if rec, ok := c.GetPlaceholderRecorder().(channels.InflightRecorder); ok && rec != nil {
				rec.RecordInflight("discord", chatID, msg.ID)
			}
		} else if shouldDeleteOrphan {
			c.deleteStatusMsgAsync(chatID, msg.ID)
		}
		return
	}

	emptyContent := ""
	edit := discordgo.NewMessageEdit(chatID, existingID).
		SetContent(emptyContent).
		SetEmbeds([]*discordgo.MessageEmbed{embed})
	_, _ = c.session.ChannelMessageEditComplex(edit, discordgo.WithContext(opCtx))
}

func (c *DiscordChannel) deleteStatusMsgAsync(chatID, msgID string) {
	if msgID == "" || c.session == nil {
		return
	}
	go func() {
		delCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.session.ChannelMessageDelete(chatID, msgID, discordgo.WithContext(delCtx))
	}()
}

func (c *DiscordChannel) markStatusEdited(chatID, msgID string) {
	if msgID == "" {
		return
	}
	c.statusMu.RLock()
	st, ok := c.statusStates[chatID]
	c.statusMu.RUnlock()
	if !ok || st == nil {
		return
	}
	st.mu.Lock()
	if st.messageID == msgID {
		if st.cleanupTimer != nil {
			st.cleanupTimer.Stop()
			st.cleanupTimer = nil
		}
		st.messageID = ""
		st.finalized = true
	}
	st.mu.Unlock()
}

func (c *DiscordChannel) scheduleStatusCleanup(chatID, turnID string) {
	c.statusMu.RLock()
	st, ok := c.statusStates[chatID]
	c.statusMu.RUnlock()
	if !ok {
		return
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	if st.turnID != turnID || st.finalized || st.messageID == "" {
		return
	}
	if st.cleanupTimer != nil {
		st.cleanupTimer.Stop()
	}
	msgID := st.messageID
	st.cleanupTimer = time.AfterFunc(2*time.Second, func() {
		st.mu.Lock()
		shouldDelete := st.turnID == turnID && !st.finalized && st.messageID == msgID
		if shouldDelete {
			st.messageID = ""
			st.finalized = true
		}
		st.mu.Unlock()
		if shouldDelete && c.session != nil {
			_ = c.session.ChannelMessageDelete(chatID, msgID)
		}
	})
}

// dismissStatusMessage deletes the temporary status embed so the final response can be sent
// as a brand-new Discord message (advancing last_message_id so unread indicators & notifications trigger).
// It returns and consumes the inbound message ID once for reply-mention linking.
func (c *DiscordChannel) dismissStatusMessage(ctx context.Context, chatID string) string {
	c.statusMu.RLock()
	st, ok := c.statusStates[chatID]
	c.statusMu.RUnlock()
	if !ok {
		return ""
	}

	st.mu.Lock()
	if st.cleanupTimer != nil {
		st.cleanupTimer.Stop()
		st.cleanupTimer = nil
	}
	msgID := st.messageID
	replyTo := st.replyToMsgID
	alreadyFinal := st.finalized
	st.messageID = ""
	st.replyToMsgID = ""
	st.finalized = true
	st.mu.Unlock()

	if c.BaseChannel != nil {
		if rec, ok := c.GetPlaceholderRecorder().(channels.InflightRecorder); ok && rec != nil {
			rec.ClearInflight("discord", chatID)
		}
	}
	if alreadyFinal {
		return ""
	}
	if msgID != "" && c.session != nil {
		delCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_ = c.session.ChannelMessageDelete(chatID, msgID, discordgo.WithContext(delCtx))
	}
	return replyTo
}

func (c *DiscordChannel) flushActiveStatusDisconnects() {
	if c.session == nil {
		return
	}
	type pendingStatus struct {
		chatID  string
		msgID   string
		guildID string
	}
	c.statusMu.RLock()
	var list []pendingStatus
	for chatID, st := range c.statusStates {
		if st == nil {
			continue
		}
		st.mu.Lock()
		if st.cleanupTimer != nil {
			st.cleanupTimer.Stop()
			st.cleanupTimer = nil
		}
		if !st.finalized && st.messageID != "" {
			st.finalized = true
			list = append(list, pendingStatus{
				chatID:  chatID,
				msgID:   st.messageID,
				guildID: st.guildID,
			})
			st.messageID = ""
		}
		st.mu.Unlock()
	}
	c.statusMu.RUnlock()

	if len(list) == 0 {
		return
	}
	opCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, item := range list {
		gid := item.guildID
		if gid == "" {
			gid = c.guildIDForChat(item.chatID)
		}
		text := stripDiscordUnicodeEmojis(channels.FormatDisconnectFallbackMessage("discord", c.botDisplayName(gid)))
		edit := discordgo.NewMessageEdit(item.chatID, item.msgID).
			SetContent(text).
			SetEmbeds([]*discordgo.MessageEmbed{})
		if _, err := c.session.ChannelMessageEditComplex(edit, discordgo.WithContext(opCtx)); err != nil {
			_, _ = c.session.ChannelMessageSend(item.chatID, text, discordgo.WithContext(opCtx))
		}
	}
}
