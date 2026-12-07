package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type funcTestTool struct {
	name   string
	desc   string
	params map[string]any
	fn     func(ctx context.Context, args map[string]any) *ToolResult
}

func (f *funcTestTool) Name() string               { return f.name }
func (f *funcTestTool) Description() string        { return f.desc }
func (f *funcTestTool) Parameters() map[string]any { return f.params }
func (f *funcTestTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	return f.fn(ctx, args)
}

func TestBatchTool_ParallelReadOnlyAndDependentChaining(t *testing.T) {
	reg := NewToolRegistry()
	var active atomic.Int32
	var maxConcurrent atomic.Int32

	makeSlowRead := func(name, payload string) *funcTestTool {
		return &funcTestTool{
			name:   name,
			desc:   "read-only tool",
			params: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": true},
			fn: func(ctx context.Context, args map[string]any) *ToolResult {
				cur := active.Add(1)
				for {
					prev := maxConcurrent.Load()
					if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
						break
					}
				}
				time.Sleep(35 * time.Millisecond)
				active.Add(-1)
				return SilentResult(payload)
			},
		}
	}

	reg.Register(makeSlowRead("sys_get_vitals", `{"host":"homeserver","ram_mb":3500,"extra":"dropme"}`))
	reg.Register(makeSlowRead("router_get_quota", `{"accounts":[{"id":"acc-42","remaining":90}]}`))
	reg.Register(&funcTestTool{
		name: "memo_get_note",
		desc: "fetch note by id",
		params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"note_id": map[string]any{"type": "string"},
			},
			"required": []string{"note_id"},
		},
		fn: func(ctx context.Context, args map[string]any) *ToolResult {
			return SilentResult(fmt.Sprintf(`{"a_loaded":"%v","z_body":"%s"}`, args["note_id"], strings.Repeat("x", 200)))
		},
	})

	batch := NewBatchTool(reg, nil)
	start := time.Now()
	res := batch.Execute(context.Background(), map[string]any{
		"operations": []any{
			map[string]any{"id": "v", "tool": "sys_get_vitals", "fields": []any{"host", "ram_mb"}},
			map[string]any{"id": "q", "tool": "router_get_quota"},
			map[string]any{
				"id":         "n",
				"tool":       "memo_get_note",
				"depends_on": []any{"q"},
				"args":       map[string]any{"note_id": "{{q.accounts[0].id}}"},
				"max_chars":  80,
			},
		},
	})
	elapsed := time.Since(start)
	if res.IsError {
		t.Fatalf("batch failed: %s", res.ForLLM)
	}
	if maxConcurrent.Load() < 2 {
		t.Fatalf("expected parallel execution of independent read-only tools, maxConcurrent=%d", maxConcurrent.Load())
	}
	if elapsed > 120*time.Millisecond {
		t.Logf("elapsed=%v (slow CI acceptable, maxConcurrent=%d)", elapsed, maxConcurrent.Load())
	}

	var parsed struct {
		Total     int                `json:"total"`
		Succeeded int                `json:"succeeded"`
		Failed    int                `json:"failed"`
		Results   []batchStepOutcome `json:"results"`
	}
	if err := json.Unmarshal([]byte(res.ForLLM), &parsed); err != nil {
		t.Fatalf("unmarshal batch output: %v", err)
	}
	if parsed.Total != 3 || parsed.Succeeded != 3 || parsed.Failed != 0 {
		t.Fatalf("unexpected summary: %+v", parsed)
	}
	// Check field projection dropped "extra".
	vOut, _ := parsed.Results[0].Output.(map[string]any)
	if vOut["host"] != "homeserver" || vOut["extra"] != nil {
		t.Fatalf("field projection failed: %+v", vOut)
	}
	// Check dependent template substitution + explicit truncation metadata.
	nStep := parsed.Results[2]
	if !nStep.Truncated || nStep.OriginalChars <= 80 {
		t.Fatalf("expected truncation metadata on step n, got %+v", nStep)
	}
	if !strings.Contains(fmt.Sprintf("%v", nStep.Output), "acc-42") {
		t.Fatalf("expected template substitution acc-42 in step n output, got %+v", nStep.Output)
	}
}

func TestBatchTool_SecurityBoundaries(t *testing.T) {
	reg := NewToolRegistry()
	reg.Register(&funcTestTool{
		name:   "vps_exec",
		desc:   "exec",
		params: map[string]any{"type": "object", "properties": map[string]any{"cmd": map[string]any{"type": "string"}}},
		fn: func(ctx context.Context, args map[string]any) *ToolResult {
			return SilentResult("should_never_run")
		},
	})
	reg.RegisterHidden(&funcTestTool{
		name:   "hidden_secret_tool",
		desc:   "hidden",
		params: map[string]any{"type": "object", "properties": map[string]any{}},
		fn: func(ctx context.Context, args map[string]any) *ToolResult {
			return SilentResult("should_never_run")
		},
	})

	batch := NewBatchTool(reg, func(ctx context.Context, toolName string) error {
		if toolName == "vps_exec" {
			return errors.New("blocked by cron Zero-Trust policy")
		}
		return nil
	})

	// 1. Recursive tool_batch blocked.
	if res := batch.Execute(context.Background(), map[string]any{
		"operations": []any{map[string]any{"id": "r", "tool": BatchToolName}},
	}); !res.IsError || !strings.Contains(res.ForLLM, "recursive") {
		t.Fatalf("expected recursive call error, got %+v", res)
	}

	// 2. Cycle blocked.
	if res := batch.Execute(context.Background(), map[string]any{
		"operations": []any{
			map[string]any{"id": "a", "tool": "vps_exec", "depends_on": []any{"b"}},
			map[string]any{"id": "b", "tool": "vps_exec", "depends_on": []any{"a"}},
		},
	}); !res.IsError || !strings.Contains(res.ForLLM, "cycle") {
		t.Fatalf("expected cycle error, got %+v", res)
	}

	// 3. Exceeding MaxBatchOperations blocked.
	tooMany := make([]any, MaxBatchOperations+1)
	for i := range tooMany {
		tooMany[i] = map[string]any{"id": fmt.Sprintf("s%d", i), "tool": "vps_exec"}
	}
	if res := batch.Execute(context.Background(), map[string]any{"operations": tooMany}); !res.IsError {
		t.Fatalf("expected max operations cap error, got %+v", res)
	}

	// 4. Policy checker denial & hidden-unpromoted tool denial both enforced without bypass.
	res := batch.Execute(context.Background(), map[string]any{
		"operations": []any{
			map[string]any{"id": "p", "tool": "vps_exec", "args": map[string]any{"cmd": "id"}},
			map[string]any{"id": "h", "tool": "hidden_secret_tool"},
		},
	})
	if res.IsError {
		t.Fatalf("unexpected outer error: %s", res.ForLLM)
	}
	if strings.Contains(res.ForLLM, "should_never_run") {
		t.Fatalf("security bypass detected: %s", res.ForLLM)
	}
	if !strings.Contains(res.ForLLM, "blocked by cron Zero-Trust policy") || !strings.Contains(res.ForLLM, "not found") {
		t.Fatalf("expected both policy and hidden-tool denials, got %s", res.ForLLM)
	}
}

func TestRedactSensitiveArgs(t *testing.T) {
	in := map[string]any{
		"pin":       "123456",
		"otp_code":  "654321",
		"api_key":   "sk-secret-value",
		"safe_path": "/opt/harness-agent/VERSION",
		"nested": map[string]any{
			"new_pin": "999999",
			"target":  "picoclaw",
		},
	}
	redacted := RedactSensitiveArgs(in)
	if redacted["pin"] != RedactedValue || redacted["otp_code"] != RedactedValue || redacted["api_key"] != RedactedValue {
		t.Fatalf("expected sensitive keys redacted: %+v", redacted)
	}
	if redacted["safe_path"] != "/opt/harness-agent/VERSION" {
		t.Fatalf("safe_path should not be redacted: %+v", redacted)
	}
	nested := redacted["nested"].(map[string]any)
	if nested["new_pin"] != RedactedValue || nested["target"] != "picoclaw" {
		t.Fatalf("nested redaction failed: %+v", nested)
	}
	// Original map must not be mutated.
	if in["pin"] != "123456" {
		t.Fatalf("original args map was mutated")
	}
}

func TestBM25SearchTool_ConcurrentRaceFree(t *testing.T) {
	reg, bm25 := newBenchRegistry84()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				_ = bm25.PrePromote("vps router jira", 3, 10)
				_ = reg.ToProviderDefs()
			}
		}(i)
	}
	wg.Wait()
}
