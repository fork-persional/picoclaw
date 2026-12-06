package live

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestBuildSetupPayloadAndDefaults(t *testing.T) {
	c := NewClient(ClientConfig{
		APIKey:         "test-key",
		ActionExecutor: func(context.Context, string, string) (string, error) { return "ok", nil },
	})
	payload := c.BuildSetupPayload()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("json.Marshal(setup) error = %v", err)
	}
	s := string(raw)
	if !strings.Contains(s, DefaultGeminiLiveModel) {
		t.Fatalf("setup missing default model %q: %s", DefaultGeminiLiveModel, s)
	}
	if !strings.Contains(s, DefaultGeminiLiveVoice) {
		t.Fatalf("setup missing default voice %q: %s", DefaultGeminiLiveVoice, s)
	}
	if !strings.Contains(s, "harness_execute_action") {
		t.Fatalf("setup missing tool bridge declaration: %s", s)
	}
	if !strings.Contains(s, "inputAudioTranscription") || !strings.Contains(s, "outputAudioTranscription") {
		t.Fatalf("setup missing audio transcription flags: %s", s)
	}
}

func TestRedactLiveSecrets(t *testing.T) {
	cases := []struct {
		in      string
		forbid  string
		wantSub string
	}{
		{"Mã PIN của tôi là 310306 nhé", "310306", "******"},
		{"otp là 654321", "654321", "******"},
		{"pin của anh là ba một không ba không sáu", "ba một", "******"},
		{"key AQ.Ab8FAKE_TEST_TOKEN_000000000000 bị lộ", "AQ.Ab8FAKE_TEST", "[REDACTED]"},
	}
	for _, tc := range cases {
		got := RedactLiveSecrets(tc.in)
		if strings.Contains(got, tc.forbid) {
			t.Errorf("RedactLiveSecrets(%q) leaked %q -> %q", tc.in, tc.forbid, got)
		}
		if !strings.Contains(got, tc.wantSub) {
			t.Errorf("RedactLiveSecrets(%q) = %q, want substring %q", tc.in, got, tc.wantSub)
		}
	}
}

func TestLoadGeminiAPIKeyEncryptedAtRest(t *testing.T) {
	dir := t.TempDir()
	ipcKeyPath := filepath.Join(dir, "ipc.key")
	encKeyPath := filepath.Join(dir, "gemini.key.enc")

	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ipcKeyPath, []byte(hex.EncodeToString(keyBytes)), 0o600); err != nil {
		t.Fatal(err)
	}

	block, err := aes.NewCipher(keyBytes)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	secret := "gemini-secret-test-value"
	sealed := gcm.Seal(nonce, nonce, []byte(secret), []byte(atRestAAD))
	if err := os.WriteFile(encKeyPath, sealed, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("FXZ_IPC_KEY_FILE", ipcKeyPath)
	t.Setenv("GEMINI_API_KEY_ENC_FILE", encKeyPath)

	got := LoadGeminiAPIKey()
	if got != secret {
		t.Fatalf("LoadGeminiAPIKey() = %q, want %q", got, secret)
	}
}

func TestClientWebSocketRoundTripToolCallAudioTranscript(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	gotToolResp := make(chan string, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		// 1. Expect setup message
		var setupMsg map[string]any
		if err := conn.ReadJSON(&setupMsg); err != nil {
			return
		}
		if err := conn.WriteJSON(map[string]any{"setupComplete": map[string]any{}}); err != nil {
			return
		}

		// 2. Send toolCall + serverContent (audio + transcriptions)
		_ = conn.WriteJSON(map[string]any{
			"toolCall": map[string]any{
				"functionCalls": []map[string]any{
					{
						"id":   "call-1",
						"name": "harness_execute_action",
						"args": map[string]any{
							"request":           "kiểm tra RAM VPS",
							"spoken_pin_or_otp": "310306",
						},
					},
				},
			},
		})

		var toolResp map[string]any
		if err := conn.ReadJSON(&toolResp); err == nil {
			raw, _ := json.Marshal(toolResp)
			gotToolResp <- string(raw)
		}

		pcmBytes := []byte{1, 2, 3, 4}
		_ = conn.WriteJSON(map[string]any{
			"serverContent": map[string]any{
				"inputTranscription":  map[string]any{"text": "kiểm tra RAM với mã pin 310306"},
				"outputTranscription": map[string]any{"text": "RAM trống 2500 MB."},
				"modelTurn": map[string]any{
					"parts": []map[string]any{
						{
							"inlineData": map[string]any{
								"mimeType": "audio/pcm;rate=24000",
								"data":     base64.StdEncoding.EncodeToString(pcmBytes),
							},
						},
					},
				},
				"turnComplete": true,
			},
		})
		time.Sleep(150 * time.Millisecond)
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	var mu sync.Mutex
	var transcripts []string
	var pcmLen int

	c := NewClient(ClientConfig{
		WSURL: wsURL,
		ActionExecutor: func(_ context.Context, req, pin string) (string, error) {
			return "RAM_OK:" + req + " PIN=" + pin, nil
		},
		OnTranscript: func(role, text string) {
			mu.Lock()
			transcripts = append(transcripts, role+":"+text)
			mu.Unlock()
		},
		OnAudioPCM24k: func(pcm []byte) {
			mu.Lock()
			pcmLen += len(pcm)
			mu.Unlock()
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer c.Close()

	select {
	case resp := <-gotToolResp:
		if !strings.Contains(resp, "RAM_OK") {
			t.Fatalf("toolResponse missing expected output: %s", resp)
		}
		if strings.Contains(resp, "310306") {
			t.Fatalf("toolResponse leaked PIN: %s", resp)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for toolResponse")
	}

	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	joined := strings.Join(transcripts, " | ")
	gotPCM := pcmLen
	mu.Unlock()
	if gotPCM != 4 {
		t.Fatalf("OnAudioPCM24k bytes = %d, want 4", gotPCM)
	}
	if !strings.Contains(joined, "******") || strings.Contains(joined, "310306") {
		t.Fatalf("transcript redaction failed: %s", joined)
	}
	if !strings.Contains(joined, "assistant:RAM trống 2500 MB.") {
		t.Fatalf("missing assistant transcript: %s", joined)
	}
}
