package live

import (
	"context"
	"fmt"
	"sync"

	"github.com/bwmarrin/discordgo"
	"github.com/sipeed/picoclaw/pkg/logger"
)

// SessionConfig wires a Discord voice connection to Gemini Live BidiGenerateContent.
type SessionConfig struct {
	VoiceConn      *discordgo.VoiceConnection
	APIKey         string
	Model          string
	Voice          string
	ActionExecutor ActionExecutor
	OnTranscript   func(role, text string)
	OnDisconnect   func(err error)
}

// Session couples a Gemini Live WebSocket Client with a bidirectional Discord Opus<->PCM bridge.
type Session struct {
	cfg    SessionConfig
	client *Client
	bridge *PCMBridge

	closeOnce sync.Once
}

// NewSession constructs a realtime Server-to-Server Gemini Live voice session.
func NewSession(cfg SessionConfig) *Session {
	s := &Session{cfg: cfg}
	bridge := NewPCMBridge(cfg.VoiceConn, func(pcm []byte) {
		if s.client != nil {
			if err := s.client.SendPCM16k(pcm); err != nil {
				logger.DebugCF("voice-live", "SendPCM16k skipped", map[string]any{"error": err.Error()})
			}
		}
	})
	client := NewClient(ClientConfig{
		APIKey:         cfg.APIKey,
		Model:          cfg.Model,
		Voice:          cfg.Voice,
		ActionExecutor: cfg.ActionExecutor,
		OnAudioPCM24k: func(pcm []byte) {
			if err := bridge.WritePCM24k(pcm); err != nil {
				logger.DebugCF("voice-live", "WritePCM24k skipped", map[string]any{"error": err.Error()})
			}
		},
		OnTranscript:  cfg.OnTranscript,
		OnInterrupted: bridge.InterruptPlayback,
		OnDisconnect:  cfg.OnDisconnect,
	})
	s.bridge = bridge
	s.client = client
	return s
}

// Start opens the Gemini Live WebSocket and starts the ffmpeg Opus<->PCM pipelines.
func (s *Session) Start(ctx context.Context) error {
	if err := s.client.Connect(ctx); err != nil {
		return err
	}
	if err := s.bridge.Start(ctx); err != nil {
		_ = s.client.Close()
		return err
	}
	logger.InfoCF("voice-live", "Started Gemini Live Server-to-Server session", map[string]any{
		"model": s.client.cfg.Model,
		"voice": s.client.cfg.Voice,
	})
	return nil
}

// Greet prompts Gemini Live to speak a brief Vietnamese welcome when joining the room.
func (s *Session) Greet(text string) error {
	return s.client.SendTextTurn(text)
}

// PushOpus streams an incoming Discord Opus packet to Gemini Live.
func (s *Session) PushOpus(seq uint16, ts uint32, opus []byte) error {
	if s.bridge == nil {
		return fmt.Errorf("live session bridge not initialized")
	}
	return s.bridge.PushOpus(seq, ts, opus)
}

// Close tears down the ffmpeg transcoders and WebSocket connection cleanly.
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		if s.bridge != nil {
			s.bridge.Close()
		}
		if s.client != nil {
			_ = s.client.Close()
		}
	})
}
