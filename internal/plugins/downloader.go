package plugins

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/downloader"
)

func init() {
	command.Register(command.Command{
		Name:        "dl",
		Aliases:     []string{"download"},
		Category:    "Media",
		Description: "Download videos, music, images, posts, and IG stories. Usage: !dl <url> [audio|video|720p|480p|360p]",
		Handler:     downloadHandler,
	})
	command.RegisterPollHandler(handleDownloadPollVote)
}

var dlInstance *downloader.Downloader

func getDownloader() *downloader.Downloader {
	if dlInstance == nil {
		dlInstance = downloader.NewDownloader(30 * time.Second)
	}
	return dlInstance
}

func parseDownloadArgs(args []string) (rawURL string, preset string) {
	for _, arg := range args {
		tok := strings.TrimSpace(arg)
		if tok == "" {
			continue
		}
		if _, isPreset := presetToOption(tok); isPreset && preset == "" {
			preset = strings.ToLower(tok)
			continue
		}
		if rawURL == "" {
			rawURL = tok
		}
	}
	return rawURL, preset
}

func downloadHandler(ctx context.Context, message command.Message, args []string, reply command.ReplyFunc) error {
	rawURL, preset := parseDownloadArgs(args)
	if rawURL == "" {
		return reply(ctx, command.Reply{Text: "Usage: !dl <url> [audio|video|720p|480p|360p]\nSupports videos, music, image posts, carousels, and stories."})
	}

	safeURL, err := validateMediaURL(ctx, rawURL)
	if err != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Invalid URL: %v", err)})
	}
	return downloadValidatedURL(ctx, message, safeURL, preset, reply)
}

func downloadValidatedURL(ctx context.Context, message command.Message, safeURL, preset string, reply command.ReplyFunc) error {
	if isProfileFeedURL(safeURL) {
		return reply(ctx, command.Reply{Text: "Profile URLs aren't supported to prevent spam. Send a specific post/reel URL, or use !story <username> for Instagram stories."})
	}

	if preset != "" {
		opt, _ := presetToOption(preset)
		mf, err := downloadOption(ctx, safeURL, opt)
		if err != nil {
			slog.Error("preset download failed", "url", safeURL, "preset", preset, "error", err)
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %v", err)})
		}
		defer mf.Close()
		title := hostFallbackTitle(safeURL)
		caption := fmt.Sprintf("%s\n%s · via Sonicos", title, opt.Label)
		return sendMediaReply(ctx, mf, opt.Kind, title, caption, reply)
	}

	if isDirectImageURL(safeURL) {
		mf, err := downloadDirectImage(ctx, safeURL)
		if err != nil {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %v", err)})
		}
		defer mf.Close()
		title := hostFallbackTitle(safeURL)
		return sendGalleryFile(ctx, mf, title, fmt.Sprintf("%s\n📥 via Sonicos", title), reply)
	}

	if isGalleryFirstURL(safeURL) {
		return handleGalleryOrVideoFallback(ctx, message, safeURL, reply)
	}

	meta, err := probeMedia(ctx, safeURL)
	if err == nil {
		return sendVideoPoll(ctx, message, safeURL, meta, reply)
	}

	slog.Warn("yt-dlp probe failed, trying gallery-dl and legacy extractors", "url", safeURL, "error", err)
	if gmeta, gerr := probeGallery(ctx, safeURL); gerr == nil {
		return deliverGalleryMeta(ctx, message, safeURL, gmeta, reply)
	}
	if legacyErr := downloadWithLegacyExtractor(ctx, safeURL, reply); legacyErr == nil {
		return nil
	}
	return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %v", err)})
}

func handleGalleryOrVideoFallback(ctx context.Context, message command.Message, safeURL string, reply command.ReplyFunc) error {
	gmeta, gerr := probeGallery(ctx, safeURL)
	if gerr == nil {
		if len(gmeta.Items) == 1 && gmeta.Items[0].Kind == "video" && !strings.Contains(strings.ToLower(safeURL), "/stories/") {
			if meta, verr := probeMedia(ctx, safeURL); verr == nil {
				return sendVideoPoll(ctx, message, safeURL, meta, reply)
			}
		}
		return deliverGalleryMeta(ctx, message, safeURL, gmeta, reply)
	}

	if !strings.Contains(strings.ToLower(safeURL), "/stories/") {
		if meta, verr := probeMedia(ctx, safeURL); verr == nil {
			return sendVideoPoll(ctx, message, safeURL, meta, reply)
		}
	}
	if legacyErr := downloadWithLegacyExtractor(ctx, safeURL, reply); legacyErr == nil {
		return nil
	}
	return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %v", gerr)})
}

func deliverGalleryMeta(ctx context.Context, message command.Message, safeURL string, gmeta *galleryMeta, reply command.ReplyFunc) error {
	if len(gmeta.Items) == 1 {
		files, cleanup, err := downloadGalleryRange(ctx, safeURL, "1")
		if err != nil {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %v", err)})
		}
		defer cleanup()
		caption := fmt.Sprintf("%s\n📥 via Sonicos", gmeta.Title)
		return sendGalleryFile(ctx, files[0], gmeta.Title, caption, reply)
	}
	return sendGalleryPoll(ctx, message, safeURL, gmeta, reply)
}

func sendVideoPoll(ctx context.Context, message command.Message, safeURL string, meta *ytdlpMeta, reply command.ReplyFunc) error {
	options := buildQualityOptions(meta, maxFileSize)
	labels := make([]string, len(options))
	for i, opt := range options {
		labels[i] = opt.Label
	}
	session := &dlPollSession{
		Chat:      message.Chat,
		Requester: message.Sender,
		FromMe:    message.FromMe,
		URL:       safeURL,
		Title:     meta.Title,
		Options:   options,
	}
	return reply(ctx, command.Reply{
		Poll: &command.PollReply{
			Name:            formatPollTitle(meta.Title, meta.Duration),
			Options:         labels,
			SelectableCount: 1,
			OnSent: func(pollID string) {
				dlPollStore.Put(pollID, session)
			},
		},
	})
}

func sendGalleryPoll(ctx context.Context, message command.Message, safeURL string, gmeta *galleryMeta, reply command.ReplyFunc) error {
	options := buildGalleryPollOptions(gmeta)
	labels := make([]string, len(options))
	for i, opt := range options {
		labels[i] = opt.Label
	}
	session := &dlPollSession{
		Chat:      message.Chat,
		Requester: message.Sender,
		FromMe:    message.FromMe,
		URL:       safeURL,
		Title:     gmeta.Title,
		Options:   options,
	}
	return reply(ctx, command.Reply{
		Poll: &command.PollReply{
			Name:            formatPollTitle(gmeta.Title, 0),
			Options:         labels,
			SelectableCount: 1,
			OnSent: func(pollID string) {
				dlPollStore.Put(pollID, session)
			},
		},
	})
}

func handleDownloadPollVote(ctx context.Context, msg command.Message, reply command.ReplyFunc) error {
	if msg.PollVote == nil {
		return nil
	}
	sess, opt, ok := dlPollStore.TryClaim(msg.PollVote.PollMessageID, msg)
	if !ok {
		return nil
	}

	var uiWG sync.WaitGroup
	uiWG.Add(1)
	go func() {
		defer uiWG.Done()
		if rerr := reply(ctx, command.Reply{RevokeMessageID: msg.PollVote.PollMessageID}); rerr != nil {
			slog.Debug("revoke download poll menu failed", "poll_id", msg.PollVote.PollMessageID, "error", rerr)
		}
		if serr := reply(ctx, command.Reply{
			Text: fmt.Sprintf("⏳ Downloading *%s*\n%s...", sess.Title, opt.Label),
		}); serr != nil {
			slog.Debug("downloading status reply failed", "poll_id", msg.PollVote.PollMessageID, "error", serr)
		}
	}()

	if opt.Kind == "gallery" {
		files, cleanup, err := downloadGalleryRange(ctx, sess.URL, opt.GalleryRange)
		uiWG.Wait()
		if err != nil {
			slog.Error("gallery poll download failed", "url", sess.URL, "range", opt.GalleryRange, "error", err)
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %v", err)})
		}
		defer cleanup()

		for i, mf := range files {
			caption := fmt.Sprintf("%s\n%s · via Sonicos", sess.Title, opt.Label)
			if len(files) > 1 {
				caption = fmt.Sprintf("%s\nSlide %d/%d · via Sonicos", sess.Title, i+1, len(files))
			}
			if err := sendGalleryFile(ctx, mf, sess.Title, caption, reply); err != nil {
				return err
			}
		}
		return nil
	}

	mf, err := downloadOption(ctx, sess.URL, opt)
	uiWG.Wait()
	if err != nil {
		slog.Error("poll download failed", "url", sess.URL, "option", opt.Label, "error", err)
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %v", err)})
	}
	defer mf.Close()

	caption := fmt.Sprintf("%s\n%s · via Sonicos", sess.Title, opt.Label)
	return sendMediaReply(ctx, mf, opt.Kind, sess.Title, caption, reply)
}

func sendMediaReply(ctx context.Context, mf *mediaFile, kind, title, caption string, reply command.ReplyFunc) error {
	if mf.Size > maxInlineMediaSize {
		return reply(ctx, command.Reply{
			Document: &command.DocumentReply{
				Data:     mf.Data,
				FilePath: mf.Path,
				MIMEType: mf.MimeType,
				FileName: buildMediaFileName(title, mf.MimeType, kind),
				Title:    title,
				Caption:  caption,
			},
		})
	}
	if kind == "audio" || (!mf.Info.HasVideo && mf.Info.HasAudio) {
		return reply(ctx, command.Reply{
			Audio: &command.AudioReply{
				Data:     mf.Data,
				FilePath: mf.Path,
				MIMEType: mf.MimeType,
				Seconds:  uint32(mf.Info.Duration + 0.5),
			},
		})
	}
	return reply(ctx, command.Reply{
		Video: &command.VideoReply{
			Data:     mf.Data,
			FilePath: mf.Path,
			Caption:  caption,
			Seconds:  uint32(mf.Info.Duration + 0.5),
			Width:    uint32(mf.Info.Width),
			Height:   uint32(mf.Info.Height),
		},
	})
}

func sanitizeFileNameBase(title, fallback string) string {
	clean := strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			return '-'
		case r < 32:
			return -1
		default:
			return r
		}
	}, strings.TrimSpace(title))
	clean = truncateRunes(clean, 80)
	if clean == "" {
		return fallback
	}
	return clean
}

func buildMediaFileName(title, mimeType, kind string) string {
	ext := ".mp4"
	if kind == "audio" || strings.HasPrefix(strings.ToLower(mimeType), "audio/") {
		ext = ".mp3"
	}
	clean := sanitizeFileNameBase(title, "media")
	if strings.HasSuffix(strings.ToLower(clean), ext) {
		return clean
	}
	return clean + ext
}

func downloadWithLegacyExtractor(ctx context.Context, rawURL string, reply command.ReplyFunc) error {
	dl := getDownloader()
	results, err := dl.Extract(ctx, rawURL)
	if err != nil {
		return err
	}
	if len(results) == 0 {
		return fmt.Errorf("no media found")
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
			lastErr = err
			continue
		}
		defer mf.Close()

		caption := fmt.Sprintf("%s\n📥 via Sonicos", result.Title)
		switch result.MediaType {
		case downloader.MediaTypeVideo:
			return sendMediaReply(ctx, mf, "video", result.Title, caption, reply)
		case downloader.MediaTypeAudio:
			return sendMediaReply(ctx, mf, "audio", result.Title, caption, reply)
		case downloader.MediaTypeImage:
			return sendGalleryFile(ctx, mf, result.Title, caption, reply)
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return fmt.Errorf("no suitable media found")
}
