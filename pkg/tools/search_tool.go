package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/utils"
)

const (
	MaxRegexPatternLength = 200
	RegexSearchToolName   = "tool_search_tool_regex"
	BM25SearchToolName    = "tool_search_tool_bm25"
)

type RegexSearchTool struct {
	registry         *ToolRegistry
	ttl              int
	maxSearchResults int
}

func NewRegexSearchTool(r *ToolRegistry, ttl int, maxSearchResults int) *RegexSearchTool {
	return &RegexSearchTool{registry: r, ttl: ttl, maxSearchResults: maxSearchResults}
}

func (t *RegexSearchTool) Name() string {
	return RegexSearchToolName
}

func (t *RegexSearchTool) Description() string {
	return "Search available hidden tools on-demand using a regex pattern. Returns JSON schemas of discovered tools."
}

func (t *RegexSearchTool) PromptMetadata() PromptMetadata {
	return PromptMetadata{
		Layer:  ToolPromptLayerCapability,
		Slot:   ToolPromptSlotTooling,
		Source: ToolPromptSourceDiscovery,
	}
}

func (t *RegexSearchTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"pattern": map[string]any{
				"type":        "string",
				"description": "Regex pattern to match tool name or description",
			},
		},
		"required": []string{"pattern"},
	}
}

func (t *RegexSearchTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	pattern, ok := args["pattern"].(string)
	if !ok || strings.TrimSpace(pattern) == "" {
		// An empty string regex (?i) will match every hidden tool,
		// dumping massive payloads into the context and burning tokens.
		return ErrorResult("Missing or invalid 'pattern' argument. Must be a non-empty string.")
	}

	if len(pattern) > MaxRegexPatternLength {
		logger.WarnCF("discovery", "Regex pattern rejected (too long)", map[string]any{"len": len(pattern)})
		return ErrorResult(fmt.Sprintf("Pattern too long: max %d characters allowed", MaxRegexPatternLength))
	}

	logger.DebugCF("discovery", "Regex search", map[string]any{"pattern": pattern})

	res, err := t.registry.SearchRegex(pattern, t.maxSearchResults)
	if err != nil {
		logger.WarnCF("discovery", "Invalid regex pattern", map[string]any{"pattern": pattern, "error": err.Error()})
		return ErrorResult(fmt.Sprintf("Invalid regex pattern syntax: %v. Please fix your regex and try again.", err))
	}

	logger.InfoCF("discovery", "Regex search completed", map[string]any{"pattern": pattern, "results": len(res)})
	return formatDiscoveryResponse(t.registry, res, t.ttl)
}

type BM25SearchTool struct {
	registry         *ToolRegistry
	ttl              int
	maxSearchResults int

	// Cache: rebuilt only when the registry version changes.
	// Stored in an atomic.Pointer so the fast path is lock-free and race-free.
	cacheMu      sync.Mutex
	cachedEngine atomic.Pointer[bm25CachedEngine]
}

func NewBM25SearchTool(r *ToolRegistry, ttl int, maxSearchResults int) *BM25SearchTool {
	return &BM25SearchTool{registry: r, ttl: ttl, maxSearchResults: maxSearchResults}
}

// TTL returns the configured promotion lifetime for discovered hidden tools.
func (t *BM25SearchTool) TTL() int {
	if t == nil || t.ttl <= 0 {
		return 25
	}
	return t.ttl
}

func (t *BM25SearchTool) Name() string {
	return BM25SearchToolName
}

func (t *BM25SearchTool) Description() string {
	return "Search available hidden tools on-demand using natural language query describing the action you need to perform. Returns JSON schemas of discovered tools."
}

func (t *BM25SearchTool) PromptMetadata() PromptMetadata {
	return PromptMetadata{
		Layer:  ToolPromptLayerCapability,
		Slot:   ToolPromptSlotTooling,
		Source: ToolPromptSourceDiscovery,
	}
}

func (t *BM25SearchTool) Parameters() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": true,
		"properties": map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": "Search query",
			},
			"group": map[string]any{
				"type":        "string",
				"description": "Optional capability domain filter: infrastructure | personal-services | work-and-knowledge | security-and-admin",
			},
		},
		"required": []string{"query"},
	}
}

func (t *BM25SearchTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	query, ok := args["query"].(string)
	if !ok || strings.TrimSpace(query) == "" {
		// An empty string query will match every hidden tool,
		// dumping massive payloads into the context and burning tokens.
		return ErrorResult("Missing or invalid 'query' argument. Must be a non-empty string.")
	}
	groupFilter := ""
	if rawGroup, ok := args["group"].(string); ok {
		groupFilter = string(NormalizeDomain(rawGroup))
	}

	logger.DebugCF("discovery", "BM25 search", map[string]any{"query": query, "group": groupFilter})

	cached := t.getOrBuildEngine()
	if cached == nil {
		logger.DebugCF("discovery", "BM25 search: no hidden tools available", nil)
		if visible := t.searchVisibleTools(query, groupFilter, t.maxSearchResults); len(visible) > 0 {
			return formatVisibleFallbackResponse(visible)
		}
		return SilentResult("No tools found matching the query.")
	}

	searchLimit := t.maxSearchResults
	if groupFilter != "" {
		// Fetch broader candidate window when filtering by capability domain.
		searchLimit = t.maxSearchResults * 4
		if searchLimit < 20 {
			searchLimit = 20
		}
	}
	ranked := cached.engine.Search(query, searchLimit)
	if len(ranked) == 0 {
		logger.DebugCF("discovery", "BM25 search: no matches", map[string]any{"query": query, "group": groupFilter})
		if visible := t.searchVisibleTools(query, groupFilter, t.maxSearchResults); len(visible) > 0 {
			return formatVisibleFallbackResponse(visible)
		}
		return SilentResult("No tools found matching the query.")
	}

	results := make([]ToolSearchResult, 0, t.maxSearchResults)
	for _, r := range ranked {
		if groupFilter != "" && string(r.Document.Domain) != groupFilter {
			continue
		}
		results = append(results, ToolSearchResult{
			Name:        r.Document.Name,
			Description: r.Document.Description,
			Domain:      string(r.Document.Domain),
		})
		if len(results) >= t.maxSearchResults {
			break
		}
	}
	if len(results) == 0 {
		if visible := t.searchVisibleTools(query, groupFilter, t.maxSearchResults); len(visible) > 0 {
			return formatVisibleFallbackResponse(visible)
		}
		return SilentResult("No tools found matching the query in group " + groupFilter + ".")
	}

	logger.InfoCF("discovery", "BM25 search completed", map[string]any{"query": query, "group": groupFilter, "results": len(results)})
	return formatDiscoveryResponse(t.registry, results, t.ttl)
}

// searchVisibleTools finds already-visible (core or promoted) tools matching the
// query tokens. This prevents models from assuming a core eager tool (such as
// mcp_git-sys_sys_get_weather) does not exist when hidden-only search returns 0.
func (t *BM25SearchTool) searchVisibleTools(query, groupFilter string, maxResults int) []ToolSearchResult {
	if t == nil || t.registry == nil || maxResults <= 0 {
		return nil
	}
	tokens := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
	if len(tokens) == 0 {
		return nil
	}

	t.registry.mu.RLock()
	defer t.registry.mu.RUnlock()

	var out []ToolSearchResult
	for _, name := range t.registry.sortedToolNames() {
		entry := t.registry.tools[name]
		if entry == nil || entry.Tool == nil {
			continue
		}
		if t.registry.disabledDomains[entry.Domain] {
			continue
		}
		// Only inspect tools currently visible to the LLM (core or promoted).
		if !entry.IsCore && entry.TTL <= 0 {
			continue
		}
		if name == BM25SearchToolName || name == RegexSearchToolName {
			continue
		}
		if groupFilter != "" && string(entry.Domain) != groupFilter {
			continue
		}
		desc := entry.Tool.Description()
		haystack := strings.ToLower(name + " " + desc)
		matched := false
		for _, tok := range tokens {
			if len(tok) < 2 {
				continue
			}
			if strings.Contains(haystack, tok) {
				matched = true
				break
			}
		}
		if matched {
			out = append(out, ToolSearchResult{
				Name:        name,
				Description: desc,
				Domain:      string(entry.Domain),
			})
			if len(out) >= maxResults {
				break
			}
		}
	}
	return out
}

func formatVisibleFallbackResponse(visible []ToolSearchResult) *ToolResult {
	b, err := json.Marshal(visible)
	if err != nil {
		return SilentResult("Matching tools are already available in your tool list.")
	}
	return SilentResult(fmt.Sprintf(
		"No hidden tools matched, but these ALREADY AVAILABLE tools match your query (call them directly using their exact names): %s",
		string(b),
	))
}

// PrePromote runs a zero-LLM local BM25 lookup and unlocks matching hidden tools
// immediately before Iteration 1, eliminating extra tool_search_tool_bm25 roundtrips.
func (t *BM25SearchTool) PrePromote(query string, maxResults int, ttl int) []string {
	if strings.TrimSpace(query) == "" || t == nil || t.registry == nil {
		return nil
	}
	if maxResults <= 0 {
		maxResults = t.maxSearchResults
	}
	if ttl <= 0 {
		ttl = t.ttl
	}
	cached := t.getOrBuildEngine()
	if cached == nil {
		return nil
	}
	ranked := cached.engine.Search(query, maxResults)
	if len(ranked) == 0 {
		return nil
	}
	names := make([]string, len(ranked))
	for i, r := range ranked {
		names[i] = r.Document.Name
	}
	t.registry.PromoteTools(names, ttl)
	logger.DebugCF("discovery", "Pre-promoted hidden tools", map[string]any{
		"tools": names,
		"ttl":   ttl,
	})
	return names
}

// ToolSearchResult represents the result returned to the LLM.
// Parameters are omitted from the JSON response to save context tokens;
// the LLM will see full schemas via ToProviderDefs after promotion.
type ToolSearchResult struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Domain      string `json:"domain,omitempty"`
}

func (r *ToolRegistry) SearchRegex(pattern string, maxSearchResults int) ([]ToolSearchResult, error) {
	if maxSearchResults <= 0 {
		return nil, nil
	}

	regex, err := regexp.Compile("(?i)" + pattern)
	if err != nil {
		return nil, fmt.Errorf("failed to compile regex pattern %q: %w", pattern, err)
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	var results []ToolSearchResult

	// Iterate in sorted order for deterministic results across calls.
	for _, name := range r.sortedToolNames() {
		entry := r.tools[name]
		if r.disabledDomains[entry.Domain] {
			continue
		}
		// Search only among the hidden tools (Core tools are already visible)
		if !entry.IsCore {
			// Directly call interface methods! No reflection/unmarshalling needed.
			desc := entry.Tool.Description()

			if regex.MatchString(name) || regex.MatchString(desc) {
				results = append(results, ToolSearchResult{
					Name:        name,
					Description: desc,
				})
				if len(results) >= maxSearchResults {
					break // Stop searching once we hit the max! Saves CPU.
				}
			}
		}
	}

	return results, nil
}

func formatDiscoveryResponse(registry *ToolRegistry, results []ToolSearchResult, ttl int) *ToolResult {
	if len(results) == 0 {
		return SilentResult("No tools found matching the query.")
	}

	names := make([]string, len(results))
	for i, r := range results {
		names[i] = r.Name
	}
	registry.PromoteTools(names, ttl)
	logger.InfoCF("discovery", "Promoted tools", map[string]any{"tools": names, "ttl": ttl})

	b, err := json.Marshal(results)
	if err != nil {
		return ErrorResult("Failed to format search results: " + err.Error())
	}

	msg := fmt.Sprintf(
		"Found %d tools:\n%s\n\nSUCCESS: These tools have been temporarily UNLOCKED as native tools! In your next response, you can call them directly just like any normal tool",
		len(results),
		string(b),
	)

	return SilentResult(msg)
}

// Lightweight internal type used as corpus document for BM25.
type searchDoc struct {
	Name        string
	Description string
	Domain      CapabilityDomain
}

// bm25CachedEngine wraps a BM25Engine with its corpus version snapshot.
type bm25CachedEngine struct {
	version uint64
	engine  *utils.BM25Engine[searchDoc]
}

// snapshotToSearchDocs converts a HiddenToolSnapshot to BM25 searchDoc slice.
func snapshotToSearchDocs(snap HiddenToolSnapshot) []searchDoc {
	docs := make([]searchDoc, len(snap.Docs))
	for i, d := range snap.Docs {
		docs[i] = searchDoc{Name: d.Name, Description: d.Description, Domain: d.Domain}
	}
	return docs
}

// buildBM25Engine creates a BM25Engine from a slice of searchDocs.
func buildBM25Engine(docs []searchDoc) *utils.BM25Engine[searchDoc] {
	return utils.NewBM25Engine(
		docs,
		func(doc searchDoc) string {
			return doc.Name + " " + string(doc.Domain) + " " + doc.Description
		},
	)
}

// getOrBuildEngine returns a cached BM25 engine, rebuilding it only when
// the registry version has changed (new tools registered).
func (t *BM25SearchTool) getOrBuildEngine() *bm25CachedEngine {
	// Fast path: lock-free, race-free atomic load.
	if cached := t.cachedEngine.Load(); cached != nil && cached.version == t.registry.Version() {
		return cached
	}

	t.cacheMu.Lock()
	defer t.cacheMu.Unlock()

	// Snapshot + version are read under a single registry RLock,
	// guaranteeing consistency (no TOCTOU).
	snap := t.registry.SnapshotHiddenTools()

	// Re-check: another goroutine may have rebuilt while we waited for cacheMu.
	if cached := t.cachedEngine.Load(); cached != nil && cached.version == snap.Version {
		return cached
	}

	docs := snapshotToSearchDocs(snap)
	if len(docs) == 0 {
		t.cachedEngine.Store(nil)
		return nil
	}

	cached := &bm25CachedEngine{version: snap.Version, engine: buildBM25Engine(docs)}
	t.cachedEngine.Store(cached)
	logger.DebugCF("discovery", "BM25 engine rebuilt", map[string]any{"docs": len(docs), "version": snap.Version})
	return cached
}

func isToolDiscoveryToolName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case BM25SearchToolName, RegexSearchToolName:
		return true
	default:
		return false
	}
}

// SearchBM25 ranks hidden tools against query using BM25 via utils.BM25Engine.
// This non-cached variant rebuilds the engine on every call. Used by tests
// and any code that doesn't hold a BM25SearchTool instance.
func (r *ToolRegistry) SearchBM25(query string, maxSearchResults int) []ToolSearchResult {
	snap := r.SnapshotHiddenTools()
	docs := snapshotToSearchDocs(snap)
	if len(docs) == 0 {
		return nil
	}

	ranked := buildBM25Engine(docs).Search(query, maxSearchResults)
	if len(ranked) == 0 {
		return nil
	}

	out := make([]ToolSearchResult, len(ranked))
	for i, r := range ranked {
		out[i] = ToolSearchResult{
			Name:        r.Document.Name,
			Description: r.Document.Description,
		}
	}
	return out
}
