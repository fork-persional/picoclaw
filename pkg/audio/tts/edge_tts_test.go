package tts

import "testing"

func TestNewEdgeTTSProviderStripsPrefix(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"edge-tts/vi-VN-NamMinhNeural", "vi-VN-NamMinhNeural"},
		{"EDGE-TTS/vi-VN-HoaiMyNeural", "vi-VN-HoaiMyNeural"},
		{"edge-tts/", defaultEdgeTTSVoice},
		{"edge-tts", defaultEdgeTTSVoice},
		{"default", defaultEdgeTTSVoice},
		{"", defaultEdgeTTSVoice},
		{"vi-VN-NamMinhNeural", "vi-VN-NamMinhNeural"},
	}

	for _, tc := range tests {
		p := NewEdgeTTSProvider(tc.in)
		if p.voice != tc.want {
			t.Errorf("NewEdgeTTSProvider(%q).voice = %q, want %q", tc.in, p.voice, tc.want)
		}
	}
}

func TestCleanTextForSpeech(t *testing.T) {
	raw := "- **Xin chào** `Stephen` xem [link](https://example.com)\n```go\ncode()\n```\n"
	got := CleanTextForSpeech(raw)
	if got != "- Xin chào Stephen xem link" {
		t.Fatalf("CleanTextForSpeech() = %q", got)
	}
}
