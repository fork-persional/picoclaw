// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"context"
	"os"
	"strings"

	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/tools"
)

// SetupTurn extracts the one-time initialization phase, returning a
// turnExecution populated with history, messages, and candidate selection.
// It replaces lines 56-145 of the original runTurn.
func (p *Pipeline) SetupTurn(ctx context.Context, ts *turnState) (*turnExecution, error) {
	cfg := p.Cfg
	maxMediaSize := cfg.Agents.Defaults.GetMaxMediaSize()

	var history []providers.Message
	var summary string
	if !ts.opts.NoHistory {
		if resp, err := p.ContextManager.Assemble(ctx, &AssembleRequest{
			SessionKey: ts.sessionKey,
			Budget:     ts.agent.ContextWindow,
			MaxTokens:  ts.agent.MaxTokens,
		}); err == nil && resp != nil {
			history = resp.History
			summary = resp.Summary
		}
	}
	ts.captureRestorePoint(history, summary)

	ts.activeSkills = inferSlashReportSkills(ts.userMessage, ts.activeSkills)
	contextualSkills := ts.activeSkills
	if ts.agent.ContextBuilder != nil {
		contextualSkills = ts.agent.ContextBuilder.ResolveActiveSkillsForContext(ts.activeSkills)
	}
	ts.recordSkillContextSnapshot(skillContextTriggerInitialBuild, contextualSkills)
	initialPromptReq := promptBuildRequestForTurn(ts, history, summary, ts.userMessage, ts.media, cfg)
	initialPromptReq.ActiveSkills = append([]string(nil), contextualSkills...)
	messages := ts.agent.ContextBuilder.BuildMessagesFromPrompt(initialPromptReq)
	currentTurnStart := len(messages)
	if strings.TrimSpace(ts.userMessage) != "" || len(ts.media) > 0 {
		currentTurnStart = len(messages) - 1
	}

	messages = resolveMediaRefs(messages, p.MediaStore, maxMediaSize, currentTurnStart)

	prePromoteTurnTools(ts)

	if !ts.opts.NoHistory {
		toolDefs := filterToolsByTurnProfile(ts.agent.Tools.ToProviderDefs(), ts.profile)
		if isOverContextBudget(ts.agent.ContextWindow, messages, toolDefs, ts.agent.MaxTokens) {
			logger.WarnCF("agent", "Proactive compression: context budget exceeded before LLM call",
				map[string]any{"session_key": ts.sessionKey})
			if err := p.ContextManager.Compact(ctx, &CompactRequest{
				SessionKey: ts.sessionKey,
				Reason:     ContextCompressReasonProactive,
				Budget:     ts.agent.ContextWindow,
			}); err != nil {
				logger.WarnCF("agent", "Proactive compact failed", map[string]any{
					"session_key": ts.sessionKey,
					"error":       err.Error(),
				})
			}
			ts.refreshRestorePointFromSession(ts.agent)
			if resp, err := p.ContextManager.Assemble(ctx, &AssembleRequest{
				SessionKey: ts.sessionKey,
				Budget:     ts.agent.ContextWindow,
				MaxTokens:  ts.agent.MaxTokens,
			}); err == nil && resp != nil {
				history = resp.History
				summary = resp.Summary
			}
			originalHistoryCount := len(history)
			var fit bool
			history, messages, fit = trimHistoryToFitContextWindow(
				history,
				func(trimmedHistory []providers.Message) []providers.Message {
					rebuildPromptReq := promptBuildRequestForTurn(
						ts,
						trimmedHistory,
						summary,
						ts.userMessage,
						ts.media,
						cfg,
					)
					rebuildPromptReq.ActiveSkills = append([]string(nil), contextualSkills...)
					rebuilt := ts.agent.ContextBuilder.BuildMessagesFromPrompt(rebuildPromptReq)
					rebuiltCurrentTurnStart := len(rebuilt)
					if strings.TrimSpace(ts.userMessage) != "" || len(ts.media) > 0 {
						rebuiltCurrentTurnStart = len(rebuilt) - 1
					}
					return resolveMediaRefs(rebuilt, p.MediaStore, maxMediaSize, rebuiltCurrentTurnStart)
				},
				ts.agent.ContextWindow,
				toolDefs,
				ts.agent.MaxTokens,
			)
			if dropped := originalHistoryCount - len(history); dropped > 0 {
				logger.WarnCF("agent", "Trimmed rebuilt history after proactive compaction", map[string]any{
					"session_key":     ts.sessionKey,
					"dropped_msgs":    dropped,
					"remaining_msgs":  len(history),
					"context_window":  ts.agent.ContextWindow,
					"max_tokens":      ts.agent.MaxTokens,
					"still_overlimit": !fit,
				})
			} else if !fit {
				logger.WarnCF("agent", "Context still exceeds budget "+
					"after proactive compaction rebuild", map[string]any{
					"session_key":    ts.sessionKey,
					"history_msgs":   len(history),
					"context_window": ts.agent.ContextWindow,
					"max_tokens":     ts.agent.MaxTokens,
				})
			}
		}
	}

	if !ts.opts.NoHistory && (strings.TrimSpace(ts.userMessage) != "" || len(ts.media) > 0) {
		rootMsg := userPromptMessage(ts.userMessage, ts.media)
		if len(rootMsg.Media) > 0 {
			ts.agent.Sessions.AddFullMessage(ts.sessionKey, rootMsg)
		} else {
			ts.agent.Sessions.AddMessage(ts.sessionKey, rootMsg.Role, rootMsg.Content)
		}
		ts.recordPersistedMessage(rootMsg)
		ts.ingestMessage(ctx, p.al, rootMsg)
	}

	activeCandidates, activeModel, usedLight := p.al.selectCandidates(ts.agent, ts.userMessage, messages)
	activeProvider := ts.agent.Provider
	if usedLight && ts.agent.LightProvider != nil {
		activeProvider = ts.agent.LightProvider
	}
	activeModelName := strings.TrimSpace(ts.agent.Model)
	if usedLight {
		activeModelName = strings.TrimSpace(sideQuestionModelName(ts.agent, true))
	}
	activeModelName = resolvedCandidateModelName(activeCandidates, activeModelName)

	exec := newTurnExecution(
		ts.agent,
		ts.opts,
		history,
		summary,
		messages,
	)
	exec.currentTurnStart = currentTurnStart
	exec.activeCandidates = activeCandidates
	exec.activeModel = activeModel
	exec.activeModelConfig = resolveActiveModelConfig(
		p.Cfg,
		ts.agent.Workspace,
		activeCandidates,
		activeModel,
		p.Cfg.Agents.Defaults.Provider,
	)
	exec.llmModelName = activeModelName
	exec.activeProvider = activeProvider
	exec.usedLight = usedLight

	return exec, nil
}

func inferSlashReportSkills(userMessage string, existing []string) []string {
	trimmed := strings.ToLower(strings.TrimSpace(userMessage))
	if trimmed == "" {
		return existing
	}
	slashReportPrefixes := []string{
		"/check-server", "/weather", "/daily-report", "/morning", "/evening",
		"/quota", "/jira", "/lark", "/pr-review", "/memory", "/reflect",
		"/yt-list", "/wl-stats",
	}
	matched := false
	for _, p := range slashReportPrefixes {
		if trimmed == p || strings.HasPrefix(trimmed, p+" ") {
			matched = true
			break
		}
	}
	if !matched {
		return existing
	}
	for _, s := range existing {
		if strings.EqualFold(strings.TrimSpace(s), "fxz-reports") {
			return existing
		}
	}
	out := make([]string, 0, len(existing)+1)
	out = append(out, existing...)
	out = append(out, "fxz-reports")
	return out
}

func prePromoteTurnTools(ts *turnState) {
	if ts == nil || ts.agent == nil || ts.agent.Tools == nil ||
		isSilentBackgroundTurn(ts) ||
		strings.EqualFold(strings.TrimSpace(ts.sessionKey), "heartbeat") {
		return
	}
	rawTool, ok := ts.agent.Tools.Get(tools.BM25SearchToolName)
	if !ok {
		return
	}
	bm25, ok := rawTool.(*tools.BM25SearchTool)
	if !ok || bm25 == nil {
		return
	}
	query := buildPrePromoteQuery(ts.chatID, ts.userMessage)
	if query == "" {
		return
	}
	bm25.PrePromote(query, 5, 0)
}

func buildPrePromoteQuery(chatID, userMessage string) string {
	lower := strings.ToLower(strings.TrimSpace(userMessage))
	var hints []string
	if lower != "" {
		hints = append(hints, userMessage)
	}
	wlChan := strings.TrimSpace(os.Getenv("DISCORD_WAVELINK_CHANNEL_ID"))
	if (wlChan != "" && strings.TrimSpace(chatID) == wlChan) ||
		containsAnySubstr(lower, "wavelink", "youtube", "playlist", "audio", "nhạc", "podcast", "/yt-list", "/wl-stats") {
		hints = append(hints, "wavelink youtube playlist audio wl_list yt_sync")
	}
	if containsAnySubstr(lower, "nhớ", "quy tắc", "memory", "facts", "lưu", "quên", "sở thích", "/memory", "/reflect") {
		hints = append(hints, "state memory facts pref")
	}
	if containsAnySubstr(lower, "vps", "server", "docker", "systemd", "service", "ram", "cpu", "disk", "log", "pin", "otp", "restart", "stop", "start", "/check-server") {
		hints = append(hints, "vps system snapshot service pin otp")
	}
	if containsAnySubstr(lower, "9router", "quota", "provider", "oauth", "model", "combo", "/quota") {
		hints = append(hints, "router provider quota oauth")
	}
	if containsAnySubstr(lower, "jira", "sprint", "ticket", "issue", "/jira") {
		hints = append(hints, "jira")
	}
	if containsAnySubstr(lower, "lark", "wiki", "bitable", "bảng", "/lark") {
		hints = append(hints, "lark")
	}
	if containsAnySubstr(lower, "memostack", "flashcard", "từ vựng") {
		hints = append(hints, "memostack")
	}
	if containsAnySubstr(lower, "gmail", "email", "mail", "calendar", "lịch") {
		hints = append(hints, "gmail calendar")
	}
	return strings.TrimSpace(strings.Join(hints, " "))
}

func containsAnySubstr(s string, subs ...string) bool {
	if s == "" {
		return false
	}
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
