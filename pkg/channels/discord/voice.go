package discord

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/sipeed/picoclaw/pkg/audio"
	"github.com/sipeed/picoclaw/pkg/audio/live"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/identity"
	"github.com/sipeed/picoclaw/pkg/logger"
)

func (c *DiscordChannel) setVoiceUserID(guildID string, ssrc uint32, userID string) {
	if userID == "" {
		return
	}

	c.voiceMu.Lock()
	defer c.voiceMu.Unlock()

	ssrcMap, ok := c.voiceSSRC[guildID]
	if !ok {
		ssrcMap = make(map[uint32]string)
		c.voiceSSRC[guildID] = ssrcMap
	}
	ssrcMap[ssrc] = userID
}

func (c *DiscordChannel) voiceUserID(guildID string, ssrc uint32) string {
	c.voiceMu.RLock()
	defer c.voiceMu.RUnlock()

	ssrcMap, ok := c.voiceSSRC[guildID]
	if !ok {
		return ""
	}
	return ssrcMap[ssrc]
}

func (c *DiscordChannel) handleVoiceCommand(s *discordgo.Session, m *discordgo.MessageCreate) bool {
	if m.Content == "!vc join" {
		vs, err := s.State.VoiceState(m.GuildID, m.Author.ID)
		if err != nil || vs == nil {
			if _, sendErr := s.ChannelMessageSend(
				m.ChannelID,
				"You need to be in a voice channel first!",
			); sendErr != nil {
				logger.InfoCF("discord", "Failed to send voice channel requirement message", map[string]any{
					"channel": m.ChannelID,
					"error":   sendErr,
				})
			}
			return true
		}

		logger.InfoCF("discord", "Joining voice channel", map[string]any{"channel": vs.ChannelID})
		vc, err := s.ChannelVoiceJoin(c.ctx, m.GuildID, vs.ChannelID, false, false)
		if err != nil {
			if _, sendErr := s.ChannelMessageSend(
				m.ChannelID,
				fmt.Sprintf("Failed to join voice channel: %v", err),
			); sendErr != nil {
				logger.InfoCF("discord", "Failed to send voice join error message", map[string]any{
					"channel": m.ChannelID,
					"error":   sendErr,
				})
			}
			return true
		}

		c.voiceMu.Lock()
		if c.voiceActiveGuild[m.GuildID] {
			c.voiceMu.Unlock()
			return true
		}
		c.voiceActiveGuild[m.GuildID] = true
		c.voiceMu.Unlock()
		go c.receiveVoice(vc, m.GuildID, c.transcriptTargetChannel(m.ChannelID))
		if _, sendErr := s.ChannelMessageSend(
			m.ChannelID,
			"Joined Voice Channel! Listening for audio...",
		); sendErr != nil {
			logger.InfoCF("discord", "Failed to send voice join success message", map[string]any{
				"channel": m.ChannelID,
				"error":   sendErr,
			})
		}
		return true
	} else if m.Content == "!vc leave" {
		vc, exists := s.VoiceConnections[m.GuildID]
		if exists && vc != nil {
			if err := vc.Disconnect(c.ctx); err != nil {
				logger.InfoCF("discord", "Failed to disconnect from voice channel", map[string]any{
					"guild": m.GuildID,
					"error": err,
				})
			}
			if _, sendErr := s.ChannelMessageSend(m.ChannelID, "Left Voice Channel."); sendErr != nil {
				logger.InfoCF("discord", "Failed to send voice leave success message", map[string]any{
					"channel": m.ChannelID,
					"error":   sendErr,
				})
			}
		} else {
			if _, sendErr := s.ChannelMessageSend(m.ChannelID, "Not in a voice channel."); sendErr != nil {
				logger.InfoCF("discord", "Failed to send voice not-in-channel message", map[string]any{
					"channel": m.ChannelID,
					"error":   sendErr,
				})
			}
		}
		return true
	}
	return false
}

func (c *DiscordChannel) handleVoiceSlashCommand(s *discordgo.Session, ic *discordgo.InteractionCreate, user *discordgo.User, cmdName string) {
	if cmdName == "vc-join" {
		vs, err := s.State.VoiceState(ic.GuildID, user.ID)
		if err != nil || vs == nil {
			embed := uiEmbed(
				"🎙️ Chưa ở trong phòng thoại",
				"Bạn hãy tham gia một phòng thoại trước, sau đó bấm nút bên dưới để mời **JARVIS** vào nói chuyện trực tiếp.",
				uiColorWarn,
				nil,
				"Hỗ trợ hội thoại giọng nói hai chiều",
			)
			c.sendInteractionCard(s, ic, embed, true, false, uiActionRow(
				uiButton("ui:vc:join", "Thử tham gia lại", discordgo.PrimaryButton),
			))
			return
		}
		deferred := c.deferInteractionResponse(s, ic, false)
		vc, err := s.ChannelVoiceJoin(c.ctx, ic.GuildID, vs.ChannelID, false, false)
		if err != nil {
			c.sendInteractionCard(s, ic, uiErrorEmbed("Không thể tham gia phòng thoại", err.Error()), false, deferred,
				uiActionRow(uiButton("ui:vc:join", "Thử lại", discordgo.PrimaryButton)))
			return
		}
		c.voiceMu.Lock()
		alreadyActive := c.voiceActiveGuild[ic.GuildID]
		c.voiceActiveGuild[ic.GuildID] = true
		c.voiceMu.Unlock()
		if !alreadyActive {
			go c.receiveVoice(vc, ic.GuildID, c.transcriptTargetChannel(ic.ChannelID))
		}
		voiceName := "phòng thoại"
		if ch, chErr := s.State.Channel(vs.ChannelID); chErr == nil && ch != nil && strings.TrimSpace(ch.Name) != "" {
			voiceName = "**" + ch.Name + "**"
		}
		embed := uiSuccessEmbed(
			"🎙️ JARVIS đã tham gia phòng thoại",
			fmt.Sprintf("Đã kết nối vào %s. Bạn cứ nói chuyện tự nhiên, JARVIS đang lắng nghe và sẽ phản hồi trực tiếp bằng giọng nói.", voiceName),
			"Bấm nút bên dưới bất cứ lúc nào để ngắt kết nối",
		)
		c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(
			uiButton("ui:vc:leave", "Rời phòng thoại", discordgo.DangerButton),
		))
		return
	}
	if cmdName == "vc-leave" {
		vc, exists := s.VoiceConnections[ic.GuildID]
		if exists && vc != nil {
			deferred := c.deferInteractionResponse(s, ic, false)
			_ = vc.Disconnect(c.ctx)
			embed := uiEmbed("👋 Đã rời phòng thoại", "JARVIS đã ngắt kết nối khỏi phòng thoại hiện tại.", uiColorPrimary, nil, "")
			c.sendInteractionCard(s, ic, embed, false, deferred, uiActionRow(
				uiButton("ui:vc:join", "Tham gia lại phòng thoại", discordgo.SuccessButton),
			))
		} else {
			embed := uiEmbed("🎙️ Không ở trong phòng thoại", "JARVIS hiện chưa kết nối vào phòng thoại nào.", uiColorPrimary, nil, "")
			c.sendInteractionCard(s, ic, embed, true, false, uiActionRow(
				uiButton("ui:vc:join", "Tham gia phòng thoại", discordgo.PrimaryButton),
			))
		}
	}
}

func (c *DiscordChannel) transcriptTargetChannel(fallback string) string {
	if strings.TrimSpace(c.voiceTranscriptChannelID) != "" {
		return strings.TrimSpace(c.voiceTranscriptChannelID)
	}
	return fallback
}

// handleVoiceStateUpdate automatically joins jarvis-voice when an authorized user enters
// and cleanly leaves when the user exits, mirroring conversations into #jarvis-transcript.
func (c *DiscordChannel) handleVoiceStateUpdate(s *discordgo.Session, vsu *discordgo.VoiceStateUpdate) {
	if vsu == nil || vsu.GuildID == "" || c.autoVoiceChannelID == "" {
		return
	}
	if vsu.UserID == "" || vsu.UserID == c.botUserID {
		return
	}

	sender := bus.SenderInfo{
		Platform:    "discord",
		PlatformID:  vsu.UserID,
		CanonicalID: identity.BuildCanonicalID("discord", vsu.UserID),
	}
	if !c.IsAllowedSender(sender) {
		return
	}

	targetChat := c.transcriptTargetChannel(vsu.ChannelID)

	// User joined the dedicated jarvis-voice channel
	if vsu.ChannelID == c.autoVoiceChannelID {
		c.voiceMu.Lock()
		alreadyActive := c.voiceActiveGuild[vsu.GuildID]
		c.voiceMu.Unlock()
		if alreadyActive {
			return
		}

		logger.InfoCF("discord", "Auto-joining dedicated JARVIS voice channel", map[string]any{
			"guild":      vsu.GuildID,
			"voice_ch":   c.autoVoiceChannelID,
			"transcript": targetChat,
			"user_id":    vsu.UserID,
		})
		vc, err := s.ChannelVoiceJoin(c.ctx, vsu.GuildID, c.autoVoiceChannelID, false, false)
		if err != nil {
			logger.WarnCF("discord", "Auto-join voice channel failed", map[string]any{
				"error": err.Error(),
			})
			return
		}

		c.voiceMu.Lock()
		c.voiceActiveGuild[vsu.GuildID] = true
		c.voiceMu.Unlock()

		go c.receiveVoice(vc, vsu.GuildID, targetChat)
		if live.HasGeminiLiveConfig() {
			_, _ = c.sendChunk(c.ctx, targetChat, fmt.Sprintf("**[JARVIS · Gemini Live]** Phiên thoại realtime (`%s`) đã sẵn sàng trong `jarvis-voice`. Bạn có thể nói chuyện trực tiếp ngay bây giờ!", live.EffectiveVoice()), "")
		} else {
			_, _ = c.sendChunk(c.ctx, targetChat, "**[JARVIS · Voice]** Phiên thoại realtime đã bắt đầu (tự động kết nối vào `jarvis-voice`). Bạn có thể nói chuyện trực tiếp ngay bây giờ!", "")
			c.maybeStartTTS(targetChat, "Chào Stephen, JARVIS đã kết nối và sẵn sàng.", false)
		}
		return
	}

	// User left jarvis-voice (or switched to another channel)
	if vsu.BeforeUpdate != nil && vsu.BeforeUpdate.ChannelID == c.autoVoiceChannelID && vsu.ChannelID != c.autoVoiceChannelID {
		stillOccupied := false
		if guild, err := s.State.Guild(vsu.GuildID); err == nil && guild != nil {
			for _, st := range guild.VoiceStates {
				if st.ChannelID == c.autoVoiceChannelID && st.UserID != c.botUserID {
					stillOccupied = true
					break
				}
			}
		}
		if stillOccupied {
			return
		}
		c.stopLiveSession(vsu.GuildID)
		vc, exists := s.VoiceConnections[vsu.GuildID]
		if exists && vc != nil {
			_ = vc.Disconnect(c.ctx)
		}
		c.voiceMu.Lock()
		delete(c.voiceActiveGuild, vsu.GuildID)
		c.voiceMu.Unlock()
		_, _ = c.sendChunk(c.ctx, targetChat, "**[JARVIS · Voice]** Đã kết thúc phiên thoại realtime và rời khỏi `jarvis-voice`.", "")
	}
}

func VoiceReceiveActive(vc *discordgo.VoiceConnection) bool {
	return vc != nil && vc.OpusRecv != nil
}

func streamOggOpusToDiscord(ctx context.Context, vc *discordgo.VoiceConnection, r io.Reader) (retErr error) {
	// Recover from panic if vc.OpusSend is closed mid-send (e.g. on disconnect)
	defer func() {
		if rec := recover(); rec != nil {
			retErr = fmt.Errorf("voice connection closed during playback")
			logger.RecoverPanicNoExit(rec)
		}
	}()

	// Wait for the speaking transition to register
	vc.Speaking(true)
	defer vc.Speaking(false)

	return audio.DecodeOggOpus(r, func(frame []byte) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case vc.OpusSend <- frame:
			return nil
		}
	})
}

func (c *DiscordChannel) receiveVoice(vc *discordgo.VoiceConnection, guildID string, chatID string) {
	logger.InfoCF("discord", "Started listening for voice", map[string]any{"guild": guildID})

	vc.AddHandler(func(_ *discordgo.VoiceConnection, vs *discordgo.VoiceSpeakingUpdate) {
		if vs == nil {
			return
		}
		c.setVoiceUserID(guildID, uint32(vs.SSRC), vs.UserID)
	})

	defer func() {
		c.stopLiveSession(guildID)
		c.voiceMu.Lock()
		delete(c.voiceSSRC, guildID)
		delete(c.voiceActiveGuild, guildID)
		c.voiceMu.Unlock()
	}()

	var liveSess *live.Session
	if live.HasGeminiLiveConfig() {
		liveSess = c.tryStartGeminiLiveSession(vc, guildID, chatID)
	}

	go func(ctx context.Context, vc *discordgo.VoiceConnection) {
		// Recover from potential panics if OpusSend is closed mid-send.
		defer func() {
			if rec := recover(); rec != nil {
				logger.WarnCF("discord", "Recovered from panic while sending wake-up frames", map[string]any{
					"error": rec,
					"guild": guildID,
				})
			}
		}()

		// If the voice connection or OpusSend are not available, nothing to do.
		if vc == nil || vc.OpusSend == nil {
			return
		}

		time.Sleep(250 * time.Millisecond) // Wait a bit for connection to settle

		// Abort if the context has already been canceled.
		select {
		case <-ctx.Done():
			return
		default:
		}

		vc.Speaking(true)
		defer vc.Speaking(false)

		silenceFrame := []byte{0xF8, 0xFF, 0xFE}
		for i := 0; i < 5; i++ {
			select {
			case <-ctx.Done():
				return
			case vc.OpusSend <- silenceFrame:
			}
			time.Sleep(20 * time.Millisecond)
		}

		logger.DebugCF("discord", "Sent wake-up silence frames", map[string]any{"guild": guildID})
	}(c.ctx, vc)
	sessionID := fmt.Sprintf("discord_vc_%s", guildID)

	c.bus.PublishVoiceControl(c.ctx, bus.VoiceControl{
		SessionID: sessionID,
		Type:      "state",
		Action:    "listening",
	})

	var sequence uint64 = 0
	var interruptCount int
	var lastInterruptAt time.Time

	for {
		select {
		case <-c.ctx.Done():
			return
		case p, ok := <-vc.OpusRecv:
			if !ok {
				logger.InfoCF("discord", "Voice channel closed", map[string]any{"guild": guildID})
				// Cancel any TTS that may still be playing
				c.ttsMu.Lock()
				if c.cancelTTS != nil {
					c.cancelTTS()
					c.cancelTTS = nil
				}
				c.ttsMu.Unlock()
				return
			}

			if p == nil {
				logger.DebugCF("discord", "Received nil Opus packet", nil)
				continue
			}

			if len(p.Opus) == 0 {
				logger.DebugCF("discord", "Received empty Opus packet", map[string]any{
					"seq":  p.Sequence,
					"ssrc": p.SSRC,
				})
				continue
			}

			logger.DebugCF("discord", "Received Opus packet", map[string]any{
				"seq":  p.Sequence,
				"len":  len(p.Opus),
				"ssrc": p.SSRC,
			})
			// Interruption detection: ignore DTX/silence frames (<= 12 bytes),
			// enforce a 450ms grace period after TTS starts, and require >= 8 speech packets within 400ms.
			if len(p.Opus) > 12 {
				now := time.Now()
				if now.Sub(lastInterruptAt) > 400*time.Millisecond {
					interruptCount = 0
				}
				interruptCount++
				lastInterruptAt = now

				if interruptCount >= 8 {
					c.ttsMu.Lock()
					if c.cancelTTS != nil && (c.ttsStartedAt.IsZero() || now.Sub(c.ttsStartedAt) >= 450*time.Millisecond) {
						c.cancelTTS()
						c.cancelTTS = nil
						logger.InfoCF("discord", "TTS interrupted by user voice", nil)
					}
					c.ttsMu.Unlock()
					interruptCount = 0
				}
			}

			userID := c.voiceUserID(guildID, p.SSRC)
			if userID == "" {
				logger.DebugCF("discord", "Dropping voice packet without user mapping", map[string]any{
					"ssrc":  p.SSRC,
					"guild": guildID,
				})
				continue
			}

			sender := bus.SenderInfo{
				Platform:    "discord",
				PlatformID:  userID,
				CanonicalID: identity.BuildCanonicalID("discord", userID),
			}
			if !c.IsAllowedSender(sender) {
				logger.DebugCF("discord", "Voice packet rejected by allowlist", map[string]any{
					"user_id": userID,
					"guild":   guildID,
				})
				continue
			}

			c.setVoiceUserID(guildID, 0, userID)

			sequence++

			if liveSess != nil {
				c.voiceMu.RLock()
				stillActive := c.liveSessions[guildID] == liveSess
				c.voiceMu.RUnlock()
				if !stillActive {
					liveSess = nil
				} else if err := liveSess.PushOpus(uint16(p.Sequence), p.Timestamp, p.Opus); err != nil {
					logger.DebugCF("voice-live", "PushOpus failed; falling back to ASR/TTS", map[string]any{"error": err.Error()})
					c.stopLiveSession(guildID)
					liveSess = nil
				} else {
					continue
				}
			}

			chunk := bus.AudioChunk{
				SessionID:  sessionID,
				SpeakerID:  userID,
				ChatID:     chatID,
				Channel:    "discord",
				Sequence:   sequence,
				Timestamp:  p.Timestamp,
				SampleRate: 48000,
				Channels:   2,
				Format:     "opus",
				Data:       p.Opus,
			}

			// Pass the parent context directly; the bus applies its own
			// audio drop budget internally.
			// A 100ms caller-level timeout would fire before the bus's
			// backpressure handling, masking drop counters and events.
			err := c.bus.PublishAudioChunk(c.ctx, chunk)
			if err != nil {
				logger.ErrorCF("discord", "Failed to publish audio chunk", map[string]any{
					"guild":     guildID,
					"sessionID": sessionID,
					"sequence":  sequence,
					"error":     err.Error(),
				})
			}
		}
	}
}

func (c *DiscordChannel) stopLiveSession(guildID string) {
	c.voiceMu.Lock()
	ls := c.liveSessions[guildID]
	delete(c.liveSessions, guildID)
	c.voiceMu.Unlock()
	if ls != nil {
		ls.Close()
	}
}

func (c *DiscordChannel) tryStartGeminiLiveSession(vc *discordgo.VoiceConnection, guildID, chatID string) *live.Session {
	apiKey := live.LoadGeminiAPIKey()
	if apiKey == "" {
		return nil
	}

	nick := c.botDisplayName(guildID)
	var sess *live.Session
	sess = live.NewSession(live.SessionConfig{
		VoiceConn: vc,
		APIKey:    apiKey,
		Model:     live.EffectiveModel(),
		Voice:     live.EffectiveVoice(),
		ActionExecutor: func(ctx context.Context, req, spokenSecret string) (string, error) {
			c.statusMu.RLock()
			execFn := c.liveActionExec
			c.statusMu.RUnlock()
			if execFn == nil {
				return "", fmt.Errorf("agent action executor unavailable")
			}
			fullReq := strings.TrimSpace(req)
			if strings.TrimSpace(spokenSecret) != "" {
				fullReq = fmt.Sprintf("[VOICE PIN/OTP=%s]\n%s", strings.TrimSpace(spokenSecret), fullReq)
			}
			speakerID := c.voiceUserID(guildID, 0)
			if speakerID == "" {
				speakerID = "voice-owner"
			}
			return execFn(ctx, chatID, speakerID, fullReq)
		},
		OnTranscript: func(role, text string) {
			if chatID == "" || strings.TrimSpace(text) == "" {
				return
			}
			safe := redactDiscordSecretEcho(live.RedactLiveSecrets(strings.TrimSpace(text)))
			prefix := fmt.Sprintf("**[Stephen · Voice]:** %s", safe)
			if role == "assistant" {
				prefix = fmt.Sprintf("**[%s · Voice]:** %s", nick, safe)
			}
			outCtx := bus.NewOutboundContext("discord", chatID, "")
			outCtx.Raw = map[string]string{"message_kind": "voice_transcript"}
			_ = c.bus.PublishOutbound(c.ctx, bus.OutboundMessage{
				Context: outCtx,
				Content: prefix,
			})
		},
		OnDisconnect: func(err error) {
			c.voiceMu.Lock()
			if c.liveSessions[guildID] == sess {
				delete(c.liveSessions, guildID)
			}
			c.voiceMu.Unlock()
			if err != nil {
				logger.WarnCF("voice-live", "Gemini Live disconnected; fallback ASR/TTS remains available", map[string]any{
					"guild": guildID,
					"error": err.Error(),
				})
			}
		},
	})

	if err := sess.Start(c.ctx); err != nil {
		logger.WarnCF("voice-live", "Failed to start Gemini Live session; falling back to Groq Whisper + Edge-TTS", map[string]any{
			"guild": guildID,
			"error": err.Error(),
		})
		sess.Close()
		return nil
	}

	c.voiceMu.Lock()
	if old := c.liveSessions[guildID]; old != nil {
		old.Close()
	}
	c.liveSessions[guildID] = sess
	c.voiceMu.Unlock()

	_ = sess.Greet("Chào Stephen đúng 1 câu tiếng Việt ngắn gọn tự nhiên rằng JARVIS đã kết nối phòng thoại.")
	return sess
}
