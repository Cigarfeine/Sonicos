package plugins

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/sticker"
)

const stickerAttempts = 3

var stickerConverter = sticker.NewConverter(os.Getenv("FFMPEG_PATH"))

func init() {
	command.Register(command.Command{
		Name:        "sticker",
		Aliases:     []string{"s"},
		Category:    "Media & Stickers",
		Description: "Create a sticker from an image or short video",
		Handler:     makeSticker,
	})
	command.Register(command.Command{
		Name:        "stdio",
		Aliases:     []string{"audiosticker"},
		Category:    "Media & Stickers",
		Description: "Create a playable WhatsApp sound sticker from audio or video",
		Handler:     makeAudioSticker,
	})
}

func makeSticker(ctx context.Context, message command.Message, _ []string, reply command.ReplyFunc) error {
	if message.MediaSource == nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Attach or reply to an image or video, then send %ssticker.", botPrefix())})
	}
	var converted command.Sticker
	err := withRetry(ctx, stickerAttempts, func(ctx context.Context) error {
		media, err := message.MediaSource.Download(ctx)
		if err != nil {
			return fmt.Errorf("download media: %w", err)
		}
		converted, err = stickerConverter.ToWebP(ctx, media)
		return err
	})
	if err != nil {
		slog.Error("create WebP sticker", "error", err)
		return reply(ctx, command.Reply{Text: "Couldn't convert that media. Try a shorter video or another image."})
	}
	return reply(ctx, command.Reply{Sticker: &converted})
}

func makeAudioSticker(ctx context.Context, message command.Message, _ []string, reply command.ReplyFunc) error {
	if message.MediaSource == nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Attach or reply to audio or a video with audio, then send %sstdio.", botPrefix())})
	}
	var converted command.Sticker
	err := withRetry(ctx, stickerAttempts, func(ctx context.Context) error {
		media, err := message.MediaSource.Download(ctx)
		if err != nil {
			return fmt.Errorf("download audio: %w", err)
		}
		converted, err = stickerConverter.ToSoundSticker(ctx, media)
		return err
	})
	if err != nil {
		slog.Error("create sound sticker", "error", err)
		return reply(ctx, command.Reply{Text: "Couldn't convert that media into a sound sticker. It must be audio or a video with an audio track."})
	}
	var peak byte
	for _, v := range converted.Waveform {
		if v > peak {
			peak = v
		}
	}
	slog.Debug("sound sticker ready",
		"webp_bytes", len(converted.Data),
		"audio_bytes", len(converted.AudioData),
		"seconds", converted.Seconds,
		"animated", converted.Animated,
		"exif_offset", converted.ExifOffset,
		"waveform_peak", peak,
	)
	return reply(ctx, command.Reply{Sticker: &converted})
}

// withRetry runs fn up to attempts times with linear backoff, stopping early if
// the context is cancelled. It exists to absorb transient download/decrypt and
// cold-start ffmpeg failures that previously made the first sticker request fail.
func withRetry(ctx context.Context, attempts int, fn func(context.Context) error) error {
	if attempts < 1 {
		attempts = 1
	}
	var err error
	for i := 0; i < attempts; i++ {
		if err = fn(ctx); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(i+1) * 400 * time.Millisecond):
		}
	}
	return err
}

func botPrefix() string {
	if prefix := strings.TrimSpace(os.Getenv("BOT_PREFIX")); prefix != "" {
		return prefix
	}
	return "!"
}
