package agent

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/tools"
)

func buildToolExecContext(turnCtx context.Context, ts *turnState) context.Context {
	execCtx := tools.WithToolInboundContext(
		turnCtx,
		ts.channel,
		ts.chatID,
		ts.opts.Dispatch.MessageID(),
		ts.opts.Dispatch.ReplyToMessageID(),
	)
	return tools.WithToolSessionContext(
		execCtx,
		ts.agent.ID,
		ts.sessionKey,
		ts.opts.Dispatch.SessionScope,
	)
}

func isParallelSafeReadOnlyTool(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}

	// Reject any mutating, state-changing, or security-sensitive tool name first.
	mutating := []string{
		"write", "edit", "append", "delete", "remove", "create", "update", "set",
		"import", "sync", "exec", "restart", "stop", "start", "send", "pin", "otp",
		"oauth", "reset", "change", "forget", "learn", "manage", "invite", "kill",
		"spawn", "cron", "install", "prune", "drop", "run_", "_run",
		"archive", "move", "restore", "rename", "merge", "bulk",
	}
	for _, kw := range mutating {
		if strings.Contains(lower, kw) {
			return false
		}
	}

	switch lower {
	case "read_file", "list_dir", tools.BM25SearchToolName, tools.RegexSearchToolName:
		return true
	}

	readOnlyIndicators := []string{
		"_get_", "_list_", "_search_", "_read_", "_stats", "_vitals", "_snapshot",
		"_status", "_check_", "_inspect", "_describe", "_overview", "_logs",
		"_history", "_endpoints", "_feed", "_dashboard", "web_search", "web_fetch", "rss_",
		"wl_list", "wl_get", "yt_list", "router_list", "router_get", "state_get",
		"state_list", "state_search", "discord_list", "git_get", "jira_search",
		"jira_get", "lark_get", "lark_list", "vps_system_snapshot", "vps_file_read",
		"memo_list", "memo_search", "memo_get", "gcal_list", "gmail_search",
		"gmail_read", "gh_list", "gh_read", "gh_workflow_runs", "np_overview",
		"np_service_logs", "np_metrics", "np_audit", "sec_status", "sys_get_",
	}
	for _, ind := range readOnlyIndicators {
		if strings.Contains(lower, ind) {
			return true
		}
	}
	return false
}

func (p *Pipeline) executeReadOnlyToolsParallel(
	turnCtx context.Context,
	ts *turnState,
	toolCalls []providers.ToolCall,
	maxConcurrency int,
) ([]*tools.ToolResult, []time.Duration) {
	if maxConcurrency <= 0 {
		maxConcurrency = 4
	}
	results := make([]*tools.ToolResult, len(toolCalls))
	durations := make([]time.Duration, len(toolCalls))
	sem := make(chan struct{}, maxConcurrency)
	var wg sync.WaitGroup

	for i, tc := range toolCalls {
		wg.Add(1)
		go func(idx int, call providers.ToolCall) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-turnCtx.Done():
				results[idx] = tools.ErrorResult(turnCtx.Err().Error())
				return
			}
			defer func() { <-sem }()

			start := time.Now()
			execCtx := buildToolExecContext(turnCtx, ts)
			args := cloneStringAnyMap(call.Arguments)
			res := ts.agent.Tools.ExecuteWithContext(
				execCtx,
				call.Name,
				args,
				ts.channel,
				ts.chatID,
				nil,
			)
			durations[idx] = time.Since(start)
			results[idx] = res
		}(i, tc)
	}
	wg.Wait()
	return results, durations
}
