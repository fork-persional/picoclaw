package slack

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/identity"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/media"
	"github.com/sipeed/picoclaw/pkg/utils"
)

type SlackChannel struct {
	*channels.BaseChannel
	bc                *config.Channel
	config            *config.SlackSettings
	api               *slack.Client
	socketClient      *socketmode.Client
	botUserID         string
	botName           string
	teamID            string
	ctx               context.Context
	cancel            context.CancelFunc
	pendingAcks       sync.Map
	uploadFileFn      func(context.Context, slack.UploadFileParameters) error
	postTextFn        func(context.Context, string, string, string) error
	postPlaceholderFn func(context.Context, string, string, string) (string, error)
	updateTextFn      func(context.Context, string, string, string) error
	deleteMsgFn       func(context.Context, string, string) error

	placeholderAnimMu sync.Mutex
	placeholderAnims  map[string]*slackPlaceholderAnim
}

type slackPlaceholderAnim struct {
	messageTS string
	cancel    context.CancelFunc
	done      chan struct{}
}

type slackMessageRef struct {
	ChannelID string
	Timestamp string
}

func NewSlackChannel(
	bc *config.Channel,
	cfg *config.SlackSettings,
	messageBus *bus.MessageBus,
) (*SlackChannel, error) {
	if cfg.BotToken.String() == "" || cfg.AppToken.String() == "" {
		return nil, fmt.Errorf("slack bot_token and app_token are required")
	}

	api := slack.New(
		cfg.BotToken.String(),
		slack.OptionAppLevelToken(cfg.AppToken.String()),
	)

	socketClient := socketmode.New(api)

	base := channels.NewBaseChannel("slack", cfg, messageBus, bc.AllowFrom,
		channels.WithMaxMessageLength(40000),
		channels.WithGroupTrigger(bc.GroupTrigger),
		channels.WithReasoningChannelID(bc.ReasoningChannelID),
	)

	ch := &SlackChannel{
		BaseChannel:  base,
		bc:           bc,
		config:       cfg,
		api:          api,
		socketClient: socketClient,
		uploadFileFn: func(ctx context.Context, params slack.UploadFileParameters) error {
			_, err := api.UploadFileContext(ctx, params)
			return err
		},
		postTextFn: func(ctx context.Context, channelID, threadTS, text string) error {
			opts := []slack.MsgOption{slack.MsgOptionText(text, false)}
			if threadTS != "" {
				opts = append(opts, slack.MsgOptionTS(threadTS))
			}
			_, _, err := api.PostMessageContext(ctx, channelID, opts...)
			return err
		},
		postPlaceholderFn: func(ctx context.Context, channelID, threadTS, text string) (string, error) {
			opts := []slack.MsgOption{slack.MsgOptionText(text, false)}
			if threadTS != "" {
				opts = append(opts, slack.MsgOptionTS(threadTS))
			}
			_, ts, err := api.PostMessageContext(ctx, channelID, opts...)
			return ts, err
		},
		updateTextFn: func(ctx context.Context, channelID, ts, text string) error {
			_, _, _, err := api.UpdateMessageContext(ctx, channelID, ts, slack.MsgOptionText(text, false))
			return err
		},
		deleteMsgFn: func(ctx context.Context, channelID, ts string) error {
			_, _, err := api.DeleteMessageContext(ctx, channelID, ts)
			return err
		},
	}
	ch.SetOwner(ch)
	return ch, nil
}

func (c *SlackChannel) Start(ctx context.Context) error {
	logger.InfoC("slack", "Starting Slack channel (Socket Mode)")

	c.ctx, c.cancel = context.WithCancel(ctx)

	authResp, err := c.api.AuthTest()
	if err != nil {
		return fmt.Errorf("slack auth test failed: %w", err)
	}
	c.botUserID = authResp.UserID
	c.botName = strings.TrimSpace(authResp.User)
	c.teamID = authResp.TeamID

	logger.InfoCF("slack", "Slack bot connected", map[string]any{
		"bot_user_id": c.botUserID,
		"bot_name":    c.botName,
		"team":        authResp.Team,
	})

	go c.eventLoop()

	go func() {
		if err := c.socketClient.RunContext(c.ctx); err != nil {
			if c.ctx.Err() == nil {
				logger.ErrorCF("slack", "Socket Mode connection error", map[string]any{
					"error": err.Error(),
				})
			}
		}
	}()

	c.SetRunning(true)
	logger.InfoC("slack", "Slack channel started (Socket Mode)")
	return nil
}

// BotDisplayName returns the resolved Slack bot display name for disconnect UI.
func (c *SlackChannel) BotDisplayName(_ string) string {
	if c != nil && strings.TrimSpace(c.botName) != "" {
		return strings.TrimSpace(c.botName)
	}
	return "Harness"
}

func (c *SlackChannel) Stop(ctx context.Context) error {
	logger.InfoC("slack", "Stopping Slack channel")

	if c.cancel != nil {
		c.cancel()
	}
	c.stopAllPlaceholderAnims()

	c.SetRunning(false)
	logger.InfoC("slack", "Slack channel stopped")
	return nil
}

func (c *SlackChannel) Send(ctx context.Context, msg bus.OutboundMessage) ([]string, error) {
	if !c.IsRunning() {
		return nil, channels.ErrNotRunning
	}

	deliveryChatID, channelID, threadTS := resolveSlackOutboundTarget(msg.ChatID, &msg.Context)
	if channelID == "" {
		return nil, fmt.Errorf("invalid slack chat ID: %s", msg.ChatID)
	}
	c.stopPlaceholderAnim(deliveryChatID)

	blocks, fallback := buildSlackRichBlocks(msg.Content)
	opts := []slack.MsgOption{
		slack.MsgOptionText(fallback, false),
	}
	if len(blocks) > 0 {
		opts = append(opts, slack.MsgOptionBlocks(blocks...))
	}

	if msg.ReplyToMessageID != "" && threadTS == "" {
		// Answer to the message by creating a Thread under it
		opts = append(opts, slack.MsgOptionTS(msg.ReplyToMessageID))
	} else if threadTS != "" {
		// If we are already in a thread, continue in the thread
		opts = append(opts, slack.MsgOptionTS(threadTS))
	}

	_, ts, err := c.api.PostMessageContext(ctx, channelID, opts...)
	if err != nil {
		return nil, fmt.Errorf("slack send: %w", channels.ErrTemporary)
	}

	if ref, ok := c.pendingAcks.LoadAndDelete(deliveryChatID); ok {
		msgRef, ok := ref.(slackMessageRef)
		if !ok {
			return []string{ts}, nil
		}
		c.api.AddReaction("white_check_mark", slack.ItemRef{
			Channel:   msgRef.ChannelID,
			Timestamp: msgRef.Timestamp,
		})
	}

	logger.DebugCF("slack", "Message sent", map[string]any{
		"channel_id": channelID,
		"thread_ts":  threadTS,
	})

	return []string{ts}, nil
}

// SendPlaceholder implements channels.PlaceholderCapable with an animated 3-dot indicator.
func (c *SlackChannel) SendPlaceholder(ctx context.Context, chatID string) (string, error) {
	if c.bc == nil || !c.bc.Placeholder.Enabled {
		return "", nil
	}
	channelID, threadTS := parseSlackChatID(chatID)
	if channelID == "" {
		return "", nil
	}

	baseLabel := normalizeSlackPlaceholderBase(c.bc.Placeholder.GetRandomText())
	ts, err := c.postPlaceholder(ctx, channelID, threadTS, formatSlackPlaceholderFrame(baseLabel, "."))
	if err != nil {
		return "", err
	}
	if ts != "" {
		c.startPlaceholderAnim(chatID, channelID, ts, baseLabel, 1500*time.Millisecond)
	}
	return ts, nil
}

// EditMessage implements channels.MessageEditor so placeholders are replaced in place.
func (c *SlackChannel) EditMessage(ctx context.Context, chatID, messageID, content string) error {
	c.stopPlaceholderAnim(chatID)
	channelID, _ := parseSlackChatID(chatID)
	if channelID == "" || strings.TrimSpace(messageID) == "" {
		return fmt.Errorf("invalid slack edit target: chat=%q msg=%q", chatID, messageID)
	}
	if err := c.updateText(ctx, channelID, messageID, content); err != nil {
		return fmt.Errorf("slack edit: %w", err)
	}
	if ref, ok := c.pendingAcks.LoadAndDelete(chatID); ok {
		if msgRef, ok := ref.(slackMessageRef); ok && c.api != nil {
			_ = c.api.AddReaction("white_check_mark", slack.ItemRef{
				Channel:   msgRef.ChannelID,
				Timestamp: msgRef.Timestamp,
			})
		}
	}
	return nil
}

// DeleteMessage implements channels.MessageDeleter.
func (c *SlackChannel) DeleteMessage(ctx context.Context, chatID, messageID string) error {
	c.stopPlaceholderAnim(chatID)
	channelID, _ := parseSlackChatID(chatID)
	if channelID == "" || strings.TrimSpace(messageID) == "" {
		return nil
	}
	return c.deleteMsg(ctx, channelID, messageID)
}

func (c *SlackChannel) postPlaceholder(ctx context.Context, channelID, threadTS, text string) (string, error) {
	if c.postPlaceholderFn != nil {
		return c.postPlaceholderFn(ctx, channelID, threadTS, text)
	}
	if c.api == nil {
		return "", fmt.Errorf("slack client not initialized")
	}
	opts := []slack.MsgOption{slack.MsgOptionText(text, false)}
	if threadTS != "" {
		opts = append(opts, slack.MsgOptionTS(threadTS))
	}
	_, ts, err := c.api.PostMessageContext(ctx, channelID, opts...)
	return ts, err
}

func (c *SlackChannel) updateText(ctx context.Context, channelID, ts, text string) error {
	if c.updateTextFn != nil {
		return c.updateTextFn(ctx, channelID, ts, text)
	}
	if c.api == nil {
		return fmt.Errorf("slack client not initialized")
	}
	blocks, fallback := buildSlackRichBlocks(text)
	opts := []slack.MsgOption{slack.MsgOptionText(fallback, false)}
	if len(blocks) > 0 {
		opts = append(opts, slack.MsgOptionBlocks(blocks...))
	}
	_, _, _, err := c.api.UpdateMessageContext(ctx, channelID, ts, opts...)
	return err
}

func (c *SlackChannel) deleteMsg(ctx context.Context, channelID, ts string) error {
	if c.deleteMsgFn != nil {
		return c.deleteMsgFn(ctx, channelID, ts)
	}
	if c.api == nil {
		return nil
	}
	_, _, err := c.api.DeleteMessageContext(ctx, channelID, ts)
	return err
}

func normalizeSlackPlaceholderBase(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimRight(s, ".… ")
	if s == "" {
		return "Đang nhập"
	}
	return s
}

func formatSlackPlaceholderFrame(baseLabel, dots string) string {
	return "_" + baseLabel + " " + dots + "_"
}

func (c *SlackChannel) startPlaceholderAnim(chatID, channelID, messageTS, baseLabel string, interval time.Duration) {
	chatID = strings.TrimSpace(chatID)
	channelID = strings.TrimSpace(channelID)
	messageTS = strings.TrimSpace(messageTS)
	if chatID == "" || channelID == "" || messageTS == "" {
		return
	}
	if interval <= 0 {
		interval = 1500 * time.Millisecond
	}

	c.stopPlaceholderAnim(chatID)

	animCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	anim := &slackPlaceholderAnim{
		messageTS: messageTS,
		cancel:    cancel,
		done:      make(chan struct{}),
	}

	c.placeholderAnimMu.Lock()
	if c.placeholderAnims == nil {
		c.placeholderAnims = make(map[string]*slackPlaceholderAnim)
	}
	c.placeholderAnims[chatID] = anim
	c.placeholderAnimMu.Unlock()

	go func() {
		defer close(anim.done)
		defer cancel()
		frames := []string{"..", "...", "."}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		idx := 0
		for {
			select {
			case <-animCtx.Done():
				return
			case <-ticker.C:
				frame := frames[idx%len(frames)]
				idx++
				callCtx, callCancel := context.WithTimeout(animCtx, 5*time.Second)
				err := c.updateText(callCtx, channelID, messageTS, formatSlackPlaceholderFrame(baseLabel, frame))
				callCancel()
				if err != nil || animCtx.Err() != nil {
					return
				}
			}
		}
	}()
}

func (c *SlackChannel) stopPlaceholderAnim(chatID string) {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return
	}
	c.placeholderAnimMu.Lock()
	anim := c.placeholderAnims[chatID]
	delete(c.placeholderAnims, chatID)
	c.placeholderAnimMu.Unlock()
	if anim == nil {
		return
	}
	anim.cancel()
	<-anim.done
}

func (c *SlackChannel) stopAllPlaceholderAnims() {
	c.placeholderAnimMu.Lock()
	if len(c.placeholderAnims) == 0 {
		c.placeholderAnimMu.Unlock()
		return
	}
	all := make([]*slackPlaceholderAnim, 0, len(c.placeholderAnims))
	for chatID, anim := range c.placeholderAnims {
		all = append(all, anim)
		delete(c.placeholderAnims, chatID)
	}
	c.placeholderAnimMu.Unlock()
	for _, anim := range all {
		anim.cancel()
		<-anim.done
	}
}

// SendMedia implements the channels.MediaSender interface.
func (c *SlackChannel) SendMedia(ctx context.Context, msg bus.OutboundMediaMessage) ([]string, error) {
	if !c.IsRunning() {
		return nil, channels.ErrNotRunning
	}

	_, channelID, threadTS := resolveSlackMediaOutboundTarget(msg.ChatID, &msg.Context)
	if channelID == "" {
		return nil, fmt.Errorf("invalid slack chat ID: %s", msg.ChatID)
	}

	store := c.GetMediaStore()
	if store == nil {
		return nil, fmt.Errorf("no media store available: %w", channels.ErrSendFailed)
	}

	caption := slackFirstMediaCaption(msg.Parts)
	sentAny := false
	for _, part := range msg.Parts {
		localPath, err := store.Resolve(part.Ref)
		if err != nil {
			logger.ErrorCF("slack", "Failed to resolve media ref", map[string]any{
				"ref":   part.Ref,
				"error": err.Error(),
			})
			continue
		}

		filename := part.Filename
		if filename == "" {
			filename = "file"
		}

		title := part.Caption
		if title == "" {
			title = filename
		}

		err = c.uploadFileFn(ctx, slack.UploadFileParameters{
			Channel:         channelID,
			ThreadTimestamp: threadTS,
			File:            localPath,
			Filename:        filename,
			Title:           title,
		})
		if err != nil {
			logger.ErrorCF("slack", "Failed to upload media", map[string]any{
				"filename": filename,
				"error":    err.Error(),
			})
			return nil, fmt.Errorf("slack send media: %w", channels.ErrTemporary)
		}
		sentAny = true
	}

	if sentAny && caption != "" {
		if err := c.postTextFn(ctx, channelID, threadTS, caption); err != nil {
			return nil, fmt.Errorf("slack send media caption fallback: %w", channels.ErrTemporary)
		}
	}

	// UploadFile does not expose the posted message timestamp in its
	// response; returning nil avoids conflating file IDs with message IDs.
	return nil, nil
}

func slackFirstMediaCaption(parts []bus.MediaPart) string {
	for _, part := range parts {
		if caption := strings.TrimSpace(part.Caption); caption != "" {
			return caption
		}
	}
	return ""
}

// ReactToMessage implements channels.ReactionCapable.
// It adds an "eyes" (👀) reaction to the inbound message and returns an undo function
// that removes the reaction.
func (c *SlackChannel) ReactToMessage(ctx context.Context, chatID, messageID string) (func(), error) {
	channelID, _ := parseSlackChatID(chatID)
	if channelID == "" {
		return func() {}, nil
	}

	c.api.AddReaction("eyes", slack.ItemRef{
		Channel:   channelID,
		Timestamp: messageID,
	})

	return func() {
		c.api.RemoveReaction("eyes", slack.ItemRef{
			Channel:   channelID,
			Timestamp: messageID,
		})
	}, nil
}

func (c *SlackChannel) eventLoop() {
	for {
		select {
		case <-c.ctx.Done():
			return
		case event, ok := <-c.socketClient.Events:
			if !ok {
				return
			}
			switch event.Type {
			case socketmode.EventTypeEventsAPI:
				c.handleEventsAPI(event)
			case socketmode.EventTypeSlashCommand:
				c.handleSlashCommand(event)
			case socketmode.EventTypeInteractive:
				c.handleInteractiveEvent(event)
			}
		}
	}
}

func (c *SlackChannel) handleEventsAPI(event socketmode.Event) {
	if event.Request != nil {
		c.socketClient.Ack(*event.Request)
	}

	eventsAPIEvent, ok := event.Data.(slackevents.EventsAPIEvent)
	if !ok {
		return
	}

	switch ev := eventsAPIEvent.InnerEvent.Data.(type) {
	case *slackevents.MessageEvent:
		c.handleMessageEvent(ev)
	case *slackevents.AppMentionEvent:
		c.handleAppMention(ev)
	}
}

func (c *SlackChannel) handleMessageEvent(ev *slackevents.MessageEvent) {
	if ev.User == c.botUserID || ev.User == "" {
		return
	}
	if ev.BotID != "" {
		return
	}
	if ev.SubType != "" && ev.SubType != "file_share" {
		return
	}

	// check allowlist to avoid downloading attachments for rejected users
	sender := bus.SenderInfo{
		Platform:    "slack",
		PlatformID:  ev.User,
		CanonicalID: identity.BuildCanonicalID("slack", ev.User),
	}
	if !c.IsAllowedSender(sender) {
		logger.DebugCF("slack", "Message rejected by allowlist", map[string]any{
			"user_id": ev.User,
		})
		return
	}

	senderID := ev.User
	channelID := ev.Channel
	threadTS := ev.ThreadTimeStamp
	messageTS := ev.TimeStamp

	chatID := channelID
	if threadTS != "" {
		chatID = channelID + "/" + threadTS
	}

	c.pendingAcks.Store(chatID, slackMessageRef{
		ChannelID: channelID,
		Timestamp: messageTS,
	})

	content := ev.Text
	content = c.stripBotMention(content)

	// In non-DM channels, apply group trigger filtering
	if !strings.HasPrefix(channelID, "D") {
		respond, cleaned := c.ShouldRespondInGroup(false, content)
		if !respond {
			return
		}
		content = cleaned
	}

	var mediaPaths []string

	scope := channels.BuildMediaScope("slack", chatID, messageTS)

	// Helper to register a local file with the media store
	storeMedia := func(localPath, filename string) string {
		if store := c.GetMediaStore(); store != nil {
			ref, err := store.Store(localPath, media.MediaMeta{
				Filename:      filename,
				Source:        "slack",
				CleanupPolicy: media.CleanupPolicyDeleteOnCleanup,
			}, scope)
			if err == nil {
				return ref
			}
		}
		return localPath // fallback
	}

	if ev.Message != nil && len(ev.Message.Files) > 0 {
		for _, file := range ev.Message.Files {
			localPath := c.downloadSlackFile(file)
			if localPath == "" {
				continue
			}
			mediaPaths = append(mediaPaths, storeMedia(localPath, file.Name))
			content += fmt.Sprintf("\n[file: %s]", file.Name)
		}
	}

	if strings.TrimSpace(content) == "" {
		return
	}

	if c.maybeHandleShortcut(channelID, threadTS, content) {
		return
	}

	peerKind := "channel"
	if strings.HasPrefix(channelID, "D") {
		peerKind = "direct"
	}

	metadata := map[string]string{
		"message_ts": messageTS,
		"channel_id": channelID,
		"thread_ts":  threadTS,
		"platform":   "slack",
		"team_id":    c.teamID,
	}

	logger.DebugCF("slack", "Received message", map[string]any{
		"sender_id":  senderID,
		"chat_id":    chatID,
		"preview":    utils.Truncate(content, 50),
		"has_thread": threadTS != "",
	})

	inboundCtx := bus.InboundContext{
		Channel:   c.Name(),
		Account:   c.teamID,
		ChatID:    chatID,
		ChatType:  peerKind,
		SenderID:  senderID,
		MessageID: messageTS,
		SpaceID:   c.teamID,
		SpaceType: "workspace",
		Raw:       metadata,
	}
	if threadTS != "" {
		inboundCtx.TopicID = threadTS
	}

	c.HandleInboundContext(c.ctx, chatID, content, mediaPaths, inboundCtx, sender)
}

func (c *SlackChannel) handleAppMention(ev *slackevents.AppMentionEvent) {
	if ev.User == c.botUserID {
		return
	}

	if !c.IsAllowedSender(bus.SenderInfo{
		Platform:    "slack",
		PlatformID:  ev.User,
		CanonicalID: identity.BuildCanonicalID("slack", ev.User),
	}) {
		logger.DebugCF("slack", "Mention rejected by allowlist", map[string]any{
			"user_id": ev.User,
		})
		return
	}

	senderID := ev.User
	mentionSender := bus.SenderInfo{
		Platform:    "slack",
		PlatformID:  senderID,
		CanonicalID: identity.BuildCanonicalID("slack", senderID),
	}
	channelID := ev.Channel
	threadTS := ev.ThreadTimeStamp
	messageTS := ev.TimeStamp

	var chatID string
	if threadTS != "" {
		chatID = channelID + "/" + threadTS
	} else {
		chatID = channelID + "/" + messageTS
	}

	c.pendingAcks.Store(chatID, slackMessageRef{
		ChannelID: channelID,
		Timestamp: messageTS,
	})

	content := c.stripBotMention(ev.Text)

	if strings.TrimSpace(content) == "" {
		return
	}

	if c.maybeHandleShortcut(channelID, threadTS, content) {
		return
	}

	mentionPeerKind := "channel"
	if strings.HasPrefix(channelID, "D") {
		mentionPeerKind = "direct"
	}

	metadata := map[string]string{
		"message_ts": messageTS,
		"channel_id": channelID,
		"thread_ts":  threadTS,
		"platform":   "slack",
		"is_mention": "true",
		"team_id":    c.teamID,
	}
	topicTS := threadTS
	if topicTS == "" {
		topicTS = messageTS
	}
	inboundCtx := bus.InboundContext{
		Channel:   c.Name(),
		Account:   c.teamID,
		ChatID:    chatID,
		ChatType:  mentionPeerKind,
		TopicID:   topicTS,
		SenderID:  senderID,
		MessageID: messageTS,
		SpaceID:   c.teamID,
		SpaceType: "workspace",
		Mentioned: true,
		Raw:       metadata,
	}

	c.HandleInboundContext(c.ctx, chatID, content, nil, inboundCtx, mentionSender)
}

func (c *SlackChannel) handleSlashCommand(event socketmode.Event) {
	cmd, ok := event.Data.(slack.SlashCommand)
	if !ok {
		return
	}

	if event.Request != nil {
		c.socketClient.Ack(*event.Request)
	}

	cmdSender := bus.SenderInfo{
		Platform:    "slack",
		PlatformID:  cmd.UserID,
		CanonicalID: identity.BuildCanonicalID("slack", cmd.UserID),
	}
	if !c.IsAllowedSender(cmdSender) {
		logger.DebugCF("slack", "Slash command rejected by allowlist", map[string]any{
			"user_id": cmd.UserID,
		})
		return
	}

	senderID := cmd.UserID
	channelID := cmd.ChannelID
	chatID := channelID
	content := cmd.Text

	if strings.TrimSpace(content) == "" {
		content = cmd.Command
	}
	if strings.TrimSpace(content) == "" {
		content = "/fxz"
	}
	if c.maybeHandleShortcut(channelID, "", content) {
		return
	}

	metadata := map[string]string{
		"channel_id": channelID,
		"platform":   "slack",
		"is_command": "true",
		"trigger_id": cmd.TriggerID,
		"team_id":    c.teamID,
	}

	logger.DebugCF("slack", "Slash command received", map[string]any{
		"sender_id": senderID,
		"command":   cmd.Command,
		"text":      utils.Truncate(content, 50),
	})
	peerKind := "channel"
	if strings.HasPrefix(channelID, "D") {
		peerKind = "direct"
	}
	inboundCtx := bus.InboundContext{
		Channel:   c.Name(),
		Account:   c.teamID,
		ChatID:    channelID,
		ChatType:  peerKind,
		SenderID:  senderID,
		SpaceID:   c.teamID,
		SpaceType: "workspace",
		Raw:       metadata,
	}

	c.HandleInboundContext(c.ctx, chatID, content, nil, inboundCtx, cmdSender)
}

func (c *SlackChannel) downloadSlackFile(file slack.File) string {
	downloadURL := file.URLPrivateDownload
	if downloadURL == "" {
		downloadURL = file.URLPrivate
	}
	if downloadURL == "" {
		logger.ErrorCF("slack", "No download URL for file", map[string]any{"file_id": file.ID})
		return ""
	}

	return utils.DownloadFile(downloadURL, file.Name, utils.DownloadOptions{
		LoggerPrefix: "slack",
		ExtraHeaders: map[string]string{
			"Authorization": "Bearer " + c.config.BotToken.String(),
		},
	})
}

func (c *SlackChannel) stripBotMention(text string) string {
	mention := fmt.Sprintf("<@%s>", c.botUserID)
	text = strings.ReplaceAll(text, mention, "")
	return strings.TrimSpace(text)
}

func parseSlackChatID(chatID string) (channelID, threadTS string) {
	parts := strings.SplitN(chatID, "/", 2)
	channelID = parts[0]
	if len(parts) > 1 {
		threadTS = parts[1]
	}
	return channelID, threadTS
}

func resolveSlackOutboundTarget(chatID string, outboundCtx *bus.InboundContext) (string, string, string) {
	deliveryChatID := strings.TrimSpace(chatID)
	if deliveryChatID == "" && outboundCtx != nil {
		deliveryChatID = strings.TrimSpace(outboundCtx.ChatID)
	}
	channelID, threadTS := parseSlackChatID(deliveryChatID)
	if threadTS == "" && outboundCtx != nil {
		threadTS = strings.TrimSpace(outboundCtx.TopicID)
		if threadTS != "" && channelID != "" {
			deliveryChatID = channelID + "/" + threadTS
		}
	}
	return deliveryChatID, channelID, threadTS
}

func resolveSlackMediaOutboundTarget(chatID string, outboundCtx *bus.InboundContext) (string, string, string) {
	deliveryChatID := strings.TrimSpace(chatID)
	if deliveryChatID == "" && outboundCtx != nil {
		deliveryChatID = strings.TrimSpace(outboundCtx.ChatID)
	}
	channelID, threadTS := parseSlackChatID(deliveryChatID)
	if threadTS == "" && outboundCtx != nil {
		threadTS = strings.TrimSpace(outboundCtx.TopicID)
		if threadTS != "" && channelID != "" {
			deliveryChatID = channelID + "/" + threadTS
		}
	}
	return deliveryChatID, channelID, threadTS
}
