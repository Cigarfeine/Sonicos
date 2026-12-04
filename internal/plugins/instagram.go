package plugins

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/downloader"
)

func init() {
	command.Register(command.Command{
		Name:        "ig",
		Aliases:     []string{"insta", "instagram"},
		Category:    "Media",
		Description: "Download Instagram reel/post media. Usage: !ig <url>",
		Handler:     instagramHandler,
	})
}

func instagramHandler(ctx context.Context, message command.Message, args []string, reply command.ReplyFunc) error {
	if len(args) == 0 {
		return reply(ctx, command.Reply{Text: "Usage: !ig <instagram_url>"})
	}

	rawURL := strings.TrimSpace(args[0])
	if rawURL == "" {
		return reply(ctx, command.Reply{Text: "Usage: !ig <instagram_url>"})
	}
	if !strings.Contains(rawURL, "instagram.com") {
		return reply(ctx, command.Reply{Text: "Please provide a valid Instagram URL"})
	}

	dl := downloader.NewDownloader(30 * time.Second)
	defer dl.Close()

	results, err := dl.Extract(ctx, rawURL)
	if err != nil {
		slog.Warn("instagram direct API failed, trying yt-dlp", "url", rawURL, "error", err)
		return downloadInstagramWithYTDLP(ctx, rawURL, reply)
	}

	const maxFileSize = 25 << 20

	for _, result := range results {
		if result.URL == "" {
			continue
		}
		if result.Filesize > maxFileSize && result.MediaType == downloader.MediaTypeVideo {
			continue
		}

		mf, derr := downloadMedia(ctx, dl, result.URL)
		if derr != nil {
			slog.Warn("instagram direct media download failed, trying yt-dlp", "url", result.URL, "error", derr)
			continue
		}
		return replyInstagramMedia(ctx, mf, result.Title, reply)
	}

	// Direct API returned no usable media (stale/empty) — fall back to yt-dlp.
	slog.Warn("instagram direct API returned no usable media, trying yt-dlp", "url", rawURL)
	return downloadInstagramWithYTDLP(ctx, rawURL, reply)
}

func replyInstagramMedia(ctx context.Context, mf *mediaFile, title string, reply command.ReplyFunc) error {
	caption := fmt.Sprintf("%s\n📥 Instagram via Sonicos", title)
	if mf.Info.HasVideo {
		return reply(ctx, command.Reply{
			Video: &command.VideoReply{
				Data:    mf.Data,
				Caption: caption,
				Seconds: uint32(mf.Info.Duration + 0.5),
				Width:   uint32(mf.Info.Width),
				Height:  uint32(mf.Info.Height),
			},
		})
	}
	return reply(ctx, command.Reply{
		Image: &command.ImageReply{
			Data:     mf.Data,
			MIMEType: mf.MimeType,
			Caption:  caption,
		},
	})
}

func downloadInstagramWithYTDLP(ctx context.Context, url string, reply command.ReplyFunc) error {
	tmpDir, err := os.MkdirTemp("", "ytdlp-ig-*")
	if err != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %v", err)})
	}
	defer os.RemoveAll(tmpDir)

	outputTemplate := filepath.Join(tmpDir, "%(title)s.%(ext)s")

	ytArgs := []string{
		"-f", "best[ext=mp4]/best",
		"--recode-video", "mp4",
		"--postprocessor-args", "ffmpeg:-movflags +faststart -c:v libx264 -preset ultrafast -c:a aac -b:a 128k",
		"--max-filesize", "25M",
		"-o", outputTemplate,
		"--no-playlist",
		"--no-warnings",
		"--ignore-errors",
		"--no-simulate",
	}
	ytArgs = append(ytArgs, potProviderArgs()...)
	ytArgs = append(ytArgs, url)

	dlCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	cmd := exec.CommandContext(dlCtx, "yt-dlp", ytArgs...)
	cmd.Dir = tmpDir

	output, err := cmd.CombinedOutput()
	if err != nil {
		errMsg := fmt.Sprintf("yt-dlp failed: %v\n%s", err, truncateOutput(string(output)))
		slog.Error("instagram yt-dlp failed", "url", url, "error", errMsg)
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %s", errMsg)})
	}

	path, ferr := firstFile(tmpDir)
	if ferr != nil {
		return reply(ctx, command.Reply{Text: ferr.Error()})
	}

	mf, ferr := finalizeMedia(ctx, path, "video/mp4")
	if ferr != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Processing failed: %v", ferr)})
	}
	return replyInstagramMedia(ctx, mf, "Instagram", reply)
}
