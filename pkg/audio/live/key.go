package live

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"regexp"
	"strings"
)

const (
	DefaultGeminiLiveModel = "models/gemini-2.5-flash-native-audio-latest"
	DefaultGeminiLiveVoice = "Charon"
	atRestAAD              = "fxz-atrest-v1"
)

var (
	liveDigitPINRe = regexp.MustCompile(`(?i)(\b(?:mã\s*pin|ma\s*pin|pin|otp|mật\s*khẩu)\b[^\n\d]{0,32})(\d[\s.,-]*){4,8}`)
	liveSpokenRe   = regexp.MustCompile(`(?i)((?:không|khong|linh|một|mot|mốt|hai|ba|bốn|bon|tư|tu|năm|nam|lăm|lam|nhăm|sáu|sau|bảy|bay|bẩy|tám|tam|chín|chin|zero|one|two|three|four|five|six|seven|eight|nine)\s+){4,}(?:không|khong|linh|một|mot|mốt|hai|ba|bốn|bon|tư|tu|năm|nam|lăm|lam|nhăm|sáu|sau|bảy|bay|bẩy|tám|tam|chín|chin|zero|one|two|three|four|five|six|seven|eight|nine)\b`)
	liveSecretRe   = regexp.MustCompile(`(AQ\.Ab8[A-Za-z0-9_-]{8,}|gsk_[A-Za-z0-9]{12,}|sk-[A-Za-z0-9_-]{16,}|ghp_[A-Za-z0-9]{12,}|gho_[A-Za-z0-9]{12,}|GOCSPX-[A-Za-z0-9_-]{8,}|ATATT3[A-Za-z0-9_=:-]{12,})`)
)

// LoadGeminiAPIKey resolves the Gemini API key from encrypted storage (GEMINI_API_KEY_ENC_FILE + FXZ_IPC_KEY_FILE)
// or falls back to GEMINI_API_KEY env var. Plaintext keys are never written to disk by Harness.
func LoadGeminiAPIKey() string {
	encPath := strings.TrimSpace(os.Getenv("GEMINI_API_KEY_ENC_FILE"))
	ipcKeyPath := strings.TrimSpace(os.Getenv("FXZ_IPC_KEY_FILE"))
	if encPath != "" && ipcKeyPath != "" {
		if k := DecryptAtRestFile(ipcKeyPath, encPath); k != "" {
			return k
		}
	}
	return strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
}

// HasGeminiLiveConfig returns true when a Gemini API key is configured for Live API WebSocket sessions.
func HasGeminiLiveConfig() bool {
	return LoadGeminiAPIKey() != ""
}

// EffectiveModel returns GEMINI_LIVE_MODEL or the economical native audio model default.
func EffectiveModel() string {
	if m := strings.TrimSpace(os.Getenv("GEMINI_LIVE_MODEL")); m != "" {
		return m
	}
	return DefaultGeminiLiveModel
}

// EffectiveVoice returns GEMINI_LIVE_VOICE or the deep JARVIS-style default voice (Charon).
func EffectiveVoice() string {
	if v := strings.TrimSpace(os.Getenv("GEMINI_LIVE_VOICE")); v != "" {
		return v
	}
	return DefaultGeminiLiveVoice
}

// DecryptAtRestFile decrypts an AES-256-GCM at-rest secret blob sealed with AAD "fxz-atrest-v1".
func DecryptAtRestFile(ipcKeyPath, encPath string) string {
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
	pt, err := gcm.Open(nil, blob[:ns], blob[ns:], []byte(atRestAAD))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(pt))
}

// RedactLiveSecrets masks numeric or spoken PIN/OTP codes and API tokens before mirroring transcripts to Discord.
func RedactLiveSecrets(text string) string {
	out := liveSecretRe.ReplaceAllString(text, "[REDACTED]")
	out = liveDigitPINRe.ReplaceAllString(out, "${1}******")
	out = liveSpokenRe.ReplaceAllString(out, "******")
	return out
}
