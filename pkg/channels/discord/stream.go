package discord

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"

	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/logger"
)

const (
	discordMinStreamThrottle      = 700 * time.Millisecond
	discordStreamMaxRunes         = 1950
	discordStreamMinFirst         = 16
	discordStreamMinHeadlineLine  = 20
	discordStreamMinFirstFallback = 60
)

// BeginStream implements channels.StreamingCapable.
// It streams partial LLM output into a single Discord message edited at a safe
// throttle interval (minimum 700ms) while preserving redaction, single-link
// embed limits, control-token buffering, and voice TTS fallback.
func (c *DiscordChannel) BeginStream(_ context.Context, chatID string) (channels.Streamer, error) {
	if c.config == nil || !c.config.Streaming.Enabled {
		return nil, fmt.Errorf("discord streaming disabled in config")
	}
	if c.tts != nil && c.ttsVoiceFn != nil {
		if _, connected := c.ttsVoiceFn(chatID); connected {
			return nil, fmt.Errorf("voice session active; fallback to standard send for TTS")
		}
	}

	streamCfg := c.config.Streaming.WithDefaults(1, 80)
	throttle := time.Duration(streamCfg.ThrottleSeconds) * time.Second
	if throttle < discordMinStreamThrottle {
		throttle = discordMinStreamThrottle
	}

	s := &discordStreamer{
		ch:               c,
		chatID:           chatID,
		throttleInterval: throttle,
		minGrowth:        streamCfg.MinGrowthChars,
		nowFn:            time.Now,
		sendFn:           c.sendChunk,
		sendNoPingFn: func(ctx context.Context, chID, content, replyToID string) (string, error) {
			return c.sendChunkWithPing(ctx, chID, content, replyToID, false)
		},
		editFn:               c.EditMessage,
		editWithComponentsFn: c.editMessageWithComponents,
		sendWithComponentsFn: c.sendChunkWithComponents,
		deleteFn:             c.DeleteMessage,
		dismissStatusFn:      c.dismissStatusMessage,
	}
	if c.BaseChannel != nil {
		if rec, ok := c.GetPlaceholderRecorder().(channels.InflightRecorder); ok && rec != nil {
			s.onCreatedFn = func(chID, msgID string) {
				rec.RecordInflight("discord", chID, msgID)
			}
			s.onClearedFn = func(chID string) {
				rec.ClearInflight("discord", chID)
			}
		}
	}
	return s, nil
}

type discordStreamer struct {
	ch               *DiscordChannel
	chatID           string
	throttleInterval time.Duration
	minGrowth        int

	nowFn           func() time.Time
	sendFn          func(ctx context.Context, channelID, content, replyToID string) (string, error)
	sendNoPingFn    func(ctx context.Context, channelID, content, replyToID string) (string, error)
	editFn               func(ctx context.Context, chatID, messageID, content string) error
	editWithComponentsFn func(ctx context.Context, chatID, messageID, content string, components []discordgo.MessageComponent) error
	sendWithComponentsFn func(ctx context.Context, channelID, content, replyToID string, pingOwner bool, components []discordgo.MessageComponent) (string, error)
	deleteFn             func(ctx context.Context, chatID, messageID string) error
	dismissStatusFn func(ctx context.Context, chatID string) string
	onCreatedFn     func(chatID, msgID string)
	onClearedFn     func(chatID string)

	mu          sync.Mutex
	msgID       string
	pingedOwner bool
	lastContent string
	lastAt      time.Time
	failed      bool
	finalized   bool
}

func (s *discordStreamer) Update(ctx context.Context, content string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.failed {
		return fmt.Errorf("discord streaming disabled after previous failure")
	}
	if s.finalized {
		return nil
	}

	trimmed := strings.TrimSpace(content)
	if s.msgID == "" {
		if !isInitialStreamChunkReady(trimmed) {
			return nil
		}
	} else if utf8.RuneCountInString(trimmed) < discordStreamMinFirst || isDiscordControlPrefix(trimmed) {
		return nil
	}

	now := time.Now()
	if s.nowFn != nil {
		now = s.nowFn()
	}
	if s.msgID != "" {
		if now.Sub(s.lastAt) < s.throttleInterval || content == s.lastContent {
			return nil
		}
	}

	rendered := sanitizeDiscordStreamText(content, true)
	if rendered == "" {
		return nil
	}

	if s.msgID == "" {
		replyToID := ""
		if s.dismissStatusFn != nil {
			replyToID = s.dismissStatusFn(ctx, s.chatID)
		}
		id, err := s.sendFn(ctx, s.chatID, rendered, replyToID)
		if err != nil {
			s.failed = true
			logger.WarnCF("discord", "discord stream initial send failed", map[string]any{
				"chat_id": s.chatID,
				"error":   err.Error(),
			})
			return err
		}
		s.msgID = id
		if replyToID == "" && s.ch != nil && s.ch.ownerUserID != "" {
			s.pingedOwner = true
		}
		if s.onCreatedFn != nil {
			s.onCreatedFn(s.chatID, id)
		}
	} else {
		if s.pingedOwner && s.ch != nil {
			rendered, _ = s.ch.ensureOwnerPing(rendered)
		}
		if err := s.editFn(ctx, s.chatID, s.msgID, rendered); err != nil {
			s.failed = true
			logger.WarnCF("discord", "discord stream edit failed", map[string]any{
				"chat_id":    s.chatID,
				"message_id": s.msgID,
				"error":      err.Error(),
			})
			return err
		}
	}

	s.lastContent = content
	s.lastAt = now
	return nil
}

func (s *discordStreamer) Finalize(ctx context.Context, content string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.finalized = true
	if s.onClearedFn != nil {
		s.onClearedFn(s.chatID)
	}
	finalText := sanitizeDiscordStreamText(strings.TrimSpace(content), false)
	if finalText == "" || finalText == "NO_REPLY" || finalText == "HEARTBEAT_OK" {
		if s.msgID != "" && s.deleteFn != nil {
			_ = s.deleteFn(ctx, s.chatID, s.msgID)
			s.msgID = ""
		}
		return nil
	}

	chunks := splitDiscordStreamChunks(finalText, discordStreamMaxRunes)
	if len(chunks) == 0 {
		return nil
	}

	var components []discordgo.MessageComponent
	if s.ch != nil && s.ch.uiStore != nil {
		if pendingCmd := s.ch.uiStore.takePendingCommand(s.chatID); pendingCmd != "" {
			components = friendlyAIActionRow(pendingCmd)
		}
	}

	if s.msgID != "" {
		if s.pingedOwner && s.ch != nil {
			chunks[0], _ = s.ch.ensureOwnerPing(chunks[0])
		}
		if len(chunks) == 1 && len(components) > 0 && s.editWithComponentsFn != nil {
			if err := s.editWithComponentsFn(ctx, s.chatID, s.msgID, chunks[0], components); err != nil {
				return err
			}
		} else if err := s.editFn(ctx, s.chatID, s.msgID, chunks[0]); err != nil {
			return err
		}
	} else {
		replyToID := ""
		if s.dismissStatusFn != nil {
			replyToID = s.dismissStatusFn(ctx, s.chatID)
		}
		var (
			id  string
			err error
		)
		if len(chunks) == 1 && len(components) > 0 && s.sendWithComponentsFn != nil {
			id, err = s.sendWithComponentsFn(ctx, s.chatID, chunks[0], replyToID, true, components)
		} else {
			id, err = s.sendFn(ctx, s.chatID, chunks[0], replyToID)
		}
		if err != nil {
			return err
		}
		s.msgID = id
	}

	extraSendFn := s.sendNoPingFn
	if extraSendFn == nil {
		extraSendFn = s.sendFn
	}
	lastID := s.msgID
	for i, extra := range chunks[1:] {
		isLast := i == len(chunks[1:])-1
		var (
			id  string
			err error
		)
		if isLast && len(components) > 0 && s.sendWithComponentsFn != nil {
			id, err = s.sendWithComponentsFn(ctx, s.chatID, extra, "", false, components)
		} else {
			id, err = extraSendFn(ctx, s.chatID, extra, "")
		}
		if err != nil {
			return err
		}
		lastID = id
	}
	if s.ch != nil && len(components) == 0 {
		s.ch.attachCommandButtons(ctx, s.chatID, lastID, finalText)
	}
	return nil
}

func (s *discordStreamer) Cancel(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.finalized || s.msgID == "" {
		return
	}
	if s.deleteFn != nil {
		_ = s.deleteFn(ctx, s.chatID, s.msgID)
	}
	if s.onClearedFn != nil {
		s.onClearedFn(s.chatID)
	}
	s.msgID = ""
}

func isInitialStreamChunkReady(trimmed string) bool {
	if utf8.RuneCountInString(trimmed) < discordStreamMinFirst || isDiscordControlPrefix(trimmed) {
		return false
	}
	if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
		firstLine := strings.TrimSpace(trimmed[:idx])
		if utf8.RuneCountInString(firstLine) >= discordStreamMinHeadlineLine {
			return true
		}
	}
	return utf8.RuneCountInString(trimmed) >= discordStreamMinFirstFallback
}

func isDiscordControlPrefix(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	return strings.HasPrefix("NO_REPLY", trimmed) ||
		strings.HasPrefix("HEARTBEAT_OK", trimmed) ||
		strings.HasPrefix(trimmed, "NO_REPLY") ||
		strings.HasPrefix(trimmed, "HEARTBEAT_OK")
}

func sanitizeDiscordStreamText(raw string, truncateForDraft bool) string {
	clean := limitDiscordLinkEmbeds(redactDiscordSecretEcho(raw), 1)
	if !truncateForDraft {
		return clean
	}
	runes := []rune(clean)
	if len(runes) <= discordStreamMaxRunes {
		return clean
	}
	return string(runes[:discordStreamMaxRunes-4]) + " ..."
}

func splitDiscordStreamChunks(text string, maxRunes int) []string {
	if maxRunes <= 0 {
		maxRunes = discordStreamMaxRunes
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return []string{text}
	}
	var out []string
	for len(runes) > 0 {
		if len(runes) <= maxRunes {
			out = append(out, string(runes))
			break
		}
		cut := maxRunes
		for i := maxRunes - 1; i >= maxRunes/2; i-- {
			if runes[i] == '\n' {
				cut = i + 1
				break
			}
		}
		chunk := strings.TrimRight(string(runes[:cut]), "\n")
		if chunk != "" {
			out = append(out, chunk)
		}
		runes = runes[cut:]
	}
	return out
}
