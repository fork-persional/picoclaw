package discord

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/sipeed/picoclaw/pkg/config"
)

type streamStubTTSProvider struct{}

func (streamStubTTSProvider) Name() string { return "stub" }
func (streamStubTTSProvider) Synthesize(context.Context, string) (io.ReadCloser, error) {
	return nil, nil
}

func TestDiscordStreamer_ThrottleSanitizeFinalizeAndCancel(t *testing.T) {
	now := time.Unix(1700000000, 0)
	var sends, edits, deletes []string
	statusDismissed := 0

	st := &discordStreamer{
		chatID:           "chan-1",
		throttleInterval: 700 * time.Millisecond,
		minGrowth:        80,
		nowFn:            func() time.Time { return now },
		sendFn: func(_ context.Context, _, content, replyToID string) (string, error) {
			sends = append(sends, replyToID+"|"+content)
			return "msg-100", nil
		},
		editFn: func(_ context.Context, _, msgID, content string) error {
			edits = append(edits, msgID+"|"+content)
			return nil
		},
		deleteFn: func(_ context.Context, _, msgID string) error {
			deletes = append(deletes, msgID)
			return nil
		},
		dismissStatusFn: func(_ context.Context, _ string) string {
			statusDismissed++
			return "user-msg-1"
		},
	}

	ctx := context.Background()

	// Short / control prefixes must be buffered and never sent.
	if err := st.Update(ctx, "HEARTBEAT_OK"); err != nil {
		t.Fatal(err)
	}
	if err := st.Update(ctx, "NO_REPLY"); err != nil {
		t.Fatal(err)
	}
	if err := st.Update(ctx, "short"); err != nil {
		t.Fatal(err)
	}
	if len(sends) != 0 {
		t.Fatalf("expected control/short updates buffered, got sends=%v", sends)
	}

	// First substantial chunk triggers initial send & status dismissal.
	if err := st.Update(ctx, "First line with https://a.example and secret ghp_1234567890abcdef"); err != nil {
		t.Fatal(err)
	}
	if len(sends) != 1 || statusDismissed != 1 {
		t.Fatalf("expected 1 send and 1 status dismiss, got sends=%d dismiss=%d", len(sends), statusDismissed)
	}
	if !strings.Contains(sends[0], "[REDACTED]") || strings.Contains(sends[0], "ghp_") {
		t.Fatalf("expected secret redacted on stream update, got %q", sends[0])
	}
	if !strings.HasPrefix(sends[0], "user-msg-1|") {
		t.Fatalf("expected reply-to reference preserved, got %q", sends[0])
	}

	// Rapid small update within 700ms and <80 chars growth must be throttled.
	now = now.Add(200 * time.Millisecond)
	if err := st.Update(ctx, "First line with https://a.example and secret ghp_1234567890abcdef more"); err != nil {
		t.Fatal(err)
	}
	if len(edits) != 0 {
		t.Fatalf("expected throttled skip, got edits=%v", edits)
	}

	// After 700ms, update flushes via edit with link-embed limiting.
	now = now.Add(600 * time.Millisecond)
	if err := st.Update(ctx, "First line with https://a.example and second https://b.example"); err != nil {
		t.Fatal(err)
	}
	if len(edits) != 1 || !strings.Contains(edits[0], "<https://b.example>") {
		t.Fatalf("expected edited draft with wrapped second URL, got %v", edits)
	}

	// Finalize edits final text in place cleanly.
	if err := st.Finalize(ctx, "Final answer https://a.example and https://b.example"); err != nil {
		t.Fatal(err)
	}
	if len(edits) != 2 || !strings.Contains(edits[1], "msg-100|Final answer https://a.example and <https://b.example>") {
		t.Fatalf("unexpected final edit: %v", edits)
	}

	// Cancel after Finalize must not delete finalized message.
	st.Cancel(ctx)
	if len(deletes) != 0 {
		t.Fatalf("Cancel after Finalize should not delete message, got %v", deletes)
	}
}

func TestDiscordStreamer_CancelDeletesDraftAndBeginStreamSkipsVoice(t *testing.T) {
	var deleted []string
	st := &discordStreamer{
		chatID:   "chan-2",
		msgID:    "draft-99",
		deleteFn: func(_ context.Context, _, msgID string) error { deleted = append(deleted, msgID); return nil },
	}
	st.Cancel(context.Background())
	if len(deleted) != 1 || deleted[0] != "draft-99" {
		t.Fatalf("expected draft deleted on Cancel, got %v", deleted)
	}

	// BeginStream must error when disabled.
	disabledCh := &DiscordChannel{
		config: &config.DiscordSettings{
			Streaming: config.StreamingConfig{Enabled: false},
		},
	}
	if _, err := disabledCh.BeginStream(context.Background(), "text-chan"); err == nil {
		t.Fatal("expected BeginStream error when streaming disabled")
	}

	// BeginStream must error when voice TTS is connected, and succeed for normal text chats.
	voiceConnected := true
	ch := &DiscordChannel{
		config: &config.DiscordSettings{
			Streaming: config.StreamingConfig{Enabled: true, ThrottleSeconds: 0, MinGrowthChars: 50},
		},
		tts:        streamStubTTSProvider{},
		ttsVoiceFn: func(string) (*discordgo.VoiceConnection, bool) { return nil, voiceConnected },
	}
	if _, err := ch.BeginStream(context.Background(), "voice-chan"); err == nil {
		t.Fatal("expected BeginStream error when voice session active")
	}
	voiceConnected = false
	gotSt, err := ch.BeginStream(context.Background(), "text-chan")
	if err != nil {
		t.Fatalf("expected BeginStream to succeed when voice inactive, got err=%v", err)
	}
	if ds, ok := gotSt.(*discordStreamer); !ok || ds.throttleInterval != time.Second || ds.throttleInterval < discordMinStreamThrottle {
		t.Fatalf("expected 1s default throttle (>=700ms floor), got %#v", gotSt)
	}
}
