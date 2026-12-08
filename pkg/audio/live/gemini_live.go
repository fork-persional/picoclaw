package live

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sipeed/picoclaw/pkg/logger"
)

const (
	defaultGeminiLiveWSBase = "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
	defaultLiveSystemPrompt = "Bạn là Chronos (FXZ harness), trợ lý ảo JARVIS tiếng Việt điều khiển homeserver310306 của Stephen. Nói chuyện tự nhiên, súc tích, thân thiện giọng nam trầm. Mọi yêu cầu kiểm tra/điều khiển VPS, Docker, systemd, WaveLink, YouTube, MemoStack, NodePilot, Jira, Lark, Gmail, Calendar, GitHub, 9Router, quản trị Discord, hoặc xác thực mã PIN 6 số / OTP Gmail PHẢI gọi tool `harness_execute_action` để thực hiện thật (nếu Stephen đọc PIN/OTP bằng chữ như 'ba một không ba không sáu', truyền vào `spoken_pin_or_otp`). TUYỆT ĐỐI KHÔNG đọc lại hay tiết lộ mã PIN/OTP/API key ra lời nói!"
)

// ActionExecutor runs a natural-language action inside PicoClaw's full AgentLoop + 82 MCP tools.
type ActionExecutor func(ctx context.Context, request, spokenSecret string) (string, error)

// ClientConfig configures a Gemini Live API WebSocket session.
type ClientConfig struct {
	APIKey            string
	WSURL             string // optional override (e.g., for tests)
	Model             string
	Voice             string
	SystemInstruction string
	ActionExecutor    ActionExecutor
	OnAudioPCM24k     func(pcm []byte)
	OnTranscript      func(role, text string)
	OnInterrupted     func()
	OnDisconnect      func(err error)
}

// Client manages a persistent bidirectional WebSocket connection to Gemini Live BidiGenerateContent.
type Client struct {
	cfg     ClientConfig
	dialer  *websocket.Dialer
	conn    *websocket.Conn
	writeMu sync.Mutex

	stateMu     sync.Mutex
	closed      bool
	setupDone   chan struct{}
	setupErr    error
	setupOnce   sync.Once
	inBuf       strings.Builder
	outBuf      strings.Builder
	lastRole    string
	activeTools sync.WaitGroup
}

// NewClient creates a Gemini Live WebSocket client with sensible defaults.
func NewClient(cfg ClientConfig) *Client {
	if strings.TrimSpace(cfg.Model) == "" {
		cfg.Model = EffectiveModel()
	}
	if strings.TrimSpace(cfg.Voice) == "" {
		cfg.Voice = EffectiveVoice()
	}
	if strings.TrimSpace(cfg.SystemInstruction) == "" {
		cfg.SystemInstruction = defaultLiveSystemPrompt
	}
	return &Client{
		cfg:       cfg,
		dialer:    &websocket.Dialer{HandshakeTimeout: 12 * time.Second},
		setupDone: make(chan struct{}),
	}
}

func (c *Client) resolvedWSURL() string {
	if strings.TrimSpace(c.cfg.WSURL) != "" {
		return strings.TrimSpace(c.cfg.WSURL)
	}
	u, _ := url.Parse(defaultGeminiLiveWSBase)
	q := u.Query()
	q.Set("key", strings.TrimSpace(c.cfg.APIKey))
	u.RawQuery = q.Encode()
	return u.String()
}

// BuildSetupPayload builds the initial BidiGenerateContent setup JSON message.
func (c *Client) BuildSetupPayload() map[string]any {
	model := strings.TrimSpace(c.cfg.Model)
	if !strings.HasPrefix(model, "models/") {
		model = "models/" + model
	}
	setup := map[string]any{
		"model": model,
		"generationConfig": map[string]any{
			"responseModalities": []string{"AUDIO"},
			"speechConfig": map[string]any{
				"voiceConfig": map[string]any{
					"prebuiltVoiceConfig": map[string]any{
						"voiceName": c.cfg.Voice,
					},
				},
			},
		},
		"systemInstruction": map[string]any{
			"parts": []map[string]any{
				{"text": c.cfg.SystemInstruction},
			},
		},
		"inputAudioTranscription":  map[string]any{},
		"outputAudioTranscription": map[string]any{},
	}

	if c.cfg.ActionExecutor != nil {
		setup["tools"] = []map[string]any{
			{
				"functionDeclarations": []map[string]any{
					{
						"name":        "harness_execute_action",
						"description": "Execute any real VPS, systemd, Docker, NodePilot, WaveLink, YouTube, MemoStack, Gmail, Calendar, Jira, Lark, GitHub, 9Router, Discord Admin, web search, or PIN/OTP security action via FXZ harness.",
						"parameters": map[string]any{
							"type":     "OBJECT",
							"required": []string{"request"},
							"properties": map[string]any{
								"request": map[string]any{
									"type":        "STRING",
									"description": "Clear natural-language command or question for FXZ harness.",
								},
								"spoken_pin_or_otp": map[string]any{
									"type":        "STRING",
									"description": "Optional 6-digit PIN or Gmail OTP spoken by user.",
								},
							},
						},
					},
				},
			},
		}
	}

	return map[string]any{"setup": setup}
}

// Connect opens the WebSocket, sends the setup configuration, waits for setupComplete, and starts the read loop.
func (c *Client) Connect(ctx context.Context) error {
	if strings.TrimSpace(c.cfg.APIKey) == "" && strings.TrimSpace(c.cfg.WSURL) == "" {
		return errors.New("gemini live: missing API key")
	}
	dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
	conn, resp, err := c.dialer.DialContext(dialCtx, c.resolvedWSURL(), nil)
	dialCancel()
	if err != nil {
		if resp != nil {
			return fmt.Errorf("gemini live dial status=%d: %w", resp.StatusCode, err)
		}
		return fmt.Errorf("gemini live dial: %w", err)
	}

	c.stateMu.Lock()
	if c.closed {
		c.stateMu.Unlock()
		_ = conn.Close()
		return errors.New("gemini live client closed")
	}
	c.conn = conn
	c.stateMu.Unlock()

	if err := c.writeJSON(c.BuildSetupPayload()); err != nil {
		_ = conn.Close()
		return fmt.Errorf("gemini live write setup: %w", err)
	}

	go c.readLoop(ctx, conn)

	setupTimer := time.NewTimer(12 * time.Second)
	defer setupTimer.Stop()
	select {
	case <-c.setupDone:
		if c.setupErr != nil {
			_ = c.Close()
			return c.setupErr
		}
		return nil
	case <-setupTimer.C:
		_ = c.Close()
		return errors.New("gemini live setup timeout waiting for setupComplete")
	case <-ctx.Done():
		_ = c.Close()
		return ctx.Err()
	}
}

// SendPCM16k streams a 16-bit little-endian 16kHz mono PCM chunk to Gemini Live.
func (c *Client) SendPCM16k(pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}
	payload := map[string]any{
		"realtimeInput": map[string]any{
			"mediaChunks": []map[string]any{
				{
					"mimeType": "audio/pcm;rate=16000",
					"data":     base64.StdEncoding.EncodeToString(pcm),
				},
			},
		},
	}
	return c.writeJSON(payload)
}

// SendTextTurn sends a short system/user text prompt over the live session (e.g., initial greeting trigger).
func (c *Client) SendTextTurn(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	payload := map[string]any{
		"clientContent": map[string]any{
			"turns": []map[string]any{
				{
					"role": "user",
					"parts": []map[string]any{
						{"text": text},
					},
				},
			},
			"turnComplete": true,
		},
	}
	return c.writeJSON(payload)
}

func (c *Client) writeJSON(v any) error {
	c.stateMu.Lock()
	conn := c.conn
	closed := c.closed
	c.stateMu.Unlock()
	if closed || conn == nil {
		return errors.New("gemini live connection not open")
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return conn.WriteJSON(v)
}

// Close closes the WebSocket connection and flushes any pending transcript buffers.
func (c *Client) Close() error {
	c.stateMu.Lock()
	if c.closed {
		c.stateMu.Unlock()
		return nil
	}
	c.closed = true
	conn := c.conn
	c.conn = nil
	c.stateMu.Unlock()

	c.flushTranscripts("")
	c.finishSetup(errors.New("gemini live closed before setupComplete"))

	if conn != nil {
		c.writeMu.Lock()
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye"), time.Now().Add(time.Second))
		c.writeMu.Unlock()
		return conn.Close()
	}
	return nil
}

func (c *Client) finishSetup(err error) {
	c.setupOnce.Do(func() {
		c.setupErr = err
		close(c.setupDone)
	})
}

type serverEnvelope struct {
	SetupComplete json.RawMessage `json:"setupComplete"`
	ServerContent *serverContent  `json:"serverContent"`
	ToolCall      *liveToolCall   `json:"toolCall"`
	GoAway        *struct {
		TimeLeft string `json:"timeLeft"`
	} `json:"goAway"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

type serverContent struct {
	Interrupted        bool `json:"interrupted"`
	TurnComplete       bool `json:"turnComplete"`
	GenerationComplete bool `json:"generationComplete"`
	InputTranscription *struct {
		Text string `json:"text"`
	} `json:"inputTranscription"`
	OutputTranscription *struct {
		Text string `json:"text"`
	} `json:"outputTranscription"`
	ModelTurn *struct {
		Parts []struct {
			Text       string `json:"text"`
			InlineData *struct {
				MimeType string `json:"mimeType"`
				Data     string `json:"data"`
			} `json:"inlineData"`
		} `json:"parts"`
	} `json:"modelTurn"`
}

type liveToolCall struct {
	FunctionCalls []struct {
		ID   string         `json:"id"`
		Name string         `json:"name"`
		Args map[string]any `json:"args"`
	} `json:"functionCalls"`
}

func (c *Client) readLoop(ctx context.Context, conn *websocket.Conn) {
	var disconnectErr error
	defer func() {
		c.flushTranscripts("")
		c.finishSetup(disconnectErr)
		if c.cfg.OnDisconnect != nil {
			c.stateMu.Lock()
			wasClosed := c.closed
			c.stateMu.Unlock()
			if !wasClosed {
				c.cfg.OnDisconnect(disconnectErr)
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			disconnectErr = ctx.Err()
			return
		default:
		}

		_, msgBytes, err := conn.ReadMessage()
		if err != nil {
			disconnectErr = err
			return
		}

		var env serverEnvelope
		if err := json.Unmarshal(msgBytes, &env); err != nil {
			logger.WarnCF("voice-live", "Failed to decode Gemini Live frame", map[string]any{"error": err.Error()})
			continue
		}

		if env.Error != nil {
			err := fmt.Errorf("gemini live error %d (%s): %s", env.Error.Code, env.Error.Status, env.Error.Message)
			disconnectErr = err
			c.finishSetup(err)
			return
		}
		if len(env.SetupComplete) > 0 {
			c.finishSetup(nil)
		}
		if env.GoAway != nil {
			logger.InfoCF("voice-live", "Gemini Live goAway received", map[string]any{"time_left": env.GoAway.TimeLeft})
		}
		if env.ToolCall != nil && len(env.ToolCall.FunctionCalls) > 0 {
			for _, fc := range env.ToolCall.FunctionCalls {
				c.handleFunctionCall(ctx, fc.ID, fc.Name, fc.Args)
			}
		}
		if env.ServerContent != nil {
			c.handleServerContent(env.ServerContent)
		}
	}
}

func (c *Client) handleServerContent(sc *serverContent) {
	if sc.Interrupted {
		c.flushTranscripts("")
		if c.cfg.OnInterrupted != nil {
			c.cfg.OnInterrupted()
		}
	}

	if sc.InputTranscription != nil && sc.InputTranscription.Text != "" {
		c.appendTranscript("user", sc.InputTranscription.Text)
	}
	if sc.OutputTranscription != nil && sc.OutputTranscription.Text != "" {
		c.appendTranscript("assistant", sc.OutputTranscription.Text)
	}

	if sc.ModelTurn != nil {
		for _, part := range sc.ModelTurn.Parts {
			if part.InlineData != nil && part.InlineData.Data != "" &&
				strings.Contains(strings.ToLower(part.InlineData.MimeType), "audio/pcm") {
				pcm, err := base64.StdEncoding.DecodeString(part.InlineData.Data)
				if err == nil && len(pcm) > 0 && c.cfg.OnAudioPCM24k != nil {
					c.cfg.OnAudioPCM24k(pcm)
				}
			}
		}
	}

	if sc.TurnComplete || sc.GenerationComplete {
		c.flushTranscripts("")
	}
}

func (c *Client) appendTranscript(role, delta string) {
	c.stateMu.Lock()
	var flushRole, flushText string
	if c.lastRole != "" && c.lastRole != role {
		flushRole = c.lastRole
		if flushRole == "user" {
			flushText = strings.TrimSpace(c.inBuf.String())
			c.inBuf.Reset()
		} else {
			flushText = strings.TrimSpace(c.outBuf.String())
			c.outBuf.Reset()
		}
	}
	c.lastRole = role
	if role == "user" {
		c.inBuf.WriteString(delta)
	} else {
		c.outBuf.WriteString(delta)
	}
	c.stateMu.Unlock()

	if flushText != "" && c.cfg.OnTranscript != nil {
		c.cfg.OnTranscript(flushRole, RedactLiveSecrets(flushText))
	}
}

func (c *Client) flushTranscripts(onlyRole string) {
	c.stateMu.Lock()
	var userText, assistantText string
	if onlyRole == "" || onlyRole == "user" {
		userText = strings.TrimSpace(c.inBuf.String())
		c.inBuf.Reset()
	}
	if onlyRole == "" || onlyRole == "assistant" {
		assistantText = strings.TrimSpace(c.outBuf.String())
		c.outBuf.Reset()
	}
	if onlyRole == "" {
		c.lastRole = ""
	}
	c.stateMu.Unlock()

	if c.cfg.OnTranscript == nil {
		return
	}
	if userText != "" {
		c.cfg.OnTranscript("user", RedactLiveSecrets(userText))
	}
	if assistantText != "" {
		c.cfg.OnTranscript("assistant", RedactLiveSecrets(assistantText))
	}
}

func (c *Client) handleFunctionCall(ctx context.Context, callID, name string, args map[string]any) {
	c.activeTools.Add(1)
	go func() {
		defer c.activeTools.Done()

		reqText, _ := args["request"].(string)
		spokenSecret, _ := args["spoken_pin_or_otp"].(string)

		var out map[string]any
		if c.cfg.ActionExecutor == nil {
			out = map[string]any{"error": "action executor not configured"}
		} else {
			execCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			res, err := c.cfg.ActionExecutor(execCtx, reqText, spokenSecret)
			cancel()
			if err != nil {
				out = map[string]any{"error": err.Error()}
			} else {
				out = map[string]any{"result": RedactLiveSecrets(res)}
			}
		}

		respPayload := map[string]any{
			"toolResponse": map[string]any{
				"functionResponses": []map[string]any{
					{
						"id":       callID,
						"name":     name,
						"response": out,
					},
				},
			},
		}
		if err := c.writeJSON(respPayload); err != nil {
			logger.WarnCF("voice-live", "Failed to send toolResponse to Gemini Live", map[string]any{
				"call_id": callID,
				"error":   err.Error(),
			})
		}
	}()
}
