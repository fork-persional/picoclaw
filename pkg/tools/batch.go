package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	BatchToolName          = "tool_batch"
	MaxBatchOperations     = 8
	MaxBatchConcurrency    = 4
	DefaultBatchStepLimit  = 30 * time.Second
	DefaultBatchTotalLimit = 60 * time.Second
	DefaultBatchMaxChars   = 4000
	HardMaxBatchMaxChars   = 16000
)

var batchRefPattern = regexp.MustCompile(`\{\{([a-zA-Z0-9_-]+)\.([a-zA-Z0-9_.\[\]-]+)\}\}`)

// BatchPolicyChecker validates whether a specific inner tool is permitted under the active
// turn profile and Zero-Trust background/cron policies. Returning a non-nil error blocks execution.
type BatchPolicyChecker func(ctx context.Context, toolName string) error

// BatchTool executes up to MaxBatchOperations registered tools in a single LLM turn,
// running independent read-only steps in parallel and chaining dependent steps safely
// without arbitrary code execution.
type BatchTool struct {
	registry      *ToolRegistry
	policyChecker BatchPolicyChecker
}

// NewBatchTool constructs a bounded declarative multi-operation orchestrator backed by registry.
func NewBatchTool(registry *ToolRegistry, checker BatchPolicyChecker) *BatchTool {
	return &BatchTool{
		registry:      registry,
		policyChecker: checker,
	}
}

func (b *BatchTool) Name() string {
	return BatchToolName
}

func (b *BatchTool) Description() string {
	return "Execute 1-8 registered tool operations in one turn with parallel read-only fan-out, optional depends_on chaining via {{step_id.field}}, and compact field projection. Enforces all tool permissions and Zero-Trust PIN guards."
}

func (b *BatchTool) PromptMetadata() PromptMetadata {
	return PromptMetadata{
		Layer:  ToolPromptLayerCapability,
		Slot:   ToolPromptSlotTooling,
		Source: ToolPromptSourceRegistry,
	}
}

func (b *BatchTool) Parameters() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": true,
		"required":             []string{"operations"},
		"properties": map[string]any{
			"operations": map[string]any{
				"type":        "array",
				"description": "1-8 tool operations to run. Independent read-only ops run in parallel; ops with depends_on run after dependencies.",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": true,
					"required":             []string{"id", "tool"},
					"properties": map[string]any{
						"id":         map[string]any{"type": "string", "description": "Unique step ID (e.g. 'vitals', 'quota')"},
						"tool":       map[string]any{"type": "string", "description": "Exact registered/unlocked tool name"},
						"args":       map[string]any{"type": "object", "description": "Tool arguments; string values may reference {{prev_id.field.path}}"},
						"depends_on": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"fields":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional JSON field allowlist to project compact output"},
						"max_chars":  map[string]any{"type": "integer", "description": "Optional per-step output cap (default 4000, max 16000)"},
					},
				},
			},
			"fail_fast": map[string]any{
				"type":        "boolean",
				"description": "Stop subsequent waves if any step fails (default false).",
			},
		},
	}
}

type batchOperation struct {
	ID        string         `json:"id"`
	Tool      string         `json:"tool"`
	Args      map[string]any `json:"args,omitempty"`
	DependsOn []string       `json:"depends_on,omitempty"`
	Fields    []string       `json:"fields,omitempty"`
	MaxChars  int            `json:"max_chars,omitempty"`
}

type batchStepOutcome struct {
	ID            string `json:"id"`
	Tool          string `json:"tool"`
	OK            bool   `json:"ok"`
	DurationMS    int64  `json:"duration_ms"`
	Output        any    `json:"output,omitempty"`
	Error         string `json:"error,omitempty"`
	Truncated     bool   `json:"truncated,omitempty"`
	OriginalChars int    `json:"original_chars,omitempty"`
}

func (b *BatchTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	if b == nil || b.registry == nil {
		return ErrorResult("tool_batch registry is not initialized")
	}

	rawJSON, err := json.Marshal(args)
	if err != nil {
		return ErrorResult("failed to parse tool_batch arguments: " + err.Error())
	}
	var req struct {
		Operations []batchOperation `json:"operations"`
		FailFast   bool             `json:"fail_fast"`
	}
	if err := json.Unmarshal(rawJSON, &req); err != nil {
		return ErrorResult("invalid tool_batch arguments: " + err.Error())
	}
	if len(req.Operations) == 0 {
		return ErrorResult("tool_batch requires at least 1 operation")
	}
	if len(req.Operations) > MaxBatchOperations {
		return ErrorResult(fmt.Sprintf("tool_batch supports at most %d operations per call (got %d)", MaxBatchOperations, len(req.Operations)))
	}

	waves, err := buildBatchWaves(req.Operations)
	if err != nil {
		return ErrorResult(err.Error())
	}

	batchCtx, cancel := context.WithTimeout(ctx, DefaultBatchTotalLimit)
	defer cancel()

	channel := ToolChannel(ctx)
	chatID := ToolChatID(ctx)

	outcomesByID := make(map[string]batchStepOutcome, len(req.Operations))
	parsedOutputs := make(map[string]any, len(req.Operations))
	orderedOutcomes := make([]batchStepOutcome, 0, len(req.Operations))
	var stateMu sync.Mutex

	aborted := false
	for _, wave := range waves {
		if batchCtx.Err() != nil {
			for _, op := range wave {
				out := batchStepOutcome{
					ID:    op.ID,
					Tool:  op.Tool,
					OK:    false,
					Error: "batch context cancelled or timed out",
				}
				outcomesByID[op.ID] = out
				orderedOutcomes = append(orderedOutcomes, out)
			}
			continue
		}

		// Separate wave into parallel-safe read-only ops and sequential ops.
		var parallelOps []batchOperation
		var sequentialOps []batchOperation
		for _, op := range wave {
			if isBatchReadOnlySafe(op.Tool) {
				parallelOps = append(parallelOps, op)
			} else {
				sequentialOps = append(sequentialOps, op)
			}
		}

		runOne := func(op batchOperation) batchStepOutcome {
			if aborted {
				return batchStepOutcome{
					ID:    op.ID,
					Tool:  op.Tool,
					OK:    false,
					Error: "skipped due to fail_fast after earlier error",
				}
			}

			stateMu.Lock()
			for _, dep := range op.DependsOn {
				if depOut, ok := outcomesByID[dep]; !ok || !depOut.OK {
					stateMu.Unlock()
					return batchStepOutcome{
						ID:    op.ID,
						Tool:  op.Tool,
						OK:    false,
						Error: fmt.Sprintf("skipped because dependency %q failed", dep),
					}
				}
			}
			resolvedArgs, resolveErr := resolveBatchTemplateArgs(op.Args, parsedOutputs)
			stateMu.Unlock()
			if resolveErr != nil {
				return batchStepOutcome{
					ID:    op.ID,
					Tool:  op.Tool,
					OK:    false,
					Error: resolveErr.Error(),
				}
			}

			if b.policyChecker != nil {
				if err := b.policyChecker(batchCtx, op.Tool); err != nil {
					return batchStepOutcome{
						ID:    op.ID,
						Tool:  op.Tool,
						OK:    false,
						Error: err.Error(),
					}
				}
			}

			stepCtx, stepCancel := context.WithTimeout(batchCtx, DefaultBatchStepLimit)
			start := time.Now()
			res := b.registry.ExecuteWithContext(stepCtx, op.Tool, resolvedArgs, channel, chatID, nil)
			dur := time.Since(start).Milliseconds()
			stepCancel()

			if res == nil {
				return batchStepOutcome{
					ID:         op.ID,
					Tool:       op.Tool,
					OK:         false,
					DurationMS: dur,
					Error:      "tool returned nil result",
				}
			}
			rawText := res.ContentForLLM()
			if res.IsError {
				return batchStepOutcome{
					ID:         op.ID,
					Tool:       op.Tool,
					OK:         false,
					DurationMS: dur,
					Error:      rawText,
				}
			}

			outVal, parsedVal, truncated, origChars := formatBatchOutput(rawText, op.Fields, op.MaxChars)
			stateMu.Lock()
			parsedOutputs[op.ID] = parsedVal
			stateMu.Unlock()

			return batchStepOutcome{
				ID:            op.ID,
				Tool:          op.Tool,
				OK:            true,
				DurationMS:    dur,
				Output:        outVal,
				Truncated:     truncated,
				OriginalChars: origChars,
			}
		}

		waveResults := make(map[string]batchStepOutcome, len(wave))
		if len(parallelOps) > 1 {
			sem := make(chan struct{}, MaxBatchConcurrency)
			var wg sync.WaitGroup
			var resMu sync.Mutex
			for _, op := range parallelOps {
				wg.Add(1)
				go func(o batchOperation) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					out := runOne(o)
					resMu.Lock()
					waveResults[o.ID] = out
					resMu.Unlock()
				}(op)
			}
			wg.Wait()
		} else {
			for _, op := range parallelOps {
				waveResults[op.ID] = runOne(op)
			}
		}

		for _, op := range parallelOps {
			if req.FailFast && !waveResults[op.ID].OK {
				aborted = true
				break
			}
		}

		for _, op := range sequentialOps {
			out := runOne(op)
			waveResults[op.ID] = out
			if !out.OK && req.FailFast {
				aborted = true
			}
		}

		// Preserve deterministic declaration order within each wave.
		for _, op := range wave {
			out := waveResults[op.ID]
			outcomesByID[op.ID] = out
			orderedOutcomes = append(orderedOutcomes, out)
			if !out.OK && req.FailFast {
				aborted = true
			}
		}
	}

	okCount := 0
	for _, o := range orderedOutcomes {
		if o.OK {
			okCount++
		}
	}
	payload := map[string]any{
		"total":     len(orderedOutcomes),
		"succeeded": okCount,
		"failed":    len(orderedOutcomes) - okCount,
		"results":   orderedOutcomes,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return ErrorResult("failed to marshal tool_batch results: " + err.Error())
	}
	return SilentResult(string(encoded))
}

func buildBatchWaves(ops []batchOperation) ([][]batchOperation, error) {
	byID := make(map[string]batchOperation, len(ops))
	for i, op := range ops {
		id := strings.TrimSpace(op.ID)
		tool := strings.TrimSpace(op.Tool)
		if id == "" {
			return nil, fmt.Errorf("operation[%d] missing required 'id'", i)
		}
		if tool == "" {
			return nil, fmt.Errorf("operation %q missing required 'tool'", id)
		}
		if strings.EqualFold(tool, BatchToolName) {
			return nil, fmt.Errorf("operation %q: recursive %s invocation is forbidden", id, BatchToolName)
		}
		if _, dup := byID[id]; dup {
			return nil, fmt.Errorf("duplicate operation id %q", id)
		}
		op.ID = id
		op.Tool = tool
		byID[id] = op
	}

	inDegree := make(map[string]int, len(ops))
	dependents := make(map[string][]string, len(ops))
	orderIdx := make(map[string]int, len(ops))
	for i, op := range ops {
		id := strings.TrimSpace(op.ID)
		orderIdx[id] = i
		seenDep := make(map[string]struct{}, len(op.DependsOn))
		for _, dep := range op.DependsOn {
			dep = strings.TrimSpace(dep)
			if dep == "" {
				continue
			}
			if dep == id {
				return nil, fmt.Errorf("operation %q cannot depend on itself", id)
			}
			if _, ok := byID[dep]; !ok {
				return nil, fmt.Errorf("operation %q depends on unknown id %q", id, dep)
			}
			if _, dup := seenDep[dep]; dup {
				continue
			}
			seenDep[dep] = struct{}{}
			inDegree[id]++
			dependents[dep] = append(dependents[dep], id)
		}
	}

	var waves [][]batchOperation
	scheduled := 0
	ready := make([]string, 0, len(ops))
	for _, op := range ops {
		id := strings.TrimSpace(op.ID)
		if inDegree[id] == 0 {
			ready = append(ready, id)
		}
	}

	for len(ready) > 0 {
		wave := make([]batchOperation, 0, len(ready))
		nextReady := make([]string, 0)
		for _, id := range ready {
			wave = append(wave, byID[id])
			scheduled++
			for _, child := range dependents[id] {
				inDegree[child]--
				if inDegree[child] == 0 {
					nextReady = append(nextReady, child)
				}
			}
		}
		waves = append(waves, wave)
		// Preserve declaration order for next wave.
		if len(nextReady) > 1 {
			for i := 0; i < len(nextReady)-1; i++ {
				for j := i + 1; j < len(nextReady); j++ {
					if orderIdx[nextReady[j]] < orderIdx[nextReady[i]] {
						nextReady[i], nextReady[j] = nextReady[j], nextReady[i]
					}
				}
			}
		}
		ready = nextReady
	}

	if scheduled != len(ops) {
		return nil, fmt.Errorf("tool_batch operations contain a dependency cycle")
	}
	return waves, nil
}

func isBatchReadOnlySafe(toolName string) bool {
	lower := strings.ToLower(strings.TrimSpace(toolName))
	if lower == "" {
		return false
	}
	mutating := []string{
		"write", "edit", "append", "delete", "remove", "create", "update", "set_",
		"import", "sync", "exec", "restart", "stop", "start", "send", "pin", "otp",
		"oauth", "reset", "change", "forget", "learn", "manage", "invite", "kill",
		"spawn", "cron", "install", "prune", "drop", "run_", "_run", "control", "comment",
		"reclassify", "watch", "unwatch", "lock", "archive", "move", "restore",
		"rename", "ban", "unban", "refund", "confirm", "cancel", "broadcast", "clear", "bulk",
	}
	for _, kw := range mutating {
		if strings.Contains(lower, kw) {
			return false
		}
	}
	switch lower {
	case "read_file", "list_dir", BM25SearchToolName, RegexSearchToolName:
		return true
	}
	readOnlyIndicators := []string{
		"_get_", "_list_", "_search_", "_read_", "_stats", "_vitals", "_snapshot",
		"_status", "_check_", "_inspect", "_describe", "_overview", "_logs",
		"_history", "_endpoints", "_feed", "_dashboard", "web_search", "web_fetch", "rss_",
		"wl_list", "wl_get", "yt_list", "router_list", "router_get", "state_get",
		"state_list", "state_search", "discord_list", "git_get", "git_local_",
		"jira_search", "jira_get", "lark_get", "lark_list", "vps_system_snapshot",
		"vps_file_read", "memo_list", "memo_search", "memo_get", "gcal_list",
		"gmail_search", "gmail_read", "gh_list", "gh_read", "gh_workflow_runs",
		"np_overview", "np_service_logs", "np_metrics", "np_audit", "sec_status",
		"sys_get_",
	}
	for _, ind := range readOnlyIndicators {
		if strings.Contains(lower, ind) {
			return true
		}
	}
	return false
}

func resolveBatchTemplateArgs(args map[string]any, outputs map[string]any) (map[string]any, error) {
	if len(args) == 0 {
		return map[string]any{}, nil
	}
	resolved, err := resolveBatchValue(args, outputs)
	if err != nil {
		return nil, err
	}
	m, ok := resolved.(map[string]any)
	if !ok {
		return map[string]any{}, nil
	}
	return m, nil
}

func resolveBatchValue(v any, outputs map[string]any) (any, error) {
	switch tv := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(tv))
		for k, item := range tv {
			rv, err := resolveBatchValue(item, outputs)
			if err != nil {
				return nil, err
			}
			out[k] = rv
		}
		return out, nil
	case []any:
		out := make([]any, len(tv))
		for i, item := range tv {
			rv, err := resolveBatchValue(item, outputs)
			if err != nil {
				return nil, err
			}
			out[i] = rv
		}
		return out, nil
	case string:
		if !strings.Contains(tv, "{{") {
			return tv, nil
		}
		// Exact single-expression substitution preserves native JSON types (numbers/bools/arrays).
		if matches := batchRefPattern.FindStringSubmatch(strings.TrimSpace(tv)); len(matches) == 3 &&
			strings.TrimSpace(tv) == matches[0] {
			return lookupBatchOutputPath(outputs, matches[1], matches[2])
		}
		var firstErr error
		replaced := batchRefPattern.ReplaceAllStringFunc(tv, func(match string) string {
			sub := batchRefPattern.FindStringSubmatch(match)
			if len(sub) != 3 {
				return match
			}
			val, err := lookupBatchOutputPath(outputs, sub[1], sub[2])
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return match
			}
			return fmt.Sprintf("%v", val)
		})
		if firstErr != nil {
			return nil, firstErr
		}
		return replaced, nil
	default:
		return v, nil
	}
}

func lookupBatchOutputPath(outputs map[string]any, stepID, path string) (any, error) {
	cur, ok := outputs[stepID]
	if !ok {
		return nil, fmt.Errorf("template references unavailable step %q", stepID)
	}
	segments := strings.Split(path, ".")
	for _, seg := range segments {
		if seg == "" {
			continue
		}
		// Support optional array index like "items[0]".
		key := seg
		idx := -1
		if lb := strings.IndexByte(seg, '['); lb >= 0 && strings.HasSuffix(seg, "]") {
			key = seg[:lb]
			parsedIdx, err := strconv.Atoi(seg[lb+1 : len(seg)-1])
			if err != nil || parsedIdx < 0 {
				return nil, fmt.Errorf("invalid index in path %q", path)
			}
			idx = parsedIdx
		}
		if key != "" {
			m, ok := cur.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("path %q: cannot traverse key %q on %T", path, key, cur)
			}
			val, exists := m[key]
			if !exists {
				return nil, fmt.Errorf("path %q: key %q not found in step %q output", path, key, stepID)
			}
			cur = val
		}
		if idx >= 0 {
			arr, ok := cur.([]any)
			if !ok || idx >= len(arr) {
				return nil, fmt.Errorf("path %q: index %d out of bounds in step %q output", path, idx, stepID)
			}
			cur = arr[idx]
		}
	}
	return cur, nil
}

func formatBatchOutput(rawText string, fields []string, maxChars int) (any, any, bool, int) {
	if maxChars <= 0 {
		maxChars = DefaultBatchMaxChars
	}
	if maxChars > HardMaxBatchMaxChars {
		maxChars = HardMaxBatchMaxChars
	}

	var parsed any
	trimmed := strings.TrimSpace(rawText)
	isJSON := false
	if (strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}")) ||
		(strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]")) {
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			isJSON = true
		}
	}
	if !isJSON {
		parsed = rawText
	}

	projected := parsed
	if isJSON && len(fields) > 0 {
		projected = projectJSONFields(parsed, fields)
	}

	if isJSON {
		b, err := json.Marshal(projected)
		if err == nil && len(b) <= maxChars {
			return projected, parsed, false, len(b)
		}
		orig := len([]rune(string(b)))
		if orig > maxChars {
			return truncateBatchRunes(string(b), maxChars) + "...[truncated]", parsed, true, orig
		}
	}

	rawRunes := []rune(rawText)
	if len(rawRunes) > maxChars {
		return string(rawRunes[:maxChars]) + "...[truncated]", parsed, true, len(rawRunes)
	}
	return projected, parsed, false, len(rawRunes)
}

func truncateBatchRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

func projectJSONFields(v any, fields []string) any {
	allowed := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			allowed[f] = struct{}{}
		}
	}
	switch tv := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(allowed))
		for k, val := range tv {
			if _, ok := allowed[k]; ok {
				out[k] = val
			}
		}
		return out
	case []any:
		out := make([]any, 0, len(tv))
		for _, item := range tv {
			if m, ok := item.(map[string]any); ok {
				sub := make(map[string]any, len(allowed))
				for k, val := range m {
					if _, keep := allowed[k]; keep {
						sub[k] = val
					}
				}
				out = append(out, sub)
			} else {
				out = append(out, item)
			}
		}
		return out
	default:
		return v
	}
}
