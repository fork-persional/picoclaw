package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/logger"
)

const (
	defaultDisconnectBotName = "FXZ harness"
	maxInflightRecoveryAge   = 30 * time.Minute
)

// BotNameProvider exposes a channel's resolved bot/app/nickname for UI messages.
type BotNameProvider interface {
	BotDisplayName(chatID string) string
}

// InflightRecorder records active turn placeholders/status embeds for crash recovery.
type InflightRecorder interface {
	RecordInflight(channel, chatID, messageID string)
	ClearInflight(channel, chatID string)
}

// FormatDisconnectFallbackMessage builds the localized disconnect fallback shown when the server stops or crashes mid-turn.
func FormatDisconnectFallbackMessage(channel, botName string) string {
	name := strings.TrimSpace(botName)
	if name == "" {
		name = defaultDisconnectBotName
	}
	if strings.EqualFold(strings.TrimSpace(channel), "slack") {
		return fmt.Sprintf("⚠️ Mất kết nối với *%s*, vui lòng thử lại.", name)
	}
	return fmt.Sprintf("⚠️ Mất kết nối với **%s**, vui lòng thử lại.", name)
}

// InflightEntry persists an active chat turn waiting for a reply.
type InflightEntry struct {
	Channel       string    `json:"channel"`
	ChatID        string    `json:"chat_id"`
	PlaceholderID string    `json:"placeholder_id,omitempty"`
	BotName       string    `json:"bot_name,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

type inflightJournal struct {
	mu      sync.Mutex
	path    string
	entries map[string]InflightEntry
}

func newInflightJournal(path string) *inflightJournal {
	return &inflightJournal{
		path:    strings.TrimSpace(path),
		entries: make(map[string]InflightEntry),
	}
}

func inflightEntryKey(channel, chatID string) string {
	return strings.ToLower(strings.TrimSpace(channel)) + ":" + strings.TrimSpace(chatID)
}

func (j *inflightJournal) Set(e InflightEntry) {
	if j == nil || strings.TrimSpace(e.Channel) == "" || strings.TrimSpace(e.ChatID) == "" {
		return
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries[inflightEntryKey(e.Channel, e.ChatID)] = e
	j.writeLocked()
}

func (j *inflightJournal) Delete(channel, chatID string) {
	if j == nil {
		return
	}
	key := inflightEntryKey(channel, chatID)
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, ok := j.entries[key]; !ok {
		return
	}
	delete(j.entries, key)
	j.writeLocked()
}

func (j *inflightJournal) SnapshotAndClear() []InflightEntry {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.entries) == 0 {
		return nil
	}
	out := make([]InflightEntry, 0, len(j.entries))
	for _, e := range j.entries {
		out = append(out, e)
	}
	j.entries = make(map[string]InflightEntry)
	j.writeLocked()
	return out
}

func (j *inflightJournal) LoadRecoverable(maxAge time.Duration) []InflightEntry {
	if j == nil || j.path == "" {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()

	raw, err := os.ReadFile(j.path)
	if err != nil {
		return nil
	}
	var list []InflightEntry
	if err := json.Unmarshal(raw, &list); err != nil {
		_ = os.Remove(j.path)
		return nil
	}
	j.entries = make(map[string]InflightEntry)
	j.writeLocked()

	now := time.Now().UTC()
	out := make([]InflightEntry, 0, len(list))
	for _, e := range list {
		if strings.TrimSpace(e.Channel) == "" || strings.TrimSpace(e.ChatID) == "" {
			continue
		}
		if maxAge > 0 && !e.CreatedAt.IsZero() && now.Sub(e.CreatedAt) > maxAge {
			continue
		}
		out = append(out, e)
	}
	return out
}

func (j *inflightJournal) writeLocked() {
	if j.path == "" {
		return
	}
	if len(j.entries) == 0 {
		_ = os.Remove(j.path)
		return
	}
	list := make([]InflightEntry, 0, len(j.entries))
	for _, e := range j.entries {
		list = append(list, e)
	}
	data, err := json.Marshal(list)
	if err != nil {
		return
	}
	dir := filepath.Dir(j.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp := j.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, j.path)
}

func defaultInflightJournalPath(cfgPath string, fallbackDir string) string {
	if p := strings.TrimSpace(os.Getenv("FXZ_INFLIGHT_FILE")); p != "" {
		return p
	}
	if strings.TrimSpace(cfgPath) != "" {
		return cfgPath
	}
	if strings.TrimSpace(fallbackDir) != "" {
		return filepath.Join(fallbackDir, ".inflight-turns.json")
	}
	return ""
}

// BotDisplayName returns the resolved display name/nickname for channel/chatID.
func (m *Manager) BotDisplayName(channel, chatID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.botDisplayNameLocked(channel, chatID)
}

func (m *Manager) botDisplayNameLocked(channel, chatID string) string {
	ch, ok := m.channels[channel]
	if !ok || ch == nil {
		return defaultDisconnectBotName
	}
	if p, ok := ch.(BotNameProvider); ok {
		if name := strings.TrimSpace(p.BotDisplayName(chatID)); name != "" {
			return name
		}
	}
	return defaultDisconnectBotName
}

// RecordInflight persists an active placeholder/status message ID for crash recovery.
func (m *Manager) RecordInflight(channel, chatID, messageID string) {
	if m == nil || m.inflight == nil {
		return
	}
	m.inflight.Set(InflightEntry{
		Channel:       channel,
		ChatID:        chatID,
		PlaceholderID: messageID,
		BotName:       m.BotDisplayName(channel, chatID),
		CreatedAt:     time.Now().UTC(),
	})
}

// ClearInflight removes an active in-flight entry once the turn delivers or dismisses its placeholder.
func (m *Manager) ClearInflight(channel, chatID string) {
	if m == nil || m.inflight == nil {
		return
	}
	m.inflight.Delete(channel, chatID)
}

func (m *Manager) deliverDisconnectFallback(ctx context.Context, ch Channel, entry InflightEntry) {
	if ch == nil || !ch.IsRunning() {
		return
	}
	botName := strings.TrimSpace(entry.BotName)
	if botName == "" {
		if p, ok := ch.(BotNameProvider); ok {
			botName = strings.TrimSpace(p.BotDisplayName(entry.ChatID))
		}
	}
	msgText := FormatDisconnectFallbackMessage(entry.Channel, botName)

	if entry.PlaceholderID != "" {
		if editor, ok := ch.(MessageEditor); ok {
			if err := editor.EditMessage(ctx, entry.ChatID, entry.PlaceholderID, msgText); err == nil {
				return
			}
		}
	}
	_, _ = ch.Send(ctx, bus.OutboundMessage{
		Context: bus.NewOutboundContext(entry.Channel, entry.ChatID, ""),
		Content: msgText,
	})
}

// FlushInflightDisconnects updates all currently active placeholders with a friendly disconnect message before StopAll closes channels.
func (m *Manager) FlushInflightDisconnects() {
	if m == nil {
		return
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	m.flushInflightDisconnectsLocked()
}

func (m *Manager) flushInflightDisconnectsLocked() {
	if m == nil {
		return
	}
	byKey := make(map[string]InflightEntry)

	if m.inflight != nil {
		for _, e := range m.inflight.SnapshotAndClear() {
			byKey[inflightEntryKey(e.Channel, e.ChatID)] = e
		}
	}

	m.placeholders.Range(func(k, v any) bool {
		m.placeholders.Delete(k)
		ks, _ := k.(string)
		pe, _ := v.(placeholderEntry)
		channelName, chatID, ok := strings.Cut(ks, ":")
		if !ok || channelName == "" || chatID == "" {
			return true
		}
		key := inflightEntryKey(channelName, chatID)
		entry, exists := byKey[key]
		if !exists {
			entry = InflightEntry{
				Channel:       channelName,
				ChatID:        chatID,
				PlaceholderID: pe.id,
				BotName:       m.botDisplayNameLocked(channelName, chatID),
			}
		} else if entry.PlaceholderID == "" {
			entry.PlaceholderID = pe.id
		}
		byKey[key] = entry
		return true
	})

	m.typingStops.Range(func(k, v any) bool {
		m.typingStops.Delete(k)
		if te, ok := v.(typingEntry); ok && te.stop != nil {
			te.stop()
		}
		return true
	})

	if len(byKey) == 0 {
		return
	}

	flushCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	for _, entry := range byKey {
		ch := m.channels[entry.Channel]
		m.deliverDisconnectFallback(flushCtx, ch, entry)
	}
}

// RecoverCrashedInflightTurns recovers leftover .inflight-turns.json entries after a hard crash/reboot.
func (m *Manager) RecoverCrashedInflightTurns(ctx context.Context) {
	if m == nil {
		return
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	m.recoverCrashedInflightTurnsLocked(ctx)
}

func (m *Manager) recoverCrashedInflightTurnsLocked(ctx context.Context) {
	if m == nil || m.inflight == nil {
		return
	}
	entries := m.inflight.LoadRecoverable(maxInflightRecoveryAge)
	if len(entries) == 0 {
		return
	}

	recCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	for _, entry := range entries {
		ch := m.channels[entry.Channel]
		if ch == nil || !ch.IsRunning() {
			continue
		}
		logger.WarnCF("channels", "Recovering interrupted turn after unexpected shutdown", map[string]any{
			"channel": entry.Channel,
			"chat_id": entry.ChatID,
		})
		m.deliverDisconnectFallback(recCtx, ch, entry)
	}
}
