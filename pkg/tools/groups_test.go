package tools

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestDomainGrouping_CollisionIsolationAndScale(t *testing.T) {
	reg := NewToolRegistry()
	bm25 := NewBM25SearchTool(reg, 25, 5)
	reg.Register(bm25)

	// 1. Register tools across all 4 capability domains via RegisterChecked.
	samples := []struct {
		name string
		desc string
		want CapabilityDomain
	}{
		{"mcp_fxz_vps_system_snapshot", "Get VPS CPU RAM disk snapshot", DomainInfrastructure},
		{"mcp_fxz_np_overview", "NodePilot Docker and systemd overview", DomainInfrastructure},
		{"mcp_fxz_wl_get_stats", "WaveLink audio library statistics", DomainPersonalServices},
		{"mcp_fxz_memo_list_notes", "List MemoStack notes", DomainPersonalServices},
		{"mcp_fxz_gcal_create_event", "Create Google Calendar event", DomainWorkAndKnowledge},
		{"mcp_fxz_jira_get_my_issues", "List Jira issues", DomainWorkAndKnowledge},
		{"mcp_fxz_sec_verify_root_pin", "Verify 6-digit Root PIN", DomainSecurityAndAdmin},
		{"mcp_fxz_discord_manage_channel", "Manage Discord server channels", DomainSecurityAndAdmin},
	}
	for _, s := range samples {
		err := reg.RegisterChecked(&funcTestTool{
			name:   s.name,
			desc:   s.desc,
			params: map[string]any{"type": "object", "properties": map[string]any{}},
		}, true)
		if err != nil {
			t.Fatalf("RegisterChecked(%s) failed: %v", s.name, err)
		}
		if got := InferToolDomain(s.name); got != s.want {
			t.Fatalf("InferToolDomain(%s)=%s want=%s", s.name, got, s.want)
		}
	}

	// 2. Collision detection must block silent overwrite when onboarding a duplicate member.
	if err := reg.RegisterChecked(&funcTestTool{name: "mcp_fxz_np_overview", desc: "duplicate"}, true); err == nil || !strings.Contains(err.Error(), "collision") {
		t.Fatalf("expected namespace collision error, got %v", err)
	}

	// 3. Group-scoped BM25 discovery returns only tools in the requested domain.
	res := bm25.Execute(context.Background(), map[string]any{
		"query": "overview snapshot stats calendar",
		"group": "infrastructure",
	})
	if res.IsError || !strings.Contains(res.ForLLM, "mcp_fxz_np_overview") || strings.Contains(res.ForLLM, "mcp_fxz_wl_get_stats") {
		t.Fatalf("group-scoped discovery leaked wrong domain: %s", res.ForLLM)
	}

	// 4. Disabling one domain isolates it cleanly without affecting other domains.
	reg.PromoteTools([]string{"mcp_fxz_np_overview", "mcp_fxz_wl_get_stats"}, 10)
	reg.SetDomainDisabled(DomainInfrastructure, true)
	if _, ok := reg.Get("mcp_fxz_np_overview"); ok {
		t.Fatalf("expected disabled domain tool to be inaccessible")
	}
	if _, ok := reg.Get("mcp_fxz_wl_get_stats"); !ok {
		t.Fatalf("disabling infrastructure must not impact personal-services")
	}
	reg.SetDomainDisabled(DomainInfrastructure, false)

	// 5. Simulated 5x scale (~400 hidden tools): model-facing eager ToProviderDefs stays flat!
	beforeCoreCount := len(reg.ToProviderDefs())
	for i := 0; i < 400; i++ {
		reg.RegisterHidden(&funcTestTool{
			name:   fmt.Sprintf("mcp_scale_work_item_%03d", i),
			desc:   fmt.Sprintf("Scaled tool %d for work-and-knowledge", i),
			params: map[string]any{"type": "object", "properties": map[string]any{}},
		})
	}
	afterCoreCount := len(reg.ToProviderDefs())
	if afterCoreCount != beforeCoreCount {
		t.Fatalf("eager model-facing surface grew with 400 hidden tools: before=%d after=%d", beforeCoreCount, afterCoreCount)
	}
	domains := reg.ListDomains()
	if len(domains) < 4 {
		t.Fatalf("expected >=4 domains, got %+v", domains)
	}
}

func TestBM25Search_FallsBackToAlreadyVisibleTools(t *testing.T) {
	reg := NewToolRegistry()
	bm25 := NewBM25SearchTool(reg, 25, 5)
	reg.Register(bm25)
	reg.Register(&funcTestTool{name: "mcp_git-sys_sys_get_weather", desc: "Open-Meteo weather forecast"})
	reg.RegisterHidden(&funcTestTool{name: "mcp_fxz_jira_get_my_issues", desc: "Get Jira issues"})

	res := bm25.Execute(context.Background(), map[string]any{"query": "weather"})
	if res.IsError {
		t.Fatalf("unexpected error: %s", res.ForLLM)
	}
	if !strings.Contains(res.ForLLM, "mcp_git-sys_sys_get_weather") {
		t.Fatalf("expected visible fallback to mention mcp_git-sys_sys_get_weather, got %q", res.ForLLM)
	}
}
