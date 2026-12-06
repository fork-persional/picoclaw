package tts

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

const defaultEdgeTTSVoice = "vi-VN-NamMinhNeural"

var (
	codeBlockRe  = regexp.MustCompile("(?s)```.*?```")
	inlineCodeRe = regexp.MustCompile("`([^`]*)`")
	mdLinkRe     = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	urlRe        = regexp.MustCompile(`https?://\S+`)
	mdSyntaxRe   = regexp.MustCompile(`[*_~#>|]+`)
)

// EdgeTTSProvider synthesizes natural speech via Microsoft Edge TTS CLI and transcodes to 48kHz stereo Ogg Opus
// (ready for both Discord Voice Channel streaming and Discord voice note attachments) with zero idle RAM.
type EdgeTTSProvider struct {
	voice string
}

// NewEdgeTTSProvider creates a free Edge TTS provider defaulting to Vietnamese male JARVIS voice.
func NewEdgeTTSProvider(voice string) *EdgeTTSProvider {
	v := strings.TrimSpace(voice)
	if len(v) >= len("edge-tts/") && strings.EqualFold(v[:len("edge-tts/")], "edge-tts/") {
		v = strings.TrimSpace(v[len("edge-tts/"):])
	}
	if v == "" || strings.EqualFold(v, "edge-tts") || strings.EqualFold(v, "default") {
		v = defaultEdgeTTSVoice
	}
	return &EdgeTTSProvider{voice: v}
}

func (p *EdgeTTSProvider) Name() string {
	return "edge-tts"
}

func (p *EdgeTTSProvider) AudioFileMeta() (string, string) {
	return ".ogg", "audio/ogg"
}

// CleanTextForSpeech strips markdown formatting, code blocks, and URLs so TTS sounds natural.
func CleanTextForSpeech(text string) string {
	s := codeBlockRe.ReplaceAllString(text, " ")
	s = inlineCodeRe.ReplaceAllString(s, "$1")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = urlRe.ReplaceAllString(s, "")
	s = mdSyntaxRe.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > 900 {
		s = string(runes[:900]) + "..."
	}
	return strings.TrimSpace(s)
}

func (p *EdgeTTSProvider) Synthesize(ctx context.Context, text string) (io.ReadCloser, error) {
	clean := CleanTextForSpeech(text)
	if clean == "" {
		return nil, fmt.Errorf("edge-tts: empty text after markdown cleanup")
	}

	tmpFile, err := os.CreateTemp("", "edgetts-*.txt")
	if err != nil {
		return nil, fmt.Errorf("edge-tts temp file failed: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)
	if _, err := tmpFile.WriteString(clean); err != nil {
		tmpFile.Close()
		return nil, fmt.Errorf("edge-tts temp write failed: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return nil, fmt.Errorf("edge-tts temp close failed: %w", err)
	}

	edgeBin := "edge-tts"
	var edgeArgs []string
	if _, err := exec.LookPath(edgeBin); err != nil {
		edgeBin = "python3"
		edgeArgs = []string{"-m", "edge_tts"}
	}
	edgeArgs = append(edgeArgs, "--voice", p.voice, "--file", tmpPath, "--write-media", "-")

	edgeCmd := exec.CommandContext(ctx, edgeBin, edgeArgs...)
	var edgeErrBuf bytes.Buffer
	edgeCmd.Stderr = &edgeErrBuf
	mp3Out, err := edgeCmd.Output()
	if err != nil {
		errMsg := strings.TrimSpace(edgeErrBuf.String())
		if errMsg != "" {
			return nil, fmt.Errorf("edge-tts synthesis failed: %w: %s", err, errMsg)
		}
		return nil, fmt.Errorf("edge-tts synthesis failed: %w", err)
	}
	if len(mp3Out) == 0 {
		return nil, fmt.Errorf("edge-tts returned empty audio")
	}

	ffCmd := exec.CommandContext(
		ctx,
		"ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-i", "pipe:0",
		"-c:a", "libopus",
		"-ar", "48000",
		"-ac", "2",
		"-b:a", "48k",
		"-vbr", "on",
		"-application", "voip",
		"-f", "ogg",
		"pipe:1",
	)
	ffCmd.Stdin = bytes.NewReader(mp3Out)
	oggOut, err := ffCmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ffmpeg ogg-opus transcode failed: %w", err)
	}
	return io.NopCloser(bytes.NewReader(oggOut)), nil
}
