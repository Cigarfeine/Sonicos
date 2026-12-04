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
)

func init() {
	command.Register(command.Command{
		Name:        "mp4",
		Aliases:     []string{"ytmp4", "video"},
		Category:    "Media",
		Description: "Download YouTube video as MP4. Usage: !mp4 <url>",
		Handler:     downloadMP4Handler,
	})
	command.Register(command.Command{
		Name:        "mp3",
		Aliases:     []string{"ytmp3", "audio"},
		Category:    "Media",
		Description: "Download YouTube audio as MP3. Usage: !mp3 <url>",
		Handler:     downloadMP3Handler,
	})
}

func downloadMP4Handler(ctx context.Context, message command.Message, args []string, reply command.ReplyFunc) error {
	if len(args) == 0 {
		return reply(ctx, command.Reply{Text: "Usage: !mp4 <youtube_url>"})
	}

	rawURL := strings.TrimSpace(args[0])
	if rawURL == "" {
		return reply(ctx, command.Reply{Text: "Usage: !mp4 <youtube_url>"})
	}

	mf, err := downloadYTDLP(ctx, rawURL, false)
	if err != nil {
		slog.Error("youtube mp4 download failed", "url", rawURL, "error", err)
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %v", err)})
	}

	title := extractTitleFromURL(rawURL)
	caption := fmt.Sprintf("%s\n📥 MP4 via Sonicos", title)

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

func downloadMP3Handler(ctx context.Context, message command.Message, args []string, reply command.ReplyFunc) error {
	if len(args) == 0 {
		return reply(ctx, command.Reply{Text: "Usage: !mp3 <youtube_url>"})
	}

	rawURL := strings.TrimSpace(args[0])
	if rawURL == "" {
		return reply(ctx, command.Reply{Text: "Usage: !mp3 <youtube_url>"})
	}

	mf, err := downloadYTDLP(ctx, rawURL, true)
	if err != nil {
		slog.Error("youtube mp3 download failed", "url", rawURL, "error", err)
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Download failed: %v", err)})
	}

	return reply(ctx, command.Reply{
		Audio: &command.AudioReply{
			Data:     mf.Data,
			MIMEType: mf.MimeType,
			Seconds:  uint32(mf.Info.Duration + 0.5),
		},
	})
}

func downloadYTDLP(ctx context.Context, url string, audioOnly bool) (*mediaFile, error) {
	tmpDir, err := os.MkdirTemp("", "ytdlp-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	outputTemplate := filepath.Join(tmpDir, "%(title)s.%(ext)s")

	var ytArgs []string
	if audioOnly {
		ytArgs = append([]string{}, audioFormatArgs()...)
	} else {
		ytArgs = append([]string{}, videoFormatArgs()...)
	}
	ytArgs = append(ytArgs,
		"-o", outputTemplate,
		"--no-playlist",
		"--no-warnings",
		"--ignore-errors",
		"--no-simulate",
	)
	ytArgs = append(ytArgs, potProviderArgs()...)
	ytArgs = append(ytArgs, url)

	dlCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	cmd := exec.CommandContext(dlCtx, "yt-dlp", ytArgs...)
	cmd.Dir = tmpDir

	output, err := cmd.CombinedOutput()
	if err != nil {
		if !audioOnly && strings.Contains(string(output), "Requested format is not available") {
			return downloadYTDLPFallback(dlCtx, tmpDir, url)
		}
		return nil, fmt.Errorf("yt-dlp failed: %v\n%s", err, string(output))
	}

	path, ferr := firstFile(tmpDir)
	if ferr != nil {
		return nil, ferr
	}

	if rerr := rejectAudioOnly(ctx, path, !audioOnly); rerr != nil {
		return nil, rerr
	}

	mimeType := "video/mp4"
	if audioOnly {
		mimeType = "audio/mpeg"
	}
	return finalizeMedia(ctx, path, mimeType)
}

func downloadYTDLPFallback(ctx context.Context, tmpDir, url string) (*mediaFile, error) {
	outputTemplate := filepath.Join(tmpDir, "%(title)s.%(ext)s")
	ytArgs := append([]string{}, videoFormatArgs()...)
	ytArgs = append(ytArgs,
		"-o", outputTemplate,
		"--no-playlist",
		"--no-warnings",
		"--ignore-errors",
		"--no-simulate",
	)
	ytArgs = append(ytArgs, potProviderArgs()...)
	ytArgs = append(ytArgs, url)

	cmd := exec.CommandContext(ctx, "yt-dlp", ytArgs...)
	cmd.Dir = tmpDir

	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("yt-dlp fallback failed: %v\n%s", err, string(output))
	}

	path, ferr := firstFile(tmpDir)
	if ferr != nil {
		return nil, ferr
	}
	if rerr := rejectAudioOnly(ctx, path, true); rerr != nil {
		return nil, rerr
	}
	return finalizeMedia(ctx, path, "video/mp4")
}

func extractTitleFromURL(url string) string {
	if strings.Contains(url, "youtu.be/") {
		parts := strings.Split(url, "youtu.be/")
		if len(parts) > 1 {
			return strings.Split(parts[1], "?")[0]
		}
	}
	if strings.Contains(url, "v=") {
		parts := strings.Split(url, "v=")
		if len(parts) > 1 {
			return strings.Split(parts[1], "&")[0]
		}
	}
	return "YouTube Video"
}
