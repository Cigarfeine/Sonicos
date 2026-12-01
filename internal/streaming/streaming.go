package streaming

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"sync"

	"github.com/polymorfa/hypermeow/types"
	"github.com/purpshell/meowcaller"
)

// maxGroupCallTargets is meowcaller's (and WhatsApp's) per-offer participant cap.
const maxGroupCallTargets = 31

var (
	mu     sync.Mutex
	client *meowcaller.Client
	active = make(map[string]*meowcaller.Call)
)

// SetClient installs the meowcaller engine. It must be called before the
// WhatsApp client connects so call event handlers are in place.
func SetClient(c *meowcaller.Client) {
	mu.Lock()
	client = c
	mu.Unlock()
}

// Client returns the configured engine, or nil if unset.
func Client() *meowcaller.Client {
	mu.Lock()
	defer mu.Unlock()
	return client
}

// ConvertToWAV converts arbitrary audio bytes into a 16 kHz mono signed-16-bit
// WAV file via ffmpeg and returns its path. The caller must remove the file.
func ConvertToWAV(ctx context.Context, data []byte) (string, error) {
	in, err := os.CreateTemp("", "sonicos-stream-in-*.bin")
	if err != nil {
		return "", err
	}
	inPath := in.Name()
	defer os.Remove(inPath)
	if _, err := in.Write(data); err != nil {
		in.Close()
		return "", err
	}
	in.Close()

	out, err := os.CreateTemp("", "sonicos-stream-out-*.wav")
	if err != nil {
		return "", err
	}
	outPath := out.Name()
	out.Close()

	bin := os.Getenv("FFMPEG_PATH")
	if bin == "" {
		bin = "ffmpeg"
	}
	cmd := exec.CommandContext(ctx, bin,
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", inPath,
		"-ar", "16000", "-ac", "1", "-f", "wav",
		outPath,
	)
	if outBytes, err := cmd.CombinedOutput(); err != nil {
		os.Remove(outPath)
		return "", fmt.Errorf("ffmpeg convert: %w: %s", err, string(outBytes))
	}
	info, statErr := os.Stat(outPath)
	size := int64(-1)
	if statErr == nil {
		size = info.Size()
	}
	slog.Info("converted audio to wav", "path", outPath, "bytes", size, "input_bytes", len(data))
	if size <= 0 {
		os.Remove(outPath)
		return "", fmt.Errorf("ffmpeg produced empty wav")
	}
	return outPath, nil
}

// Stream plays the given WAV file into the group's call, reusing an active call
// if present and otherwise starting a group call bound to groupJID that rings the
// first maxGroupCallTargets members in targets.
func Stream(ctx context.Context, groupJID types.JID, targets []string, wavPath string) error {
	c := Client()
	if c == nil {
		return fmt.Errorf("call engine not ready")
	}

	src, err := meowcaller.WAVFile(wavPath)
	if err != nil {
		return fmt.Errorf("open audio: %w", err)
	}

	call := reuseOrPlace(ctx, c, groupJID, targets)
	if call == nil {
		return fmt.Errorf("could not start the group call")
	}
	call.Play(src)
	slog.Info("streaming audio into group call", "group", groupJID.String(), "call_id", call.ID(), "state", call.State())
	return nil
}

// TextToSpeech generates speech from text via the edge-tts CLI and returns the
// audio bytes (mp3). The voice defaults to a warm, youthful female voice and can
// be overridden with EDGE_TTS_VOICE; the binary with EDGE_TTS_PATH.
func TextToSpeech(ctx context.Context, text string) ([]byte, error) {
	bin := os.Getenv("EDGE_TTS_PATH")
	if bin == "" {
		bin = "edge-tts"
	}
	voice := os.Getenv("EDGE_TTS_VOICE")
	if voice == "" {
		voice = "en-US-EmmaNeural"
	}

	out, err := os.CreateTemp("", "sonicos-tts-*.mp3")
	if err != nil {
		return nil, err
	}
	outPath := out.Name()
	out.Close()
	defer os.Remove(outPath)

	cmd := exec.CommandContext(ctx, bin, "--voice", voice, "--text", text, "--write-media", outPath)
	if outBytes, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("edge-tts: %w: %s", err, string(outBytes))
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("edge-tts produced no audio")
	}
	slog.Info("generated speech", "voice", voice, "bytes", len(data), "text_len", len(text))
	return data, nil
}

// StreamNumber places a 1:1 call to the given phone number (e.g. "917306771605")
// and plays the WAV file into it.
func StreamNumber(ctx context.Context, number, wavPath string) error {
	c := Client()
	if c == nil {
		return fmt.Errorf("call engine not ready")
	}

	src, err := meowcaller.WAVFile(wavPath)
	if err != nil {
		return fmt.Errorf("open audio: %w", err)
	}

	slog.Info("placing direct call", "number", number)
	call, err := c.Call(ctx, number)
	if err != nil {
		slog.Error("place direct call failed", "number", number, "error", err)
		return fmt.Errorf("could not call %s: %w", number, err)
	}
	call.Play(src)
	slog.Info("streaming audio into direct call", "number", number, "call_id", call.ID(), "state", call.State())
	return nil
}

func reuseOrPlace(ctx context.Context, c *meowcaller.Client, groupJID types.JID, targets []string) *meowcaller.Call {
	key := groupJID.String()

	mu.Lock()
	if call, ok := active[key]; ok {
		mu.Unlock()
		slog.Info("reusing active group call", "group", key, "call_id", call.ID())
		return call
	}
	mu.Unlock()

	if len(targets) > maxGroupCallTargets {
		targets = targets[:maxGroupCallTargets]
	}
	slog.Info("placing group call", "group", key, "targets", len(targets))
	call, err := c.GroupCallWithOptions(ctx, targets, meowcaller.GroupCallOptions{GroupJID: key})
	if err != nil {
		slog.Error("place group call failed", "group", key, "error", err)
		return nil
	}

	call.OnEnd(func(reason string) {
		slog.Info("group call ended", "group", key, "call_id", call.ID(), "reason", reason)
		mu.Lock()
		delete(active, key)
		mu.Unlock()
	})

	mu.Lock()
	active[key] = call
	mu.Unlock()
	slog.Info("group call placed", "group", key, "call_id", call.ID())
	return call
}
