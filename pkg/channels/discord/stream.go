package discord

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/logger"
)

const (
	discordMinStreamThrottle = 700 * time.Millisecond
	discordStreamMaxRunes    = 1950
	discordStreamMinFirst    = 16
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

	return &discordStreamer{
		ch:               c,
		chatID:           chatID,
		throttleInterval: throttle,
		minGrowth:        streamCfg.MinGrowthChars,
		nowFn:            time.Now,
		sendFn:           c.sendChunk,
		editFn:           c.EditMessage,
		deleteFn:         c.DeleteMessage,
		dismissStatusFn:  c.dismissStatusMessage,
	}, nil
}

type discordStreamer struct {
	ch               *DiscordChannel
	chatID           string
	throttleInterval time.Duration
	minGrowth        int

	nowFn           func() time.Time
	sendFn          func(ctx context.Context, channelID, content, replyToID string) (string, error)
	editFn          func(ctx context.Context, chatID, messageID, content string) error
	deleteFn        func(ctx context.Context, chatID, messageID string) error
	dismissStatusFn func(ctx context.Context, chatID string) string

	mu        sync.Mutex
	msgID     string
	lastLen   int
	lastAt    time.Time
	failed    bool
	finalized bool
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
	if utf8.RuneCountInString(trimmed) < discordStreamMinFirst || isDiscordControlPrefix(trimmed) {
		return nil
	}

	now := time.Now()
	if s.nowFn != nil {
		now = s.nowFn()
	}
	if s.msgID != "" {
		growth := len(content) - s.lastLen
		if now.Sub(s.lastAt) < s.throttleInterval && growth < s.minGrowth {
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
	} else {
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

	s.lastLen = len(content)
	s.lastAt = now
	return nil
}

func (s *discordStreamer) Finalize(ctx context.Context, content string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.finalized = true
	finalText := sanitizeDiscordStreamText(strings.TrimSpace(content), false)
	if finalText == "" || finalText == "NO_REPLY" {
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

	if s.msgID != "" {
		if err := s.editFn(ctx, s.chatID, s.msgID, chunks[0]); err != nil {
			return err
		}
	} else {
		replyToID := ""
		if s.dismissStatusFn != nil {
			replyToID = s.dismissStatusFn(ctx, s.chatID)
		}
		id, err := s.sendFn(ctx, s.chatID, chunks[0], replyToID)
		if err != nil {
			return err
		}
		s.msgID = id
	}

	for _, extra := range chunks[1:] {
		if _, err := s.sendFn(ctx, s.chatID, extra, ""); err != nil {
			return err
		}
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
	s.msgID = ""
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
	clean := limitDiscordLinkEmbeds(stripDiscordUnicodeEmojis(redactDiscordSecretEcho(raw)), 1)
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
