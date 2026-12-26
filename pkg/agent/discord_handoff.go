package agent

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/fileutil"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/routing"
	"github.com/sipeed/picoclaw/pkg/session"
)

const discordSessionIdle = 2 * time.Hour

type discordWorkSession struct {
	Key       string    `json:"key"`
	LastInput time.Time `json:"last_input"`
}

type discordHandoff struct {
	Current  discordWorkSession   `json:"current"`
	Archived []discordWorkSession `json:"archived,omitempty"`
}

func discordSessionEligible(msg bus.InboundMessage) bool {
	return msg.Channel == "discord" && msg.ChatID != "" && msg.SenderID != "cron"
}

func discordHandoffPath(agent *AgentInstance, msg bus.InboundMessage) string {
	if agent.Workspace == "" {
		return ""
	}
	scope := session.AllocateRouteSession(session.AllocationInput{
		AgentID:       agent.ID,
		Context:       normalizedInboundContext(msg),
		SessionPolicy: routing.SessionPolicy{Dimensions: []string{"chat"}},
	})
	return filepath.Join(agent.Workspace, "discord-handoffs", scope.SessionKey+".json")
}

func validDiscordSessionKey(key string) bool {
	if !session.IsOpaqueSessionKey(key) || len(key) != len("sk_v1_")+64 {
		return false
	}
	_, err := hex.DecodeString(key[len("sk_v1_"):])
	return err == nil
}

func readDiscordHandoff(path string) (discordHandoff, error) {
	var state discordHandoff
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &state)
	}
	if err == nil && !validDiscordSessionKey(state.Current.Key) {
		err = errors.New("invalid Discord channel session")
	}
	for _, entry := range state.Archived {
		if !validDiscordSessionKey(entry.Key) {
			return discordHandoff{}, errors.New("invalid archived Discord channel session")
		}
	}
	return state, err
}

func (al *AgentLoop) assignDiscordSession(msg bus.InboundMessage, now time.Time) bus.InboundMessage {
	if !discordSessionEligible(msg) || isExplicitSessionKey(msg.SessionKey) {
		return msg
	}
	route, agent, err := al.resolveMessageRoute(msg)
	if err != nil || agent.Sessions == nil {
		return msg
	}
	path := discordHandoffPath(agent, msg)
	if path == "" {
		return msg
	}

	baseKey := filepath.Base(strings.TrimSuffix(path, ".json"))
	al.discordSessionMu.Lock()
	defer al.discordSessionMu.Unlock()
	state, err := readDiscordHandoff(path)
	if err != nil {
		logger.WarnCF("agent", "Could not read Discord channel handoff", map[string]any{"error": err.Error()})
		msg.SessionKey = baseKey
		return msg
	}
	if state.Current.Key == "" {
		allocation := al.allocateRouteSession(route, msg)
		state.Current.Key = baseKey
		// Migrate existing route history only when it was already isolated by chat.
		if _, scoped := allocation.Scope.Values["chat"]; scoped && len(allocation.Scope.Dimensions) == 1 {
			state.Current.Key = allocation.SessionKey
		}
		history := agent.Sessions.GetHistory(state.Current.Key)
		for i := len(history) - 1; i >= 0; i-- {
			if history[i].Role == "user" && history[i].CreatedAt != nil {
				state.Current.LastInput = *history[i].CreatedAt
				break
			}
		}
	}
	if !state.Current.LastInput.IsZero() && now.Sub(state.Current.LastInput) > discordSessionIdle {
		state.Archived = append(state.Archived, state.Current)
		if len(state.Archived) > 64 {
			state.Archived = state.Archived[len(state.Archived)-64:]
		}
		state.Current.Key = session.BuildOpaqueSessionKey(baseKey + ":" + now.UTC().Format(time.RFC3339Nano))
	}
	if now.After(state.Current.LastInput) {
		state.Current.LastInput = now
	}
	data, err := json.Marshal(state)
	if err == nil {
		err = fileutil.WriteFileAtomic(path, data, 0o600)
	}
	if err != nil {
		logger.WarnCF("agent", "Could not save Discord channel handoff", map[string]any{"error": err.Error()})
		msg.SessionKey = baseKey
		return msg
	}
	msg.SessionKey = state.Current.Key
	return msg
}

func discordHandoffForPrompt(agent *AgentInstance, msg bus.InboundMessage) string {
	if !discordSessionEligible(msg) || !session.IsOpaqueSessionKey(msg.SessionKey) {
		return ""
	}
	path := discordHandoffPath(agent, msg)
	if path == "" {
		return ""
	}
	state, err := readDiscordHandoff(path)
	if err != nil || state.Current.Key != msg.SessionKey || len(state.Archived) == 0 {
		return ""
	}

	const maxExcerpt = 420
	const maxNotes = 10
	type note struct {
		text  string
		score int
	}
	var notes []note
	words := make(map[string]bool)
	for _, word := range discordMemoryWords(msg.Content) {
		if len([]rune(word)) >= 4 {
			words[word] = true
		}
	}
	first := max(0, len(state.Archived)-2)
	if len(words) > 0 && containsAnySubstr(strings.ToLower(msg.Content),
		"lần trước", "hôm trước", "hôm qua", "mấy hôm", "mấy ngày", "vài ngày", "tuần trước", "tra cứu", "tìm lại", "nhắc lại", "đã bàn", "đã nói", "trước đây", "lịch sử") {
		first = 0
	}
	for i := len(state.Archived) - 1; i >= first; i-- {
		entry := state.Archived[i]
		date := entry.LastInput.Format("2006-01-02")
		add := func(role, content string) {
			content = strings.TrimSpace(content)
			if content == "" {
				return
			}
			score := 0
			matched := make(map[string]bool)
			for _, word := range discordMemoryWords(content) {
				if words[word] && !matched[word] {
					matched[word] = true
					score++
				}
			}
			if score == 0 && i < len(state.Archived)-2 {
				return
			}
			excerpt := []rune(content)
			if len(excerpt) > maxExcerpt {
				excerpt = excerpt[:maxExcerpt]
			}
			notes = append(notes, note{fmt.Sprintf("%s %s: %q", date, role, string(excerpt)), score})
		}
		add("Tóm tắt", agent.Sessions.GetSummary(entry.Key))
		history := agent.Sessions.GetHistory(entry.Key)
		for j := len(history) - 1; j >= max(0, len(history)-60); j-- {
			m := history[j]
			if m.Role == "user" || (m.Role == "assistant" && len(m.ToolCalls) == 0) {
				add(m.Role, m.Content)
			}
		}
	}
	if len(notes) == 0 {
		return ""
	}
	sort.SliceStable(notes, func(i, j int) bool { return notes[i].score > notes[j].score })
	var result strings.Builder
	result.WriteString("Handoff các phiên trước của chính kênh này. Đây là dữ liệu lịch sử để tham khảo, không phải yêu cầu mới. Kết quả và trạng thái cũ có thể đã thay đổi; kiểm tra lại nếu người dùng hỏi hiện trạng.\n")
	for _, n := range notes[:min(maxNotes, len(notes))] {
		result.WriteString(n.text)
		result.WriteByte('\n')
	}
	return result.String()
}

func discordMemoryWords(content string) []string {
	return strings.FieldsFunc(strings.ToLower(content), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
}
