package asr

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"github.com/sipeed/picoclaw/pkg/logger"
)

// ChainTranscriber tries transcribers in order (e.g., Groq Whisper first, then Gemini multimodal audio fallback).
type ChainTranscriber struct {
	chain []Transcriber
}

func NewChainTranscriber(transcribers ...Transcriber) Transcriber {
	var valid []Transcriber
	for _, t := range transcribers {
		if t != nil {
			valid = append(valid, t)
		}
	}
	if len(valid) == 0 {
		return nil
	}
	if len(valid) == 1 {
		return valid[0]
	}
	return &ChainTranscriber{chain: valid}
}

func (c *ChainTranscriber) Name() string {
	names := make([]string, 0, len(c.chain))
	for _, t := range c.chain {
		names = append(names, t.Name())
	}
	return strings.Join(names, "->")
}

func (c *ChainTranscriber) Transcribe(ctx context.Context, audioFilePath string) (*TranscriptionResponse, error) {
	var lastErr error
	for _, t := range c.chain {
		res, err := t.Transcribe(ctx, audioFilePath)
		if err == nil && res != nil && strings.TrimSpace(res.Text) != "" {
			return res, nil
		}
		if err != nil {
			lastErr = err
			logger.WarnCF("voice", "Transcriber failed, trying next fallback", map[string]any{
				"provider": t.Name(),
				"error":    err.Error(),
			})
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("all transcribers returned empty transcript")
}

// dynamicGroqTranscriber checks GROQ_API_KEY env, encrypted GROQ_API_KEY_ENC_FILE, or GROQ_API_KEY_FILE
// on each call so keys added via Discord take effect immediately without plaintext secrets on disk.
type dynamicGroqTranscriber struct {
	keyFile    string
	encKeyFile string
	ipcKeyFile string
	model      string
}

func (d *dynamicGroqTranscriber) Name() string { return "groq-whisper" }

func (d *dynamicGroqTranscriber) resolveKey() string {
	if k := strings.TrimSpace(os.Getenv("GROQ_API_KEY")); k != "" {
		return k
	}
	if d.encKeyFile != "" && d.ipcKeyFile != "" {
		if k := decryptAtRestKey(d.ipcKeyFile, d.encKeyFile); k != "" {
			return k
		}
	}
	if d.keyFile != "" {
		if raw, err := os.ReadFile(d.keyFile); err == nil {
			if k := strings.TrimSpace(string(raw)); k != "" {
				return k
			}
		}
	}
	return ""
}

func decryptAtRestKey(ipcKeyPath, encPath string) string {
	rawKey, err := os.ReadFile(ipcKeyPath)
	if err != nil {
		return ""
	}
	trimmed := strings.TrimSpace(string(rawKey))
	var key []byte
	if dec, err := hex.DecodeString(trimmed); err == nil && len(dec) == 32 {
		key = dec
	} else {
		sum := sha256.Sum256([]byte(trimmed))
		key = sum[:]
	}
	blob, err := os.ReadFile(encPath)
	if err != nil {
		return ""
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return ""
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return ""
	}
	ns := gcm.NonceSize()
	if len(blob) < ns+gcm.Overhead() {
		return ""
	}
	pt, err := gcm.Open(nil, blob[:ns], blob[ns:], []byte("fxz-atrest-v1"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(pt))
}

func (d *dynamicGroqTranscriber) Transcribe(ctx context.Context, audioFilePath string) (*TranscriptionResponse, error) {
	key := d.resolveKey()
	if key == "" {
		return nil, fmt.Errorf("groq api key not configured")
	}
	return NewGroqTranscriber(key, d.model).Transcribe(ctx, audioFilePath)
}

// envGroqTranscriber returns a dynamic Groq Whisper transcriber when GROQ_API_KEY, GROQ_API_KEY_ENC_FILE, or GROQ_API_KEY_FILE is configured.
func envGroqTranscriber() Transcriber {
	keyFile := strings.TrimSpace(os.Getenv("GROQ_API_KEY_FILE"))
	encKeyFile := strings.TrimSpace(os.Getenv("GROQ_API_KEY_ENC_FILE"))
	ipcKeyFile := strings.TrimSpace(os.Getenv("FXZ_IPC_KEY_FILE"))
	if strings.TrimSpace(os.Getenv("GROQ_API_KEY")) == "" && keyFile == "" && encKeyFile == "" {
		return nil
	}
	model := strings.TrimSpace(os.Getenv("GROQ_WHISPER_MODEL"))
	if model == "" {
		model = "whisper-large-v3-turbo"
	}
	return &dynamicGroqTranscriber{
		keyFile:    keyFile,
		encKeyFile: encKeyFile,
		ipcKeyFile: ipcKeyFile,
		model:      model,
	}
}
