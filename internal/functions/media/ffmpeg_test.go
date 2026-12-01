package media

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func haveFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath(ffmpegPath()); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath(ffprobePath()); err != nil {
		t.Skip("ffprobe not installed")
	}
}

// makeTestVideo writes a short H.264/AAC MP4 with a known duration/size.
func makeTestVideo(t *testing.T, dir string, seconds, width, height int) string {
	t.Helper()
	out := filepath.Join(dir, "test.mp4")
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=duration=" + itoa(seconds) + ":size=" + itoa(width) + "x" + itoa(height) + ":rate=15",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=" + itoa(seconds),
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", out,
	}
	cmd := exec.Command(ffmpegPath(), args...)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate test video: %v: %s", err, b)
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

func TestProbe(t *testing.T) {
	haveFFmpeg(t)
	dir := t.TempDir()
	path := makeTestVideo(t, dir, 3, 320, 240)

	info, err := Probe(context.Background(), path)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if !info.HasVideo || !info.HasAudio {
		t.Fatalf("expected video+audio, got %+v", info)
	}
	if info.Width != 320 || info.Height != 240 {
		t.Fatalf("expected 320x240, got %dx%d", info.Width, info.Height)
	}
	if info.Duration < 2.5 || info.Duration > 3.5 {
		t.Fatalf("expected ~3s duration, got %.2f", info.Duration)
	}
	if info.VideoCodec != "h264" {
		t.Fatalf("expected h264, got %s", info.VideoCodec)
	}
}

func TestValidateDecodeCorrupt(t *testing.T) {
	haveFFmpeg(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "corrupt.mp4")
	if err := os.WriteFile(path, []byte("this is not a video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateDecode(context.Background(), path); err == nil {
		t.Fatal("expected decode error for corrupt file")
	}
}

func TestEnsureWhatsAppVideo(t *testing.T) {
	haveFFmpeg(t)
	dir := t.TempDir()
	in := makeTestVideo(t, dir, 2, 640, 360)
	out := filepath.Join(dir, "out.mp4")

	if err := EnsureWhatsAppVideo(context.Background(), in, out); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	info, err := Probe(context.Background(), out)
	if err != nil {
		t.Fatalf("probe out: %v", err)
	}
	if !info.HasVideo || info.VideoCodec != "h264" {
		t.Fatalf("expected h264 video, got %+v", info)
	}
	if info.Duration < 1.5 || info.Duration > 2.5 {
		t.Fatalf("duration not preserved: %.2f", info.Duration)
	}
	if err := ValidateDecode(context.Background(), out); err != nil {
		t.Fatalf("output not decodable: %v", err)
	}
}
