package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
)

type capturedDiscordCall struct {
	Method string
	Path   string
	Body   map[string]any
}

type mockDiscordValidator struct {
	mu      sync.Mutex
	calls   []capturedDiscordCall
	failErr []string
}

func (m *mockDiscordValidator) reset() {
	m.mu.Lock()
	m.calls = nil
	m.failErr = nil
	m.mu.Unlock()
}

func (m *mockDiscordValidator) snapshot() ([]capturedDiscordCall, []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := append([]capturedDiscordCall(nil), m.calls...)
	e := append([]string(nil), m.failErr...)
	return c, e
}

func (m *mockDiscordValidator) validatePayload(method, path string, body map[string]any) error {
	var data map[string]any
	if strings.Contains(path, "/callback") {
		respType := int(jsonNum(body["type"]))
		if respType == int(discordgo.InteractionResponseDeferredChannelMessageWithSource) ||
			respType == int(discordgo.InteractionResponseDeferredMessageUpdate) {
			return nil
		}
		data, _ = body["data"].(map[string]any)
		if respType == int(discordgo.InteractionResponseModal) {
			return validateModalPayload(data)
		}
	} else {
		data = body
	}
	if data == nil {
		return nil
	}
	comps, _ := data["components"].([]any)
	if len(comps) > 5 {
		return fmt.Errorf("too many component rows (%d > 5)", len(comps))
	}
	seenIDs := make(map[string]bool)
	for rIdx, rowRaw := range comps {
		row, _ := rowRaw.(map[string]any)
		children, _ := row["components"].([]any)
		if len(children) == 0 || len(children) > 5 {
			return fmt.Errorf("row %d invalid child count %d", rIdx, len(children))
		}
		for cIdx, chRaw := range children {
			ch, _ := chRaw.(map[string]any)
			cType := int(jsonNum(ch["type"]))
			switch cType {
			case int(discordgo.ButtonComponent):
				style := int(jsonNum(ch["style"]))
				label, _ := ch["label"].(string)
				cid, _ := ch["custom_id"].(string)
				u, _ := ch["url"].(string)
				if n := utf8.RuneCountInString(label); n < 1 || n > 80 {
					return fmt.Errorf("row %d btn %d invalid label len %d (%q)", rIdx, cIdx, n, label)
				}
				if style == int(discordgo.LinkButton) {
					if u == "" || len(u) > 512 {
						return fmt.Errorf("row %d btn %d invalid link URL %q", rIdx, cIdx, u)
					}
					if cid != "" {
						return fmt.Errorf("row %d btn %d link button cannot have custom_id", rIdx, cIdx)
					}
				} else {
					if len(cid) == 0 || len(cid) > 100 {
						return fmt.Errorf("row %d btn %d invalid custom_id %q", rIdx, cIdx, cid)
					}
					if seenIDs[cid] {
						return fmt.Errorf("COMPONENT_CUSTOM_ID_DUPLICATED: %q at components.%d.components.%d", cid, rIdx, cIdx)
					}
					seenIDs[cid] = true
				}
			case int(discordgo.SelectMenuComponent):
				cid, _ := ch["custom_id"].(string)
				if len(cid) == 0 || len(cid) > 100 {
					return fmt.Errorf("row %d select %d invalid custom_id %q", rIdx, cIdx, cid)
				}
				if seenIDs[cid] {
					return fmt.Errorf("COMPONENT_CUSTOM_ID_DUPLICATED: %q at components.%d.components.%d", cid, rIdx, cIdx)
				}
				seenIDs[cid] = true
				opts, _ := ch["options"].([]any)
				if len(opts) == 0 || len(opts) > 25 {
					return fmt.Errorf("row %d select %q invalid options len %d", rIdx, cid, len(opts))
				}
				seenVals := make(map[string]bool)
				defCount := 0
				for oi, optRaw := range opts {
					opt, _ := optRaw.(map[string]any)
					val, _ := opt["value"].(string)
					lbl, _ := opt["label"].(string)
					if len(val) == 0 || len(val) > 100 {
						return fmt.Errorf("select %q opt %d invalid value %q", cid, oi, val)
					}
					if seenVals[val] {
						return fmt.Errorf("select %q duplicate option value %q", cid, val)
					}
					seenVals[val] = true
					if n := utf8.RuneCountInString(lbl); n < 1 || n > 100 {
						return fmt.Errorf("select %q opt %d invalid label %q", cid, oi, lbl)
					}
					if def, _ := opt["default"].(bool); def {
						defCount++
					}
				}
				if defCount > 1 {
					return fmt.Errorf("select %q has %d default options (max 1)", cid, defCount)
				}
			}
		}
	}
	return nil
}

func validateModalPayload(data map[string]any) error {
	if data == nil {
		return fmt.Errorf("modal missing data")
	}
	cid, _ := data["custom_id"].(string)
	title, _ := data["title"].(string)
	if len(cid) == 0 || len(cid) > 100 {
		return fmt.Errorf("modal invalid custom_id %q", cid)
	}
	if n := utf8.RuneCountInString(title); n < 1 || n > 45 {
		return fmt.Errorf("modal %q title len %d out of [1,45]: %q", cid, n, title)
	}
	rows, _ := data["components"].([]any)
	if len(rows) == 0 || len(rows) > 5 {
		return fmt.Errorf("modal %q invalid rows %d", cid, len(rows))
	}
	for ri, rRaw := range rows {
		row, _ := rRaw.(map[string]any)
		children, _ := row["components"].([]any)
		for ci, cRaw := range children {
			ti, _ := cRaw.(map[string]any)
			lbl, _ := ti["label"].(string)
			if n := utf8.RuneCountInString(lbl); n < 1 || n > 45 {
				return fmt.Errorf("modal %q row %d input %d label len %d out of [1,45]: %q", cid, ri, ci, n, lbl)
			}
		}
	}
	return nil
}

func jsonNum(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newE2EMockInternalAPI(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(raw, &req)
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/internal/ui/action":
			action, _ := req["action"].(string)
			switch action {
			case "server_vitals":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "checked_at": "13:30 · 22/12/2026",
					"vitals": map[string]any{
						"cpu_used_pct": 14.2, "ram_used_mib": 1400, "ram_total_mib": 3594, "ram_used_pct": 38.9,
						"swap_free_mib": 1800, "swap_total_mib": 2048,
						"disk_used_gib": 120.5, "disk_total_gib": 291.0, "disk_used_pct": 41.4,
						"systemd_services":  map[string]any{"webhook-bridge": "active", "picoclaw": "active", "9router": "active"},
						"docker_containers": map[string]any{"wavelink-backend": "Up 2 days", "memostack-api": "Up 2 days"},
					},
				})
			case "tunnels":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"tunnels": map[string]any{
						"wavelink": "https://api-wavelink.stephen.id.vn", "memostack": "https://api-memostack.stephen.id.vn",
						"nodepilot": "https://nodepilot.stephen.id.vn", "9router": "https://9router.stephen.id.vn",
					},
				})
			case "np_overview":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "checked_at": "13:30", "root_unlocked": false,
					"systemd_services":  map[string]any{"hscc-api": "active"},
					"docker_containers": []string{"wavelink-backend"}, "docker_images": []string{"wavelink:latest"},
				})
			case "np_metrics":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"samples": []map[string]any{
						{"created_at": "2026-12-22T13:20:00Z", "cpu_percent": 12.5, "ram_percent": 41.2, "disk_percent": 42.0},
					},
				})
			case "np_audit":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":           true,
					"audit_events": []map[string]any{{"action": "restart", "target": "wavelink-backend", "created_at": "2026-12-22T12:00:00Z"}},
					"boot_events":  []map[string]any{{"booted_at": "2026-12-22 08:00:00 ICT", "uptime_sec": 300, "errors_summary": ""}},
				})
			case "np_logs":
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "logs": "2026-12-22 INFO service healthy"})
			case "vps_control":
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "state": "active", "steps": []string{"[OK] restarted"}})
			case "vps_boot_history":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":          true,
					"boot_events": []map[string]any{{"booted_at": "2026-12-22 08:00:00 ICT", "uptime_sec": 45, "errors_summary": ""}},
				})
			case "yt_list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "youtube_account": "Stephen", "wavelink_url": wavelinkWebURL,
					"watched_playlists": []map[string]any{
						{"id": "likes-UC123", "title": "Video đã thích · Stephen", "sealed_chunks": 2, "total_chunks": 3},
					},
					"recent_imports": []map[string]any{{"title": "Lo-fi Focus", "status": "imported"}},
				})
			case "yt_unwatch":
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "removed": true, "title": "Video đã thích · Stephen"})
			case "yt_sync":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "playlists_scanned": 1, "imported_count": 1, "duplicate_count": 2, "failed_count": 0,
					"results": []map[string]any{{"title": "Lo-fi Focus", "status": "imported", "web_url": wavelinkWebURL}},
				})
			case "wl_stats":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "web_url": wavelinkWebURL,
					"stats": map[string]any{"totalAudios": 94, "totalCategories": 5, "totalTags": 18, "totalViews": 320},
				})
			case "wl_list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "web_url": wavelinkWebURL,
					"data": []map[string]any{{"id": 1, "title": "Lo-fi Focus", "author": "Lofi Girl", "formattedDuration": "12:34"}},
				})
			case "wl_import":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "result": map[string]any{"title": "New Track", "author": "Artist", "duration": "03:45", "web_url": wavelinkWebURL},
				})
			case "memo_accounts":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "web_url": memoStackWebURL,
					"accounts": []map[string]any{
						{"alias": "personal", "email": "me@example.com", "is_default": true},
						{"alias": "work", "email": "work@example.com", "is_default": false},
					},
				})
			case "memo_list", "memo_search":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "account": "personal", "web_url": memoStackWebURL,
					"accounts": []map[string]any{
						{"alias": "personal", "email": "me@example.com"},
						{"alias": "work", "email": "work@example.com"},
					},
					"notes": []map[string]any{
						{"id": "65a1b2c3d4e5f60708091011", "title": "Kế hoạch tuần", "content": "Hoàn thiện UI Discord", "folder": "Work"},
					},
				})
			case "memo_read", "memo_update", "memo_delete", "memo_restore":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "account": "personal", "web_url": memoStackWebURL,
					"note": map[string]any{
						"id": "65a1b2c3d4e5f60708091011", "title": "Kế hoạch tuần", "content": "Chi tiết nội dung",
						"folder": "Work", "tags": []string{"ui"}, "web_url": memoStackWebURL,
					},
				})
			case "memo_create":
				if force, _ := req["force_create"].(bool); !force && req["title"] == "Trùng tiêu đề" {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"ok": true, "status": "needs_confirmation", "account": "personal",
						"related_notes": []map[string]any{{"id": "65a1b2c3d4e5f60708091011", "title": "Kế hoạch tuần", "preview": "Nội dung cũ"}},
					})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "status": "created", "account": "personal",
					"note": map[string]any{"id": "65a1b2c3d4e5f60708091012", "title": req["title"], "web_url": memoStackWebURL},
				})
			case "router_quota":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "checked_at": "13:30", "dashboard_url": nineRouterWebURL,
					"summary": map[string]any{"total_accounts": 2},
					"by_account": []map[string]any{
						{"handle": "stephen", "provider": "Antigravity", "status": "ok", "primary_pool": map[string]any{"pct": 92, "model_count": 10}},
					},
				})
			case "watch_list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "pr_daily_limit": 5,
					"watched_repos": []map[string]any{{"repo": "TranDucAnh3103/fxz-harness"}},
					"watched_prs":   []map[string]any{{"repo": "TranDucAnh3103/fxz-harness", "pr_number": 39, "today_count": 1}},
				})
			case "watch_repo", "unwatch_repo":
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "repo": "TranDucAnh3103/fxz-harness", "removed": true})
			case "watch_pr", "unwatch_pr":
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "repo": "TranDucAnh3103/fxz-harness", "pr_number": 39, "removed": true})
			case "pr_review":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"pr": map[string]any{
						"title": "Interactive UI", "repo": "TranDucAnh3103/fxz-harness", "number": 39,
						"state": "open", "author": "stephen", "head_branch": "feat/ui", "base_branch": "main",
						"changed_files": 5, "additions": 200, "deletions": 10, "url": "https://github.com/TranDucAnh3103/fxz-harness/pull/39",
					},
				})
			case "pr_limit_set":
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pr_daily_limit": req["limit"]})
			case "memory_list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":           true,
					"memories":     []map[string]any{{"id": 7, "category": "preference", "fact": "Luôn dùng giao diện nút bấm"}},
					"observations": []map[string]any{{"obs_date": "2026-12-22", "summary": "Triển khai Discord UI"}},
				})
			case "memory_forget":
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "removed": true, "fact": "Luôn dùng giao diện nút bấm"})
			case "notes_list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "notes": []map[string]any{{"category": "rule", "title": "Quy tắc UI", "content": "Không lộ ID thô"}},
				})
			case "notes_save":
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "category": "general", "title": req["title"], "content": req["content"]})
			case "weather_get":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"report": map[string]any{
						"checked_at": "13:30",
						"locations": []map[string]any{{
							"location": "Thủ Đức", "current_temp_c": 31.5, "current_condition": "Nắng nhẹ",
							"today_min_c": 25.0, "today_max_c": 33.0, "rain_chance_pct": 20, "wind_kmh": 11.0,
						}},
					},
				})
			case "weather_set":
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "saved_locations": req["locations"]})
			case "jira_issues":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "base_url": "https://jira.example.com",
					"issues": []map[string]any{{"key": "EX-12", "summary": "Nâng cấp Discord UI", "status": "In Progress", "priority": "High", "url": "https://jira.example.com/browse/EX-12"}},
				})
			case "jira_detail":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":     true,
					"detail": map[string]any{"summary": "Nâng cấp Discord UI", "description_md": "Chi tiết task", "status": "In Progress", "priority": "High", "url": "https://jira.example.com/browse/EX-12"},
				})
			case "lark_schedule":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true, "start_date": "2026-12-22", "end_date": "2026-12-22",
					"sessions": []map[string]any{{"date": "2026-12-22", "session": "Chiều", "course": "Hệ thống phân tán", "room": "B4-201"}},
				})
			default:
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "unknown action: " + action})
			}
		case "/internal/backup/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true, "backup_key_configured": true,
				"items": []map[string]any{{"target": "wavelink", "label": "WaveLink", "files": []string{"wavelink_daily.sql.gz.age"}}},
			})
		case "/internal/youtube/watch":
			act, _ := req["action"].(string)
			switch act {
			case "accounts":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"accounts": []map[string]any{{"id": "UC123", "label": "Stephen Channel"}},
				})
			case "playlists":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"account_id": "UC123", "channel": "Stephen Channel", "likes": true,
					"playlists": []map[string]any{{"playlist_id": "PL123", "title": "Nhạc tập trung", "privacy": "public", "item_count": 12}},
				})
			case "connect":
				_ = json.NewEncoder(w).Encode(map[string]any{"login_url": "https://google-connect.stephen.id.vn/oauth/google?sid=1"})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"title": "Nhạc tập trung", "notify_channel_id": "ch-wavelink"})
			}
		case "/internal/vault/google/oauth-start":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true, "session_id": "0123456789abcdef0123456789abcdef",
				"login_url":        "https://google-connect.stephen.id.vn/oauth/google/go?sid=1",
				"force_login_url":  "https://google-connect.stephen.id.vn/oauth/google/go?sid=1&force=1",
				"portal_url":       "https://google-connect.stephen.id.vn/oauth/google?sid=1",
				"has_default_json": true, "client_source": "default_json", "message": "Sẵn sàng",
			})
		case "/internal/vault/router/oauth-start":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true, "session_id": "rsid-1", "provider_label": "Antigravity (Google AI)",
				"flow_type": "pkce", "auth_url": "https://9router.stephen.id.vn/auth", "portal_url": "https://9router.stephen.id.vn/portal",
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "message": "Thao tác hoàn tất."})
		}
	}))
}

func newE2EDiscordHarness(t *testing.T) (*DiscordChannel, *discordgo.Session, *mockDiscordValidator) {
	t.Helper()
	apiSrv := newE2EMockInternalAPI(t)
	t.Cleanup(apiSrv.Close)

	t.Setenv("FXZ_VAULT_API_URL", apiSrv.URL)
	t.Setenv("VAULT_INTERNAL_TOKEN", "e2e-secret-token")
	t.Setenv("FXZ_IPC_KEY_FILE", "")

	validator := &mockDiscordValidator{}
	discordHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)

		validator.mu.Lock()
		validator.calls = append(validator.calls, capturedDiscordCall{Method: r.Method, Path: r.URL.Path, Body: body})
		validator.mu.Unlock()

		if err := validator.validatePayload(r.Method, r.URL.Path, body); err != nil {
			validator.mu.Lock()
			validator.failErr = append(validator.failErr, fmt.Sprintf("%s %s: %v", r.Method, r.URL.Path, err))
			validator.mu.Unlock()
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"Invalid Form Body","code":50035}`))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/callback") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = w.Write([]byte(`{"id":"msg-999","channel_id":"ch-all"}`))
	}))
	t.Cleanup(discordHTTP.Close)

	sess, err := discordgo.New("Bot fake-token")
	if err != nil {
		t.Fatalf("discordgo.New: %v", err)
	}
	sess.StateEnabled = true
	sess.Client = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cloned := req.Clone(req.Context())
			cloned.URL.Scheme = "http"
			cloned.URL.Host = strings.TrimPrefix(discordHTTP.URL, "http://")
			cloned.Host = cloned.URL.Host
			if req.Body != nil {
				b, _ := io.ReadAll(req.Body)
				cloned.Body = io.NopCloser(bytes.NewReader(b))
			}
			return http.DefaultTransport.RoundTrip(cloned)
		}),
	}

	msgBus := bus.NewMessageBus()
	base := channels.NewBaseChannel("discord", &config.DiscordSettings{}, msgBus, config.FlexibleStringSlice{"owner-1"})
	pol := &discordChannelPolicy{
		GuildID: "guild-1",
		AllowedCommandsByChannel: map[string][]string{
			"ch-vps":  {"fxz", "check-server", "ram", "services", "docker", "tunnels", "np-status", "np-metrics", "np-audit", "np-logs", "vps-start", "vps-restart", "vps-boot-history", "backup-list", "backup-restore", "backup-set-key", "np-lock", "np-unlock", "np-set-pin", "sec-verify-pin", "sec-otp-request", "sec-reset-pin", "sec-change-pin", "quota", "router-oauth", "router-add-key", "google-connect", "vc-join", "vc-leave", "clear-chat"},
			"ch-memo": {"fxz", "memo-list", "memo-accounts", "memo-search", "memo-read", "memo-add", "memo-connect"},
			"ch-all":  {},
		},
	}
	for _, cmd := range fxzGuildSlashCommands() {
		pol.AllowedCommandsByChannel["ch-all"] = append(pol.AllowedCommandsByChannel["ch-all"], cmd.Name)
	}
	pol.buildIndex()

	ch := &DiscordChannel{
		BaseChannel: base,
		session:     sess,
		ctx:         context.Background(),
		botUserID:   "bot-1",
		ownerUserID: "owner-1",
		bus:         msgBus,
		policy:      pol,
		uiStore:     newDiscordUIStore(),
	}
	return ch, sess, validator
}

func assertInteractionCompleted(t *testing.T, label string, v *mockDiscordValidator) []capturedDiscordCall {
	t.Helper()
	calls, errs := v.snapshot()
	if len(errs) > 0 {
		t.Fatalf("%s failed Discord API validation: %v", label, errs)
	}
	if len(calls) == 0 {
		t.Fatalf("%s produced ZERO Discord interaction responses (would hang!)", label)
	}
	first := calls[0]
	if strings.Contains(first.Path, "/callback") {
		respType := int(jsonNum(first.Body["type"]))
		if respType == int(discordgo.InteractionResponseDeferredChannelMessageWithSource) ||
			respType == int(discordgo.InteractionResponseDeferredMessageUpdate) {
			edited := false
			for _, c := range calls[1:] {
				if c.Method == http.MethodPatch && strings.Contains(c.Path, "/messages/@original") {
					edited = true
					break
				}
			}
			if !edited {
				t.Fatalf("%s deferred (type=%d) WITHOUT editing @original (would hang forever on 'đang suy nghĩ...')! calls=%+v", label, respType, calls)
			}
		}
	}
	return calls
}

func makeSlashIC(channelID, cmdName string) *discordgo.InteractionCreate {
	return &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			ID:        "ic-" + cmdName,
			AppID:     "app-1",
			Token:     "tok-" + cmdName,
			GuildID:   "guild-1",
			ChannelID: channelID,
			Type:      discordgo.InteractionApplicationCommand,
			Member:    &discordgo.Member{User: &discordgo.User{ID: "owner-1", Username: "Stephen"}},
			Data:      discordgo.ApplicationCommandInteractionData{Name: cmdName},
		},
	}
}

func makeComponentIC(channelID, customID string, values []string, ephemeralMsg bool) *discordgo.InteractionCreate {
	var flags discordgo.MessageFlags
	if ephemeralMsg {
		flags = discordgo.MessageFlagsEphemeral
	}
	return &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			ID:        "comp-" + customID,
			AppID:     "app-1",
			Token:     "tok-comp",
			GuildID:   "guild-1",
			ChannelID: channelID,
			Type:      discordgo.InteractionMessageComponent,
			Member:    &discordgo.Member{User: &discordgo.User{ID: "owner-1", Username: "Stephen"}},
			Message:   &discordgo.Message{ID: "orig-1", Flags: flags},
			Data: discordgo.MessageComponentInteractionData{
				CustomID:      customID,
				ComponentType: discordgo.ButtonComponent,
				Values:        values,
			},
		},
	}
}

func makeModalSubmitIC(channelID, customID string, fields map[string]string) *discordgo.InteractionCreate {
	var rows []discordgo.MessageComponent
	for k, v := range fields {
		rows = append(rows, &discordgo.ActionsRow{
			Components: []discordgo.MessageComponent{
				&discordgo.TextInput{CustomID: k, Value: v},
			},
		})
	}
	return &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			ID:        "mod-" + customID,
			AppID:     "app-1",
			Token:     "tok-mod",
			GuildID:   "guild-1",
			ChannelID: channelID,
			Type:      discordgo.InteractionModalSubmit,
			Member:    &discordgo.Member{User: &discordgo.User{ID: "owner-1", Username: "Stephen"}},
			Data: discordgo.ModalSubmitInteractionData{
				CustomID:   customID,
				Components: rows,
			},
		},
	}
}

func TestE2E_All64SlashCommandsCompleteWithoutHangOrDuplicateID(t *testing.T) {
	ch, sess, validator := newE2EDiscordHarness(t)

	cmds := fxzGuildSlashCommands()
	if len(cmds) < 60 {
		t.Fatalf("expected >= 60 slash commands, got %d", len(cmds))
	}

	for _, cmd := range cmds {
		validator.reset()
		ch.handleInteraction(sess, makeSlashIC("ch-all", cmd.Name))
		assertInteractionCompleted(t, "slash:/"+cmd.Name, validator)
	}
}

func TestE2E_ControlHubAllCategoriesAllButtonsAndCrossChannelEphemeral(t *testing.T) {
	ch, sess, validator := newE2EDiscordHarness(t)

	if got := ch.defaultHubCategoryForChannel("ch-memo"); got != "memo" {
		t.Fatalf("expected default hub category 'memo' in ch-memo, got %q", got)
	}
	if got := ch.defaultHubCategoryForChannel("ch-vps"); got != "infra" {
		t.Fatalf("expected default hub category 'infra' in ch-vps, got %q", got)
	}

	for _, cat := range hubCategories() {
		validator.reset()
		ch.handleInteraction(sess, makeComponentIC("ch-all", "ui:hub:cat", []string{cat.Key}, true))
		assertInteractionCompleted(t, "hub-select:"+cat.Key, validator)

		allBtns := append(append([]discordgo.Button{}, cat.Buttons...), cat.Extra...)
		for _, btn := range allBtns {
			validator.reset()
			ch.handleInteraction(sess, makeComponentIC("ch-all", btn.CustomID, nil, true))
			assertInteractionCompleted(t, "hub-btn:"+cat.Key+"->"+btn.CustomID, validator)
		}
	}

	validator.reset()
	ch.handleInteraction(sess, makeComponentIC("ch-vps", "ui:go:memo-list", nil, true))
	calls := assertInteractionCompleted(t, "cross-channel-hub:memo-list-in-vps", validator)
	firstType := int(jsonNum(calls[0].Body["type"]))
	firstData, _ := calls[0].Body["data"].(map[string]any)
	// Either updates the already-ephemeral hub card in-place (type 6, preserves ephemeral flag)
	// or defers a brand-new ephemeral message (type 5, flags=Ephemeral).
	if firstType != int(discordgo.InteractionResponseDeferredMessageUpdate) &&
		int(jsonNum(firstData["flags"]))&int(discordgo.MessageFlagsEphemeral) == 0 {
		t.Fatalf("expected cross-channel hub action to stay ephemeral, got type=%d flags=%v", firstType, firstData["flags"])
	}
}

func TestE2E_AllInteractiveComponentsAndModalsAndCommandButtons(t *testing.T) {
	ch, sess, validator := newE2EDiscordHarness(t)

	componentCases := []struct {
		cid    string
		values []string
	}{
		{"ui:infra:vitals:all", nil},
		{"ui:infra:vitals:ram", nil},
		{"ui:infra:vitals:services", nil},
		{"ui:infra:vitals:docker", nil},
		{"ui:infra:vitals:refresh:all", nil},
		{"ui:infra:tunnels", nil},
		{"ui:infra:np:status", nil},
		{"ui:infra:np:metrics", nil},
		{"ui:infra:np:audit", nil},
		{"ui:infra:np:boot", nil},
		{"ui:infra:logs:pick", []string{"webhook-bridge"}},
		{"ui:infra:logs:webhook-bridge:30", nil},
		{"ui:infra:logs:webhook-bridge:60", nil},
		{"ui:infra:logs:webhook-bridge:100", nil},
		{"ui:infra:logs:refresh:webhook-bridge:60", nil},
		{"ui:infra:vps:restart", nil},
		{"ui:infra:vps:restart:pick", []string{"wavelink-backend"}},
		{"ui:media:yt:list", nil},
		{"ui:media:yt:unwatch_menu", nil},
		{"ui:media:yt:unwatch_pick", []string{"likes-UC123"}},
		{"ui:media:yt:sync", nil},
		{"ui:media:yt:sync:force", nil},
		{"ui:media:wl:stats", nil},
		{"ui:media:wl:list", nil},
		{"ui:memo:accounts", nil},
		{"ui:memo:list:personal", nil},
		{"ui:memo:acct_pick", []string{"work"}},
		{"ui:memo:read_pick:personal", []string{"65a1b2c3d4e5f60708091011"}},
		{"ui:work:weather", nil},
		{"ui:work:weather:pick", []string{"Thủ Đức, Quận 1"}},
		{"ui:work:quota", nil},
		{"ui:work:gh:list", nil},
		{"ui:work:gh:unwatch_repo_pick", []string{"TranDucAnh3103/fxz-harness"}},
		{"ui:work:gh:unwatch_pr_pick", []string{"TranDucAnh3103/fxz-harness#39"}},
		{"ui:work:gh:review_pick", []string{"TranDucAnh3103/fxz-harness#39"}},
		{"ui:work:gh:watch_pr_now:TranDucAnh3103/fxz-harness#39", nil},
		{"ui:work:gh:limit", nil},
		{"ui:work:gh:limit:10", nil},
		{"ui:work:mem:cat", []string{"preference"}},
		{"ui:work:mem:list", nil},
		{"ui:work:mem:forget_pick", []string{"7"}},
		{"ui:work:notes:cat", []string{"rule"}},
		{"ui:work:notes:list", nil},
		{"ui:work:notes:add_cat", []string{"general"}},
		{"ui:jira:active", nil},
		{"ui:jira:todo", nil},
		{"ui:jira:detail", []string{"EX-12"}},
		{"ui:lark:1", nil},
		{"ui:lark:7", nil},
		{"ui:backup:list:all:daily", nil},
		{"ui:backup:list:wavelink:weekly", nil},
		{"ui:backup:list_refresh:wavelink:weekly", nil},
		{"ui:backup:list_target:daily", []string{"memostack"}},
		{"ui:backup:studio:wavelink:daily:verify_only", nil},
		{"ui:backup:st_target:daily:verify_only", []string{"memostack"}},
		{"ui:backup:st_plan:memostack", []string{"weekly|restore"}},
		{"ui:backup:send_otp:memostack:weekly:restore:0", nil},
		{"ui:sec:otp_pick", []string{"reset_pin"}},
		{"ui:sec:otp_send:change_pin", nil},
		{"ui:router:picker", nil},
		{"ui:router:pick", []string{"antigravity"}},
		{"ui:mv:edit:0", nil},
		{"ui:mv:create", nil},
		{"ui:mv:cancel", nil},
		{"yt-watch:accounts", nil},
		{"yt-watch:connect", nil},
		{"yt-watch:account", []string{"UC123"}},
		{"yt-watch:source:UC123", []string{"watch:PL123"}},
		{"fxz_command:sec-verify-pin", nil},
		{"fxz_command:google-connect", nil},
		{"fxz_command:np-unlock", nil},
	}

	for _, tc := range componentCases {
		validator.reset()
		ch.handleInteraction(sess, makeComponentIC("ch-all", tc.cid, tc.values, true))
		assertInteractionCompleted(t, "comp:"+tc.cid, validator)
	}

	modalCases := []struct {
		cid    string
		fields map[string]string
	}{
		{"ui_modal:yt_public", map[string]string{"playlist": "https://youtube.com/playlist?list=PL123", "title": "Nhạc"}},
		{"ui_modal:wl_import", map[string]string{"url": "https://youtu.be/dQw4w9WgXcQ"}},
		{"ui_modal:wl_search", map[string]string{"search": "Lo-fi"}},
		{"ui_modal:memo_search:personal", map[string]string{"query": "Kế hoạch"}},
		{"ui_modal:memo_add:personal", map[string]string{"title": "Ghi chú mới", "content": "Nội dung mới", "tags": "ui, test"}},
		{"ui_modal:memo_add:personal", map[string]string{"title": "Trùng tiêu đề", "content": "Nội dung trùng", "tags": ""}},
		{"ui_modal:watch_repo", map[string]string{"repo": "TranDucAnh3103/fxz-harness"}},
		{"ui_modal:watch_pr", map[string]string{"repo": "https://github.com/TranDucAnh3103/fxz-harness/pull/39", "number": ""}},
		{"ui_modal:pr_review", map[string]string{"repo": "TranDucAnh3103/fxz-harness", "number": "39"}},
		{"ui_modal:save_note:general", map[string]string{"title": "Ghi chú nhanh", "content": "Nội dung"}},
		{"ui_modal:notes_search", map[string]string{"query": "UI"}},
		{"ui_modal:weather_custom", map[string]string{"locations": "Đà Lạt"}},
		{"ui_modal:weather_set", map[string]string{"locations": "Thủ Đức, Quận 1"}},
		{"ui_modal:router_paste:rsid-1", map[string]string{"callback_url": "http://localhost:20128/callback?code=abc"}},
	}

	for _, mc := range modalCases {
		validator.reset()
		ch.handleInteraction(sess, makeModalSubmitIC("ch-all", mc.cid, mc.fields))
		assertInteractionCompleted(t, "modal:"+mc.cid, validator)
	}
}

func TestE2E_BackRestoresJiraFilterWithoutCallingJira(t *testing.T) {
	ch, sess, validator := newE2EDiscordHarness(t)
	previousEmbed := uiEmbed("Jira · Cần làm", "Danh sách đã lọc", uiColorPrimary, nil, "")
	previousRows := []discordgo.MessageComponent{
		uiSelectMenuRow("ui:jira:detail", "Chọn công việc", []discordgo.SelectMenuOption{{Label: "LMS-1", Value: "LMS-1"}}),
		uiActionRow(uiButton("ui:jira:todo", "Cần làm", discordgo.PrimaryButton)),
	}
	click := makeComponentIC("ch-vps", "ui:jira:all", nil, true)
	click.Message.Embeds, click.Message.Components = []*discordgo.MessageEmbed{previousEmbed}, previousRows
	ch.handleInteraction(sess, click)
	calls := assertInteractionCompleted(t, "select Jira filter", validator)
	back := findE2EComponentID(t, calls[len(calls)-1].Body, uiBackPrefix)

	validator.reset()
	ch.handleInteraction(sess, makeComponentIC("ch-vps", back, nil, true))
	calls = assertInteractionCompleted(t, "return to filtered Jira list", validator)
	if len(calls) != 1 || int(jsonNum(calls[0].Body["type"])) != int(discordgo.InteractionResponseUpdateMessage) {
		t.Fatalf("Back should directly update the message with the previous view: %+v", calls)
	}
	data := calls[0].Body["data"].(map[string]any)
	embeds := data["embeds"].([]any)
	if title := embeds[0].(map[string]any)["title"]; title != previousEmbed.Title {
		t.Fatalf("restored title %q, want %q", title, previousEmbed.Title)
	}
	findE2EComponentID(t, data, "ui:jira:todo")
	findE2EComponentID(t, data, "ui:jira:detail")
}

func TestE2E_TransferMorningDispatchesOnceInSelectedChannel(t *testing.T) {
	ch, sess, validator := newE2EDiscordHarness(t)
	ch.policy.AllowedCommandsByChannel["ch-reports"] = []string{"morning"}
	ch.policy.ProtectedChannels = map[string]string{"ch-reports": "#daily-report", "ch-all": "#lệnh"}
	ch.policy.buildIndex()
	addE2ETransferChannels(t, sess, "ch-all", "ch-reports")

	button := makeComponentIC("ch-vps", "ui:ai:morning", nil, true)
	button.Message.Content = "Bảng điều khiển · Báo cáo"
	ch.handleInteraction(sess, button)
	calls := assertInteractionCompleted(t, "morning in VPS", validator)
	data := calls[0].Body["data"].(map[string]any)
	transferID := findE2EComponentID(t, data, uiTransferPrefix)
	transferToken, _, _ := strings.Cut(strings.TrimPrefix(transferID, uiTransferPrefix), ":")
	transferID = findE2EComponentID(t, data, uiTransferPrefix+transferToken+":ch-reports")
	findE2EComponentID(t, data, uiBackPrefix)
	selectTransfer := makeComponentIC("ch-vps", transferID, nil, true)

	validator.reset()
	forged := makeComponentIC("ch-vps", uiTransferPrefix+transferToken+":ch-memo", nil, true)
	ch.handleInteraction(sess, forged)
	calls = assertInteractionCompleted(t, "reject unconfigured destination", validator)
	if len(calls) != 1 {
		t.Fatalf("a forged destination should be rejected before delivery: %+v", calls)
	}

	validator.reset()
	ch.handleInteraction(sess, selectTransfer)
	calls = assertInteractionCompleted(t, "transfer morning", validator)
	if !strings.Contains(fmt.Sprint(calls[len(calls)-1].Body), "https://discord.com/channels/guild-1/ch-reports") {
		t.Fatalf("missing a link to the selected destination: %+v", calls)
	}
	select {
	case message := <-ch.bus.InboundChan():
		if message.Content != "/morning" || message.Context.ChatID != "ch-reports" || message.Context.SenderID != "owner-1" {
			t.Fatalf("unexpected forwarded command: %+v", message)
		}
	default:
		t.Fatal("no command was forwarded")
	}

	ch.handleInteraction(sess, selectTransfer)
	select {
	case message := <-ch.bus.InboundChan():
		t.Fatalf("duplicate command after replay: %+v", message)
	default:
	}
}

func TestE2E_TransferInteractiveCommandPreservesSlashOptions(t *testing.T) {
	ch, sess, validator := newE2EDiscordHarness(t)
	addE2ETransferChannels(t, sess, "ch-all", "ch-memo")
	command := makeSlashIC("ch-vps", "memo-search")
	command.Data = discordgo.ApplicationCommandInteractionData{
		Name: "memo-search",
		Options: []*discordgo.ApplicationCommandInteractionDataOption{
			{Name: "account", Type: discordgo.ApplicationCommandOptionString, Value: "work"},
		},
	}
	ch.handleInteraction(sess, command)
	calls := assertInteractionCompleted(t, "memo search in VPS", validator)
	transferID := findE2EComponentID(t, calls[0].Body["data"].(map[string]any), uiTransferPrefix)

	validator.reset()
	ch.handleInteraction(sess, makeComponentIC("ch-vps", transferID, nil, true))
	calls = assertInteractionCompleted(t, "transfer memo search", validator)
	var resumeID string
	for _, call := range calls {
		if call.Method == http.MethodPost && strings.HasSuffix(call.Path, "/channels/ch-all/messages") {
			if strings.Contains(fmt.Sprint(call.Body), "work") {
				t.Fatal("slash options exposed to the destination channel")
			}
			resumeID = findE2EComponentID(t, call.Body, uiResumePrefix)
		}
	}
	if resumeID == "" {
		t.Fatal("no continuation posted in the selected channel")
	}

	validator.reset()
	ch.handleInteraction(sess, makeComponentIC("ch-all", resumeID, nil, false))
	calls = assertInteractionCompleted(t, "resume memo search", validator)
	if calls[0].Body["type"] != float64(discordgo.InteractionResponseModal) ||
		calls[0].Body["data"].(map[string]any)["custom_id"] != "ui_modal:memo_search:work" {
		t.Fatalf("wrong resume payload: %+v", calls)
	}
}

func findE2EComponentID(t *testing.T, data map[string]any, prefix string) string {
	t.Helper()
	rows, _ := data["components"].([]any)
	for _, row := range rows {
		for _, component := range row.(map[string]any)["components"].([]any) {
			if id, _ := component.(map[string]any)["custom_id"].(string); strings.HasPrefix(id, prefix) {
				return id
			}
		}
	}
	t.Fatalf("missing component with ID prefix %q in %v", prefix, data)
	return ""
}

func addE2ETransferChannels(t *testing.T, sess *discordgo.Session, channelIDs ...string) {
	t.Helper()
	guild := &discordgo.Guild{
		ID: "guild-1", OwnerID: "owner-1",
		Roles:   []*discordgo.Role{{ID: "guild-1", Permissions: discordgo.PermissionViewChannel | discordgo.PermissionSendMessages}},
		Members: []*discordgo.Member{{GuildID: "guild-1", User: &discordgo.User{ID: "bot-1"}}},
	}
	for _, id := range channelIDs {
		guild.Channels = append(guild.Channels, &discordgo.Channel{ID: id, GuildID: guild.ID, Type: discordgo.ChannelTypeGuildText})
	}
	if err := sess.State.GuildAdd(guild); err != nil {
		t.Fatal(err)
	}
}

func TestE2E_WaveLinkSyncBusyThenRetryKeepsForceRescan(t *testing.T) {
	ch, sess, validator := newE2EDiscordHarness(t)
	var actions []bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Action string `json:"action"`
			Force  bool   `json:"force_rescan"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Action != "yt_sync" {
			t.Errorf("unexpected action %q", in.Action)
		}
		actions = append(actions, in.Force)
		w.Header().Set("Content-Type", "application/json")
		if len(actions) == 1 {
			_, _ = io.WriteString(w, `{"status":"busy"}`)
			return
		}
		_, _ = io.WriteString(w, `{"status":"partial","playlists_scanned":1,"imported_count":2,"pending_remaining":3,"coverage_warnings":["incomplete"]}`)
	}))
	defer api.Close()
	t.Setenv("FXZ_VAULT_API_URL", api.URL)

	ch.handleInteraction(sess, makeComponentIC("ch-all", "ui:media:yt:sync:force", nil, false))
	calls := assertInteractionCompleted(t, "sync during active job", validator)
	payload := calls[len(calls)-1].Body
	retry := findE2EComponentID(t, payload, "ui:media:yt:sync:force")
	if !strings.Contains(fmt.Sprint(payload), "Đang có lượt đồng bộ") {
		t.Fatalf("contention was not shown as a running job: %v", payload)
	}

	validator.reset()
	ch.handleInteraction(sess, makeComponentIC("ch-all", retry, nil, false))
	calls = assertInteractionCompleted(t, "retry sync", validator)
	payload = calls[len(calls)-1].Body
	if len(actions) != 2 || !actions[0] || !actions[1] {
		t.Fatalf("retry changed the run options: %v", actions)
	}
	if !strings.Contains(fmt.Sprint(payload), "Đồng bộ một phần") || strings.Contains(fmt.Sprint(payload), "Hoàn tất đồng bộ") {
		t.Fatalf("partial result reported inaccurately: %v", payload)
	}
}

func TestE2E_HubNavigationStaysInPlaceAndBackJumpsHome(t *testing.T) {
	ch, sess, validator := newE2EDiscordHarness(t)
	hubEmbed, hubRows := buildControlHubCard("infra")

	// 1. Click "Docker" from the ephemeral /fxz Control Hub -> must update in-place (NOT spawn a new message).
	clickDocker := makeComponentIC("ch-vps", "ui:go:docker", nil, true)
	clickDocker.Message.Embeds, clickDocker.Message.Components = []*discordgo.MessageEmbed{hubEmbed}, hubRows
	ch.handleInteraction(sess, clickDocker)
	calls := assertInteractionCompleted(t, "open docker from hub", validator)
	if len(calls) < 1 || int(jsonNum(calls[0].Body["type"])) != int(discordgo.InteractionResponseDeferredMessageUpdate) {
		t.Fatalf("clicking Docker on hub must update in-place (type 6), got: %+v", calls)
	}
	backAfterDocker := findE2EComponentID(t, calls[len(calls)-1].Body, uiBackPrefix)
	if backAfterDocker == "" {
		t.Fatal("expected back/home button after opening Docker")
	}

	// 2. Click "RAM & CPU" from Docker -> still stays in-place AND preserves the SAME root Hub back token.
	validator.reset()
	clickRAM := makeComponentIC("ch-vps", "ui:infra:vitals:ram", nil, true)
	clickRAM.Message.Embeds = []*discordgo.MessageEmbed{uiEmbed("Ứng dụng Docker", "6/6", uiColorPrimary, nil, "")}
	clickRAM.Message.Components = []discordgo.MessageComponent{uiActionRow(uiButton(backAfterDocker, "← Trang chính", discordgo.SecondaryButton))}
	ch.handleInteraction(sess, clickRAM)
	calls = assertInteractionCompleted(t, "switch docker -> ram", validator)
	if len(calls) < 1 || int(jsonNum(calls[0].Body["type"])) != int(discordgo.InteractionResponseDeferredMessageUpdate) {
		t.Fatalf("clicking RAM & CPU must update in-place, got: %+v", calls)
	}
	backAfterRAM := findE2EComponentID(t, calls[len(calls)-1].Body, uiBackPrefix)
	if backAfterRAM != backAfterDocker {
		t.Fatalf("expected back token to stay pinned to root Hub (%q), got %q", backAfterDocker, backAfterRAM)
	}

	// 3. Clicking "← Trang chính" ONCE jumps straight back to a freshly rendered Control Hub (NOT Docker).
	validator.reset()
	ch.handleInteraction(sess, makeComponentIC("ch-vps", backAfterRAM, nil, true))
	calls = assertInteractionCompleted(t, "click home from ram", validator)
	if len(calls) != 1 || int(jsonNum(calls[0].Body["type"])) != int(discordgo.InteractionResponseUpdateMessage) {
		t.Fatalf("Back/Home should directly update the message with Control Hub: %+v", calls)
	}
	data := calls[0].Body["data"].(map[string]any)
	embeds := data["embeds"].([]any)
	title := embeds[0].(map[string]any)["title"].(string)
	if !strings.Contains(title, "Bảng điều khiển trung tâm") {
		t.Fatalf("expected fresh Control Hub title, got %q", title)
	}
	// Hub itself must NOT contain a nested Back button.
	if strings.Contains(findOptionalE2EID(data, uiBackPrefix), uiBackPrefix) {
		t.Fatal("Control Hub must not include a Back button")
	}
}

func findOptionalE2EID(data map[string]any, prefix string) string {
	comps, _ := data["components"].([]any)
	for _, r := range comps {
		rm, _ := r.(map[string]any)
		for _, child := range rm["components"].([]any) {
			cm, _ := child.(map[string]any)
			if cid, ok := cm["custom_id"].(string); ok && strings.HasPrefix(cid, prefix) {
				return cid
			}
		}
	}
	return ""
}
