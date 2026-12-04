package plugins

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/downloader"
)

func init() {
	command.Register(command.Command{
		Name:        "dl",
		Aliases:     []string{"download"},
		Category:    "Media",
		Description: "Download media from supported sites. Usage: !dl <url> [quality]",
		Handler:     downloadHandler,
	})
}

var dlInstance *downloader.Downloader

func getDownloader() *downloader.Downloader {
	if dlInstance == nil {
		dlInstance = downloader.NewDownloader(30 * time.Second)
	}
	return dlInstance
}

func downloadHandler(ctx context.Context, message command.Message, args []string, reply command.ReplyFunc) error {
	if len(args) == 0 {
		services := getDownloader().GetSupportedServices()
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: !dl <url> [quality]\nSupported: %s", strings.Join(services, ", "))})
	}

	rawURL := strings.TrimSpace(args[0])
	if rawURL == "" {
		services := getDownloader().GetSupportedServices()
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: !dl <url> [quality]\nSupported: %s", strings.Join(services, ", "))})
	}

	dl := getDownloader()
	results, err := dl.Extract(ctx, rawURL)
	if err != nil {
		slog.Error("download failed", "url", rawURL, "error", err)
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %v", err)})
	}

	if len(results) == 0 {
		return reply(ctx, command.Reply{Text: "No media found"})
	}

	var lastErr error
	for _, result := range results {
		if result.URL == "" {
			continue
		}
		if result.Filesize > maxFileSize && result.MediaType == downloader.MediaTypeVideo {
			lastErr = fmt.Errorf("%s is too large", result.Title)
			continue
		}

		mf, err := downloadMedia(ctx, dl, result.URL)
		if err != nil {
			slog.Error("download media failed", "url", result.URL, "error", err)
			lastErr = err
			continue
		}

		caption := fmt.Sprintf("%s\n📥 via Sonicos", result.Title)

		switch result.MediaType {
		case downloader.MediaTypeVideo:
			return reply(ctx, command.Reply{
				Video: &command.VideoReply{
					Data:    mf.Data,
					Caption: caption,
					Seconds: uint32(mf.Info.Duration + 0.5),
					Width:   uint32(mf.Info.Width),
					Height:  uint32(mf.Info.Height),
				},
			})
		case downloader.MediaTypeAudio:
			return reply(ctx, command.Reply{
				Audio: &command.AudioReply{
					Data:     mf.Data,
					MIMEType: mf.MimeType,
					Seconds:  uint32(mf.Info.Duration + 0.5),
				},
			})
		case downloader.MediaTypeImage:
			return reply(ctx, command.Reply{
				Image: &command.ImageReply{
					Data:     mf.Data,
					MIMEType: mf.MimeType,
					Caption:  caption,
				},
			})
		}
	}

	if lastErr != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %v", lastErr)})
	}
	return reply(ctx, command.Reply{Text: "No suitable media found (files may be too large)"})
}
