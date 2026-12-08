package live

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v3/pkg/media/oggwriter"
	"github.com/sipeed/picoclaw/pkg/audio"
	"github.com/sipeed/picoclaw/pkg/logger"
)

type outboundEncoder struct {
	ctx     context.Context
	cancel  context.CancelFunc
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex
	done    chan struct{}
}

// PCMBridge converts Discord 48kHz Opus packets to 16kHz PCM16 mono for Gemini Live
// and transcodes 24kHz PCM16 mono responses back into 48kHz stereo Opus frames for Discord.
type PCMBridge struct {
	vc       *discordgo.VoiceConnection
	onPCM16k func([]byte)

	ctx    context.Context
	cancel context.CancelFunc

	inMu      sync.Mutex
	inCmd     *exec.Cmd
	inStdin   io.WriteCloser
	oggWriter *oggwriter.OggWriter
	inDone    chan struct{}

	outMu sync.Mutex
	out   *outboundEncoder

	closed atomic.Bool
}

// NewPCMBridge creates a bidirectional ffmpeg Opus<->PCM bridge bound to vc.
func NewPCMBridge(vc *discordgo.VoiceConnection, onPCM16k func([]byte)) *PCMBridge {
	return &PCMBridge{
		vc:       vc,
		onPCM16k: onPCM16k,
	}
}

// Start launches the persistent inbound Opus->PCM16k decoder. Outbound encoder starts lazily on first audio chunk.
func (b *PCMBridge) Start(parentCtx context.Context) error {
	b.ctx, b.cancel = context.WithCancel(parentCtx)

	cmd := exec.CommandContext(
		b.ctx,
		"ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "ogg",
		"-i", "pipe:0",
		"-f", "s16le",
		"-ar", "16000",
		"-ac", "1",
		"-flush_packets", "1",
		"pipe:1",
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("live inbound stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("live inbound stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return fmt.Errorf("live inbound ffmpeg start: %w", err)
	}

	ow, err := oggwriter.NewWith(stdin, 48000, 2)
	if err != nil {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		return fmt.Errorf("live inbound oggwriter: %w", err)
	}

	b.inMu.Lock()
	b.inCmd = cmd
	b.inStdin = stdin
	b.oggWriter = ow
	b.inDone = make(chan struct{})
	b.inMu.Unlock()

	go b.readInboundPCM(stdout, cmd, b.inDone)
	return nil
}

func (b *PCMBridge) readInboundPCM(stdout io.ReadCloser, cmd *exec.Cmd, done chan struct{}) {
	defer close(done)
	defer func() {
		_ = stdout.Close()
		_ = cmd.Wait()
	}()

	buf := make([]byte, 3200) // ~100ms of 16kHz 16-bit mono PCM
	for {
		n, err := stdout.Read(buf)
		if n > 0 && b.onPCM16k != nil {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			b.onPCM16k(chunk)
		}
		if err != nil {
			if err != io.EOF && b.ctx.Err() == nil {
				logger.WarnCF("voice-live", "Inbound PCM reader stopped", map[string]any{"error": err.Error()})
			}
			return
		}
	}
}

// PushOpus feeds a single incoming Discord Opus packet into the live 16kHz PCM stream.
func (b *PCMBridge) PushOpus(seq uint16, ts uint32, opus []byte) error {
	if len(opus) == 0 {
		return nil
	}
	b.inMu.Lock()
	defer b.inMu.Unlock()
	if b.closed.Load() || b.oggWriter == nil {
		return nil
	}
	pkt := &rtp.Packet{
		Header: rtp.Header{
			SequenceNumber: seq,
			Timestamp:      ts,
			SSRC:           1,
		},
		Payload: opus,
	}
	return b.oggWriter.WriteRTP(pkt)
}

// WritePCM24k writes raw 24kHz 16-bit mono PCM audio from Gemini Live to Discord Voice.
func (b *PCMBridge) WritePCM24k(pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}
	enc, err := b.ensureOutboundEncoder()
	if err != nil {
		return err
	}
	enc.writeMu.Lock()
	defer enc.writeMu.Unlock()
	if enc.ctx.Err() != nil {
		return nil
	}
	_, err = enc.stdin.Write(pcm)
	return err
}

func (b *PCMBridge) ensureOutboundEncoder() (*outboundEncoder, error) {
	b.outMu.Lock()
	defer b.outMu.Unlock()
	if b.closed.Load() {
		return nil, fmt.Errorf("live bridge closed")
	}
	if b.out != nil && b.out.ctx.Err() == nil {
		return b.out, nil
	}

	encCtx, encCancel := context.WithCancel(b.ctx)
	cmd := exec.CommandContext(
		encCtx,
		"ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "s16le",
		"-ar", "24000",
		"-ac", "1",
		"-i", "pipe:0",
		"-c:a", "libopus",
		"-ar", "48000",
		"-ac", "2",
		"-b:a", "48k",
		"-frame_duration", "20",
		"-application", "voip",
		"-flush_packets", "1",
		"-page_duration", "20000",
		"-f", "ogg",
		"pipe:1",
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		encCancel()
		return nil, fmt.Errorf("live outbound stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		encCancel()
		_ = stdin.Close()
		return nil, fmt.Errorf("live outbound stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		encCancel()
		_ = stdin.Close()
		return nil, fmt.Errorf("live outbound ffmpeg start: %w", err)
	}

	enc := &outboundEncoder{
		ctx:    encCtx,
		cancel: encCancel,
		cmd:    cmd,
		stdin:  stdin,
		done:   make(chan struct{}),
	}
	b.out = enc

	go b.pumpOutboundOpus(enc, stdout)
	return enc, nil
}

func (b *PCMBridge) pumpOutboundOpus(enc *outboundEncoder, stdout io.ReadCloser) {
	defer close(enc.done)
	defer func() {
		if b.vc != nil {
			safeSpeaking(b.vc, false)
		}
		_ = stdout.Close()
		_ = enc.cmd.Wait()
	}()

	speaking := false
	err := audio.DecodeOggOpus(stdout, func(frame []byte) error {
		if enc.ctx.Err() != nil {
			return enc.ctx.Err()
		}
		if !speaking && b.vc != nil {
			safeSpeaking(b.vc, true)
			speaking = true
		}
		if b.vc == nil || b.vc.OpusSend == nil {
			return nil
		}
		copied := make([]byte, len(frame))
		copy(copied, frame)
		return sendOpusSafe(enc.ctx, b.vc, copied)
	})
	if err != nil && enc.ctx.Err() == nil {
		logger.WarnCF("voice-live", "Outbound Opus pump ended", map[string]any{"error": err.Error()})
	}
}

func sendOpusSafe(ctx context.Context, vc *discordgo.VoiceConnection, frame []byte) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("discord voice OpusSend closed")
		}
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case vc.OpusSend <- frame:
		return nil
	}
}

func safeSpeaking(vc *discordgo.VoiceConnection, on bool) {
	defer func() { _ = recover() }()
	_ = vc.Speaking(on)
}

// InterruptPlayback immediately halts and resets outbound TTS playback on barge-in.
func (b *PCMBridge) InterruptPlayback() {
	b.outMu.Lock()
	enc := b.out
	b.out = nil
	b.outMu.Unlock()

	if enc != nil {
		enc.cancel()
		enc.writeMu.Lock()
		_ = enc.stdin.Close()
		enc.writeMu.Unlock()
		select {
		case <-enc.done:
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Close shuts down both inbound and outbound ffmpeg transcoders cleanly.
func (b *PCMBridge) Close() {
	if !b.closed.CompareAndSwap(false, true) {
		return
	}
	b.inMu.Lock()
	ow := b.oggWriter
	b.oggWriter = nil
	inStdin := b.inStdin
	b.inStdin = nil
	inDone := b.inDone
	b.inMu.Unlock()

	b.InterruptPlayback()
	if b.cancel != nil {
		b.cancel()
	}
	if ow != nil {
		_ = ow.Close()
	}
	if inStdin != nil {
		_ = inStdin.Close()
	}
	if inDone != nil {
		select {
		case <-inDone:
		case <-time.After(350 * time.Millisecond):
		}
	}
}
