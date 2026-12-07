package tools

import (
	"context"
	"fmt"
	"testing"
)

type benchDummyTool struct {
	name   string
	desc   string
	params map[string]any
}

func (b *benchDummyTool) Name() string               { return b.name }
func (b *benchDummyTool) Description() string        { return b.desc }
func (b *benchDummyTool) Parameters() map[string]any { return b.params }
func (b *benchDummyTool) Execute(_ context.Context, _ map[string]any) *ToolResult {
	return SilentResult("ok")
}

func newBenchRegistry84() (*ToolRegistry, *BM25SearchTool) {
	reg := NewToolRegistry()
	for i := 0; i < 12; i++ {
		reg.Register(&benchDummyTool{
			name: fmt.Sprintf("core_tool_%02d", i),
			desc: "Core built-in operational tool for harness control",
			params: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":  map[string]any{"type": "string", "description": "target path"},
					"limit": map[string]any{"type": "integer", "description": "max items"},
				},
			},
		})
	}
	prefixes := []string{"vps", "router", "wl", "yt", "memo", "np", "jira", "lark", "state", "sec", "discord", "gcal", "gmail"}
	for i := 0; i < 79; i++ {
		p := prefixes[i%len(prefixes)]
		reg.RegisterHidden(&benchDummyTool{
			name: fmt.Sprintf("mcp_fxz_%s_action_%02d", p, i),
			desc: fmt.Sprintf("[MCP:fxz] Execute %s operational query number %d against homeserver", p, i),
			params: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "search filter"},
					"limit": map[string]any{"type": "integer", "description": "page size"},
				},
				"additionalProperties": true,
			},
		})
	}
	bm25 := NewBM25SearchTool(reg, 25, 5)
	reg.Register(bm25)
	return reg, bm25
}

func BenchmarkToolRegistry_ToProviderDefs_CoreOnly(b *testing.B) {
	reg, _ := newBenchRegistry84()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		defs := reg.ToProviderDefs()
		if len(defs) == 0 {
			b.Fatal("empty defs")
		}
	}
}

func BenchmarkToolRegistry_ToProviderDefs_With15Promoted(b *testing.B) {
	reg, _ := newBenchRegistry84()
	reg.PromoteByPrefixes([]string{"vps", "router", "jira", "lark"}, 15, 25)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		defs := reg.ToProviderDefs()
		if len(defs) < 20 {
			b.Fatal("unexpected def count")
		}
	}
}

func BenchmarkBM25Search_Execute(b *testing.B) {
	_, bm25 := newBenchRegistry84()
	ctx := context.Background()
	args := map[string]any{"query": "vps system snapshot router quota jira"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res := bm25.Execute(ctx, args)
		if res.IsError {
			b.Fatalf("unexpected error: %s", res.ForLLM)
		}
	}
}

func BenchmarkBM25Search_PrePromote(b *testing.B) {
	_, bm25 := newBenchRegistry84()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		names := bm25.PrePromote("wavelink youtube playlist audio router quota", 5, 25)
		if len(names) == 0 {
			b.Fatal("no matches")
		}
	}
}
