package channels

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
)

type inflightMockChannel struct {
	*BaseChannel
	mu        sync.Mutex
	edited    []string
	editedMsg string
	sent      []string
}

type inflightBotChannel struct {
	*inflightMockChannel
	nameLabel string
}

func (c *inflightBotChannel) BotDisplayName(_ string) string {
	return c.nameLabel
}

func (c *inflightMockChannel) Name() string                  { return c.BaseChannel.Name() }
func (c *inflightMockChannel) Start(_ context.Context) error { c.SetRunning(true); return nil }
func (c *inflightMockChannel) Stop(_ context.Context) error  { c.SetRunning(false); return nil }
func (c *inflightMockChannel) Send(_ context.Context, msg bus.OutboundMessage) ([]string, error) {
	c.mu.Lock()
	c.sent = append(c.sent, msg.Content)
	c.mu.Unlock()
	return []string{"sent_1"}, nil
}
func (c *inflightMockChannel) EditMessage(_ context.Context, chatID, messageID, content string) error {
	c.mu.Lock()
	c.edited = append(c.edited, chatID+":"+messageID)
	c.editedMsg = content
	c.mu.Unlock()
	return nil
}

// unused helper field replaced by wrapper inflightBotChannel
type _keep = struct{}

func TestFormatDisconnectFallbackMessage_ChannelStyles(t *testing.T) {
	if got := FormatDisconnectFallbackMessage("discord", "Chronos"); got != "⚠️ Mất kết nối với **Chronos**, vui lòng thử lại." {
		t.Fatalf("unexpected discord fallback: %q", got)
	}
	if got := FormatDisconnectFallbackMessage("slack", "harness"); got != "⚠️ Mất kết nối với *harness*, vui lòng thử lại." {
		t.Fatalf("unexpected slack fallback: %q", got)
	}
	if got := FormatDisconnectFallbackMessage("feishu", ""); got != "⚠️ Mất kết nối với **FXZ harness**, vui lòng thử lại." {
		t.Fatalf("unexpected default fallback: %q", got)
	}
}

func TestManager_StopAllFlushesDisconnectFallbackWithBotName(t *testing.T) {
	tmpDir := t.TempDir()
	inflightPath := filepath.Join(tmpDir, ".inflight-turns.json")
	t.Setenv("FXZ_INFLIGHT_FILE", inflightPath)

	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = tmpDir
	msgBus := bus.NewMessageBus()

	m, err := NewManager(cfg, msgBus, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	baseMock := &inflightMockChannel{BaseChannel: NewBaseChannel("discord", nil, msgBus, nil)}
	ch := &inflightBotChannel{inflightMockChannel: baseMock, nameLabel: "Chronos"}
	ch.SetOwner(ch)
	ch.SetRunning(true)
	m.RegisterChannel("discord", ch)

	m.RecordPlaceholder("discord", "1578704226480295979", "msg_ph_99")
	if _, statErr := os.Stat(inflightPath); statErr != nil {
		t.Fatalf("expected .inflight-turns.json persisted while in-flight, got %v", statErr)
	}

	if err := m.StopAll(context.Background()); err != nil {
		t.Fatalf("StopAll: %v", err)
	}

	baseMock.mu.Lock()
	defer baseMock.mu.Unlock()
	if len(baseMock.edited) != 1 || baseMock.edited[0] != "1578704226480295979:msg_ph_99" {
		t.Fatalf("expected placeholder edited on StopAll, got %+v", baseMock.edited)
	}
	want := "⚠️ Mất kết nối với **Chronos**, vui lòng thử lại."
	if baseMock.editedMsg != want {
		t.Fatalf("editedMsg = %q, want %q", baseMock.editedMsg, want)
	}
	if _, statErr := os.Stat(inflightPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected .inflight-turns.json cleared after StopAll, statErr=%v", statErr)
	}
}

func TestManager_StartAllRecoversCrashedInflightTurns(t *testing.T) {
	tmpDir := t.TempDir()
	inflightPath := filepath.Join(tmpDir, ".inflight-turns.json")
	t.Setenv("FXZ_INFLIGHT_FILE", inflightPath)

	j := newInflightJournal(inflightPath)
	j.Set(InflightEntry{
		Channel:       "feishu",
		ChatID:        "oc_lark_123",
		PlaceholderID: "om_ph_777",
		BotName:       "Harness Lark",
		CreatedAt:     time.Now().UTC().Add(-2 * time.Minute),
	})

	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = tmpDir
	msgBus := bus.NewMessageBus()

	m, err := NewManager(cfg, msgBus, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	baseMock := &inflightMockChannel{BaseChannel: NewBaseChannel("feishu", nil, msgBus, nil)}
	ch := &inflightBotChannel{inflightMockChannel: baseMock, nameLabel: "Harness Lark"}
	ch.SetOwner(ch)
	m.RegisterChannel("feishu", ch)

	if err := m.StartAll(context.Background()); err != nil {
		t.Fatalf("StartAll: %v", err)
	}
	defer func() { _ = m.StopAll(context.Background()) }()

	baseMock.mu.Lock()
	edited := append([]string(nil), baseMock.edited...)
	editedMsg := baseMock.editedMsg
	baseMock.mu.Unlock()

	if len(edited) != 1 || edited[0] != "oc_lark_123:om_ph_777" {
		t.Fatalf("expected crashed placeholder recovered on StartAll, got %+v", edited)
	}
	if !strings.Contains(editedMsg, "**Harness Lark**") || !strings.Contains(editedMsg, "Mất kết nối") {
		t.Fatalf("unexpected recovery message: %q", editedMsg)
	}
}
