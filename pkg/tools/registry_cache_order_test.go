package tools

import (
	"context"
	"testing"
)

type cacheOrderDummyTool struct {
	name string
	desc string
}

func (d *cacheOrderDummyTool) Name() string        { return d.name }
func (d *cacheOrderDummyTool) Description() string { return d.desc }
func (d *cacheOrderDummyTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (d *cacheOrderDummyTool) Execute(_ context.Context, _ map[string]any) *ToolResult {
	return SilentResult("ok")
}

func TestToolRegistry_CacheStableAppendOnlyPromotion(t *testing.T) {
	r := NewToolRegistry()
	r.Register(&cacheOrderDummyTool{name: "core_z", desc: "core tool z"})
	r.Register(&cacheOrderDummyTool{name: "core_a", desc: "core tool a"})
	r.RegisterHidden(&cacheOrderDummyTool{name: "alpha_hidden", desc: "hidden alpha"})
	r.RegisterHidden(&cacheOrderDummyTool{name: "zeta_hidden", desc: "hidden zeta"})

	// Initially only sorted core tools appear.
	defs := r.ToProviderDefs()
	if len(defs) != 2 || defs[0].Function.Name != "core_a" || defs[1].Function.Name != "core_z" {
		t.Fatalf("unexpected initial defs: %#v", defs)
	}

	// Promote zeta_hidden first, then alpha_hidden: core tools stay at indices 0..1,
	// and hidden tools append in promotion order [zeta_hidden, alpha_hidden].
	r.PromoteTools([]string{"zeta_hidden"}, 5)
	r.PromoteTools([]string{"alpha_hidden"}, 5)
	defs = r.ToProviderDefs()
	want := []string{"core_a", "core_z", "zeta_hidden", "alpha_hidden"}
	if len(defs) != len(want) {
		t.Fatalf("len(defs) = %d, want %d", len(defs), len(want))
	}
	for i, w := range want {
		if defs[i].Function.Name != w {
			t.Fatalf("defs[%d] = %q, want %q", i, defs[i].Function.Name, w)
		}
	}

	// Re-promoting zeta_hidden while active refreshes TTL without reordering.
	r.PromoteTools([]string{"zeta_hidden"}, 10)
	defs = r.ToProviderDefs()
	for i, w := range want {
		if defs[i].Function.Name != w {
			t.Fatalf("after refresh defs[%d] = %q, want %q", i, defs[i].Function.Name, w)
		}
	}

	// Clone preserves PromotedSeq ordering.
	cloned := r.Clone()
	cDefs := cloned.ToProviderDefs()
	for i, w := range want {
		if cDefs[i].Function.Name != w {
			t.Fatalf("cloned defs[%d] = %q, want %q", i, cDefs[i].Function.Name, w)
		}
	}
}

func TestToolRegistry_PromoteByPrefixesDeterministic(t *testing.T) {
	r := NewToolRegistry()
	r.Register(&cacheOrderDummyTool{name: "read_file", desc: "core read"})
	r.RegisterHidden(&cacheOrderDummyTool{name: "mcp_jira_search", desc: "jira search"})
	r.RegisterHidden(&cacheOrderDummyTool{name: "mcp_lark_read", desc: "lark read"})
	r.RegisterHidden(&cacheOrderDummyTool{name: "mcp_wavelink_list", desc: "wavelink list"})

	promoted := r.PromoteByPrefixes([]string{"mcp_lark_", "mcp_jira_"}, 4, 25)
	if len(promoted) != 2 || promoted[0] != "mcp_jira_search" || promoted[1] != "mcp_lark_read" {
		t.Fatalf("unexpected promoted order: %v", promoted)
	}
	defs := r.ToProviderDefs()
	want := []string{"read_file", "mcp_jira_search", "mcp_lark_read"}
	if len(defs) != len(want) {
		t.Fatalf("len(defs) = %d, want %d", len(defs), len(want))
	}
	for i, w := range want {
		if defs[i].Function.Name != w {
			t.Fatalf("defs[%d] = %q, want %q", i, defs[i].Function.Name, w)
		}
	}
	// Calling again while already active refreshes TTL without reordering.
	r.PromoteByPrefixes([]string{"mcp_jira_"}, 4, 30)
	defs = r.ToProviderDefs()
	for i, w := range want {
		if defs[i].Function.Name != w {
			t.Fatalf("after refresh defs[%d] = %q, want %q", i, defs[i].Function.Name, w)
		}
	}
}
