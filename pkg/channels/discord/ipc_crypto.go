package discord

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"time"
)

const (
	fxzEncHeader    = "X-FXZ-Encrypted"
	fxzEncValue     = "aes-256-gcm-v1"
	fxzEncMediaType = "application/vnd.fxz-enc+json"
)

type fxzIPCEnvelope struct {
	Version int    `json:"v"`
	TS      int64  `json:"ts"`
	Nonce   string `json:"n"`
	Cipher  string `json:"ct"`
}

func loadFXZIPCKey() ([]byte, bool) {
	path := strings.TrimSpace(os.Getenv("FXZ_IPC_KEY_FILE"))
	if path == "" {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, false
	}
	if decoded, err := hex.DecodeString(trimmed); err == nil && len(decoded) == 32 {
		return decoded, true
	}
	sum := sha256.Sum256([]byte(trimmed))
	return sum[:], true
}

func sealFXZIPC(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ts := time.Now().Unix()
	aad := []byte(fmt.Sprintf("fxz-ipc-v1:%d", ts))
	ct := gcm.Seal(nil, nonce, plaintext, aad)
	return json.Marshal(fxzIPCEnvelope{
		Version: 1,
		TS:      ts,
		Nonce:   base64.StdEncoding.EncodeToString(nonce),
		Cipher:  base64.StdEncoding.EncodeToString(ct),
	})
}

func openFXZIPC(key, raw []byte) ([]byte, error) {
	var env fxzIPCEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	if env.Version != 1 {
		return nil, fmt.Errorf("unsupported ipc envelope version %d", env.Version)
	}
	if math.Abs(float64(time.Now().Unix()-env.TS)) > 90 {
		return nil, errors.New("ipc envelope expired")
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, err
	}
	ct, err := base64.StdEncoding.DecodeString(env.Cipher)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, errors.New("invalid nonce size")
	}
	aad := []byte(fmt.Sprintf("fxz-ipc-v1:%d", env.TS))
	return gcm.Open(nil, nonce, ct, aad)
}
