package tools

import (
	"fmt"
	"sort"
	"strings"
)

// CapabilityDomain represents a logical capability group (Section 3.3.2 MCP Group Architecture)
// that decouples model-facing discovery & policy boundaries from individual upstream MCP servers.
type CapabilityDomain string

const (
	DomainInfrastructure   CapabilityDomain = "infrastructure"
	DomainPersonalServices CapabilityDomain = "personal-services"
	DomainWorkAndKnowledge CapabilityDomain = "work-and-knowledge"
	DomainSecurityAndAdmin CapabilityDomain = "security-and-admin"
	DomainCoreRuntime      CapabilityDomain = "core-runtime"
)

// DomainInfo describes a registered capability domain and its current health/policy state.
type DomainInfo struct {
	Domain      CapabilityDomain `json:"domain"`
	Description string           `json:"description"`
	Disabled    bool             `json:"disabled"`
	ToolCount   int              `json:"tool_count"`
}

var domainDescriptions = map[CapabilityDomain]string{
	DomainInfrastructure:   "VPS vitals, systemd, Docker, NodePilot, tunnels, and host diagnostics",
	DomainPersonalServices: "WaveLink audio, YouTube playlists, MemoStack notes, and 9Router AI gateway",
	DomainWorkAndKnowledge: "Google Calendar, Gmail, Jira, Lark study schedule/tasks, GitHub PRs, web/RSS, and SQLite memory/facts",
	DomainSecurityAndAdmin: "Zero-Trust Root PIN/OTP vault security and Discord server administration",
	DomainCoreRuntime:      "Built-in workspace file ops, discovery, batch orchestration, and messaging",
}

// InferToolDomain maps any native or MCP tool name to its canonical logical capability domain
// independently of which upstream MCP server hosts it.
func InferToolDomain(toolName string) CapabilityDomain {
	lower := strings.ToLower(strings.TrimSpace(toolName))
	switch {
	case strings.Contains(lower, "sec_") || strings.Contains(lower, "discord_"):
		return DomainSecurityAndAdmin
	case strings.Contains(lower, "vps_") || strings.Contains(lower, "np_") ||
		strings.Contains(lower, "sys_get_vitals") || strings.Contains(lower, "sys_get_tunnel") ||
		strings.Contains(lower, "http_check") || strings.Contains(lower, "git_local_") ||
		strings.Contains(lower, "sqlite_"):
		return DomainInfrastructure
	case strings.Contains(lower, "wl_") || strings.Contains(lower, "yt_") ||
		strings.Contains(lower, "memo_") || strings.Contains(lower, "router_"):
		return DomainPersonalServices
	case strings.Contains(lower, "jira_") || strings.Contains(lower, "lark_") ||
		strings.Contains(lower, "git_") || strings.Contains(lower, "gh_") ||
		strings.Contains(lower, "gcal_") || strings.Contains(lower, "gmail_") ||
		strings.Contains(lower, "state_") || strings.Contains(lower, "weather") ||
		strings.Contains(lower, "rss_") || strings.Contains(lower, "web_"):
		return DomainWorkAndKnowledge
	default:
		return DomainCoreRuntime
	}
}

// NormalizeDomain validates and normalizes a domain filter string.
func NormalizeDomain(raw string) CapabilityDomain {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "infra", "infrastructure", "vps", "server", "nodepilot", "docker":
		return DomainInfrastructure
	case "personal", "personal-services", "services", "ecosystem", "wavelink", "memostack", "router":
		return DomainPersonalServices
	case "work", "knowledge", "work-and-knowledge", "calendar", "mail", "jira", "lark", "github", "memory":
		return DomainWorkAndKnowledge
	case "security", "admin", "security-and-admin", "discord", "pin", "otp":
		return DomainSecurityAndAdmin
	case "core", "core-runtime":
		return DomainCoreRuntime
	default:
		return CapabilityDomain(strings.ToLower(strings.TrimSpace(raw)))
	}
}

// SetDomainDisabled disables or re-enables an entire capability domain without impacting other domains.
// Disabled domain tools are hidden from Get, ExecuteWithContext, ToProviderDefs, and discovery.
func (r *ToolRegistry) SetDomainDisabled(domain CapabilityDomain, disabled bool) {
	norm := NormalizeDomain(string(domain))
	if norm == "" {
		return
	}
	r.mu.Lock()
	if r.disabledDomains == nil {
		r.disabledDomains = make(map[CapabilityDomain]bool)
	}
	if disabled {
		r.disabledDomains[norm] = true
	} else {
		delete(r.disabledDomains, norm)
	}
	r.mu.Unlock()
	r.version.Add(1)
	r.defsGen.Add(1)
}

// IsDomainDisabled reports whether the given domain is currently disabled.
func (r *ToolRegistry) IsDomainDisabled(domain CapabilityDomain) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.disabledDomains[domain]
}

// ListDomains returns deterministic metadata for all active capability domains in the registry.
func (r *ToolRegistry) ListDomains() []DomainInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()

	counts := make(map[CapabilityDomain]int, len(domainDescriptions))
	for _, entry := range r.tools {
		d := entry.Domain
		if d == "" {
			d = InferToolDomain(entry.Tool.Name())
		}
		counts[d]++
	}

	keys := make([]string, 0, len(counts))
	for d := range counts {
		keys = append(keys, string(d))
	}
	sort.Strings(keys)

	out := make([]DomainInfo, 0, len(keys))
	for _, k := range keys {
		d := CapabilityDomain(k)
		out = append(out, DomainInfo{
			Domain:      d,
			Description: domainDescriptions[d],
			Disabled:    r.disabledDomains[d],
			ToolCount:   counts[d],
		})
	}
	return out
}

// RegisterChecked registers a tool and returns an explicit collision error if a tool with
// the same normalized name already exists, preventing silent namespace overwrites when
// onboarding new MCP members into an existing capability domain.
func (r *ToolRegistry) RegisterChecked(tool Tool, hidden bool) error {
	if tool == nil {
		return fmt.Errorf("cannot register nil tool")
	}
	name := strings.TrimSpace(tool.Name())
	if name == "" {
		return fmt.Errorf("cannot register tool with empty name")
	}
	r.mu.Lock()
	if existing, exists := r.tools[name]; exists {
		dom := existing.Domain
		r.mu.Unlock()
		return fmt.Errorf("tool namespace collision: %q is already registered in domain %q", name, dom)
	}
	r.mu.Unlock()

	if hidden {
		r.RegisterHidden(tool)
	} else {
		r.Register(tool)
	}
	return nil
}
