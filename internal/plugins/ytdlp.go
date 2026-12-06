package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
)

const (
	ytdlpMaxConcurrent = 3
	dlPollSessionTTL   = 10 * time.Minute
	maxPollLabelRunes  = 100
)

var (
	ytdlpBin      = "yt-dlp"
	ytdlpSem      = make(chan struct{}, ytdlpMaxConcurrent)
	lookupIPAddrs = func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}
	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")
)

type ytdlpFormat struct {
	FormatID       string  `json:"format_id"`
	Ext            string  `json:"ext"`
	VideoExt       string  `json:"video_ext"`
	AudioExt       string  `json:"audio_ext"`
	VCodec         string  `json:"vcodec"`
	ACodec         string  `json:"acodec"`
	Height         int     `json:"height"`
	ABR            float64 `json:"abr"`
	TBR            float64 `json:"tbr"`
	Filesize       int64   `json:"filesize"`
	FilesizeApprox int64   `json:"filesize_approx"`
}

type ytdlpMeta struct {
	Title        string        `json:"title"`
	ExtractorKey string        `json:"extractor_key"`
	Ext          string        `json:"ext"`
	Duration     float64       `json:"duration"`
	IsLive       bool          `json:"is_live"`
	Formats      []ytdlpFormat `json:"formats"`
}

type dlOption struct {
	Label        string
	LabelHash    [32]byte
	Kind         string // "video", "audio", or "gallery"
	FormatSpec   string
	SortSpec     string
	AudioBitrate string // e.g. "320K", "128K"
	GalleryRange string // e.g. "1-10", "1"
	EstBytes     int64
}

type dlPollSession struct {
	Chat      string
	Requester string
	FromMe    bool
	URL       string
	Title     string
	Options   []dlOption
	CreatedAt time.Time
}

type pollSessionStore struct {
	mu       sync.Mutex
	sessions map[string]*dlPollSession
	now      func() time.Time
}

var dlPollStore = &pollSessionStore{
	sessions: make(map[string]*dlPollSession),
	now:      time.Now,
}

func (s *pollSessionStore) pruneLocked(now time.Time) {
	for id, sess := range s.sessions {
		if now.Sub(sess.CreatedAt) > dlPollSessionTTL {
			delete(s.sessions, id)
		}
	}
}

func (s *pollSessionStore) Put(pollID string, sess *dlPollSession) {
	if pollID == "" || sess == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneLocked(now)
	if sess.CreatedAt.IsZero() {
		sess.CreatedAt = now
	}
	s.sessions[pollID] = sess
}

func (s *pollSessionStore) Get(pollID string) (*dlPollSession, bool) {
	if pollID == "" {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneLocked(now)
	sess, ok := s.sessions[pollID]
	return sess, ok
}

// TryClaim verifies chat, requester, and option hash, then atomically consumes
// the poll session so no further votes can trigger additional downloads.
func (s *pollSessionStore) TryClaim(pollID string, msg command.Message) (*dlPollSession, dlOption, bool) {
	if pollID == "" || msg.PollVote == nil {
		return nil, dlOption{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneLocked(now)

	sess, ok := s.sessions[pollID]
	if !ok || sess.Chat != msg.Chat || !sameRequester(sess, msg) {
		return nil, dlOption{}, false
	}
	opt, matched := sess.matchOption(msg.PollVote.SelectedHashes)
	if !matched {
		return nil, dlOption{}, false
	}
	delete(s.sessions, pollID)
	return sess, opt, true
}

func (sess *dlPollSession) matchOption(selectedHashes [][]byte) (dlOption, bool) {
	for _, hash := range selectedHashes {
		if len(hash) != len(dlOption{}.LabelHash) {
			continue
		}
		for _, opt := range sess.Options {
			if string(hash) == string(opt.LabelHash[:]) {
				return opt, true
			}
		}
	}
	return dlOption{}, false
}

func sameRequester(sess *dlPollSession, msg command.Message) bool {
	if sess == nil {
		return false
	}
	if !msg.Group {
		return true
	}
	if msg.FromMe && sess.FromMe {
		return true
	}
	return normalizeJIDUser(msg.Sender) != "" && normalizeJIDUser(msg.Sender) == normalizeJIDUser(sess.Requester)
}

func normalizeJIDUser(jid string) string {
	jid = strings.TrimSpace(jid)
	if idx := strings.Index(jid, "@"); idx >= 0 {
		jid = jid[:idx]
	}
	if idx := strings.Index(jid, ":"); idx >= 0 {
		jid = jid[:idx]
	}
	return strings.ToLower(jid)
}

func validateMediaURL(ctx context.Context, rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", fmt.Errorf("URL is required")
	}
	if strings.HasPrefix(trimmed, "-") {
		return "", fmt.Errorf("invalid URL")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid URL: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("only http and https URLs are supported")
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return "", fmt.Errorf("URL must include a hostname")
	}
	if isBlockedHostname(host) {
		return "", fmt.Errorf("host %q is not allowed", host)
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		if !isPublicAddr(addr) {
			return "", fmt.Errorf("non-public IP addresses are not allowed")
		}
		return parsed.String(), nil
	}

	// Skip local DNS resolution when an explicit media proxy is configured so
	// ISP-blocked/poisoned domains (e.g. TikTok) are resolved remotely by the proxy.
	if resolveProxyURL(parsed.String()) != "" {
		return parsed.String(), nil
	}

	lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := lookupIPAddrs(lookupCtx, host)
	if err != nil || len(addrs) == 0 {
		return "", fmt.Errorf("could not resolve host %q", host)
	}
	for _, addr := range addrs {
		if !isPublicAddr(addr) {
			return "", fmt.Errorf("host %q resolves to a non-public IP address", host)
		}
	}
	return parsed.String(), nil
}

func isBlockedHostname(host string) bool {
	if host == "localhost" || host == "localhost.localdomain" {
		return true
	}
	for _, suffix := range []string{".localhost", ".local", ".internal", ".arpa"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func isPublicAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return false
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() ||
		cgnatPrefix.Contains(addr) {
		return false
	}
	return addr.IsGlobalUnicast()
}

func acquireYTDLP(ctx context.Context) (func(), error) {
	select {
	case ytdlpSem <- struct{}{}:
		return func() { <-ytdlpSem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func probeMedia(ctx context.Context, mediaURL string) (*ytdlpMeta, error) {
	release, err := acquireYTDLP(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	args := []string{"-J", "--no-playlist", "--no-warnings", "--skip-download", "--no-check-formats", "--socket-timeout", "15"}
	args = append(args, potProviderArgs()...)
	args = append(args, cookieArgs()...)
	args = append(args, proxyArgs(mediaURL)...)
	args = append(args, "--", mediaURL)

	cmd := exec.CommandContext(probeCtx, ytdlpBin, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("probe failed: %v\n%s", err, truncateOutput(string(output)))
	}

	raw := extractJSONObject(output)
	if len(raw) == 0 {
		return nil, fmt.Errorf("probe returned no metadata")
	}

	var meta ytdlpMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, fmt.Errorf("parse metadata failed: %w", err)
	}
	if meta.IsLive {
		return nil, fmt.Errorf("live streams are not supported")
	}
	if strings.TrimSpace(meta.Title) == "" {
		meta.Title = hostFallbackTitle(mediaURL)
	}
	return &meta, nil
}

func extractJSONObject(b []byte) []byte {
	start := strings.IndexByte(string(b), '{')
	end := strings.LastIndexByte(string(b), '}')
	if start < 0 || end <= start {
		return nil
	}
	return b[start : end+1]
}

func hostFallbackTitle(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return "Media"
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

func isVideoExt(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case "mp4", "webm", "mkv", "mov", "m4v", "flv", "avi", "3gp", "ts":
		return true
	default:
		return false
	}
}

func isAudioExt(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case "mp3", "m4a", "aac", "opus", "ogg", "oga", "wav", "flac", "weba":
		return true
	default:
		return false
	}
}

func formatHasVideo(f ytdlpFormat) bool {
	if strings.EqualFold(f.VCodec, "none") {
		return false
	}
	if f.VCodec != "" || f.Height > 0 {
		return true
	}
	if f.VideoExt != "" && !strings.EqualFold(f.VideoExt, "none") {
		return true
	}
	if !strings.EqualFold(f.VideoExt, "none") && isVideoExt(f.Ext) {
		return true
	}
	return false
}

func formatHasAudio(f ytdlpFormat) bool {
	if strings.EqualFold(f.ACodec, "none") {
		return false
	}
	if f.ACodec != "" {
		return true
	}
	if f.AudioExt != "" && !strings.EqualFold(f.AudioExt, "none") {
		return true
	}
	return !strings.EqualFold(f.AudioExt, "none") && isAudioExt(f.Ext)
}

func estimateFormatBytes(f ytdlpFormat, duration float64) int64 {
	if f.Filesize > 0 {
		return f.Filesize
	}
	if f.FilesizeApprox > 0 {
		return f.FilesizeApprox
	}
	rate := f.TBR
	if rate <= 0 {
		rate = f.ABR
	}
	if rate > 0 && duration > 0 {
		return int64((rate * 1000 / 8) * duration)
	}
	return 0
}

func estimateBestAudioBytes(formats []ytdlpFormat, duration float64) int64 {
	var best int64
	for _, f := range formats {
		if !formatHasAudio(f) || formatHasVideo(f) {
			continue
		}
		est := estimateFormatBytes(f, duration)
		if est > 0 && (best == 0 || est < best) {
			best = est
		}
	}
	if best == 0 && duration > 0 {
		best = int64(duration * 128000 / 8)
	}
	return best
}

func makeOption(label, kind, formatSpec, sortSpec, audioBitrate string, estBytes int64) dlOption {
	label = truncateRunes(strings.TrimSpace(label), maxPollLabelRunes)
	return dlOption{
		Label:        label,
		LabelHash:    sha256.Sum256([]byte(label)),
		Kind:         kind,
		FormatSpec:   formatSpec,
		SortSpec:     sortSpec,
		AudioBitrate: audioBitrate,
		EstBytes:     estBytes,
	}
}

func buildQualityOptions(meta *ytdlpMeta, maxBytes int64) []dlOption {
	if meta == nil {
		meta = &ytdlpMeta{}
	}
	if maxBytes <= 0 {
		maxBytes = maxFileSize
	}

	hasVideo := false
	hasHeight := false
	for _, f := range meta.Formats {
		if formatHasVideo(f) {
			hasVideo = true
			if f.Height > 0 {
				hasHeight = true
			}
		}
	}

	var videoOpts []dlOption
	if hasVideo {
		audioBytes := estimateBestAudioBytes(meta.Formats, meta.Duration)
		tiers := []struct {
			maxH int
			minH int
		}{
			{1080, 720},
			{720, 480},
			{480, 360},
			{360, 0},
		}

		if hasHeight {
			var allTierOpts []dlOption
			for _, tier := range tiers {
				var minEst int64
				matched := false
				for _, f := range meta.Formats {
					if !formatHasVideo(f) || f.Height <= tier.minH || f.Height > tier.maxH {
						continue
					}
					matched = true
					est := estimateFormatBytes(f, meta.Duration)
					if est > 0 && !formatHasAudio(f) {
						est += audioBytes
					}
					if est > 0 && (minEst == 0 || est < minEst) {
						minEst = est
					}
				}
				if !matched {
					continue
				}
				label := fmt.Sprintf("🎬 Video · %dp", tier.maxH)
				if minEst > 0 {
					label = fmt.Sprintf("🎬 Video · %dp (~%s)", tier.maxH, formatSize(minEst))
				}
				opt := makeOption(
					label,
					"video",
					fmt.Sprintf("bestvideo[height<=%d][vcodec^=avc]+bestaudio[acodec^=mp4a]/best[height<=%d][vcodec^=avc]/bestvideo[height<=%d][vcodec!=none]+bestaudio[acodec!=none]/best[height<=%d][vcodec!=none]/best[vcodec!=none]", tier.maxH, tier.maxH, tier.maxH, tier.maxH),
					fmt.Sprintf("vcodec:h264,acodec:aac,res:%d,ext:mp4:m4a", tier.maxH),
					"",
					minEst,
				)
				allTierOpts = append(allTierOpts, opt)
				if minEst == 0 || minEst <= maxBytes {
					videoOpts = append(videoOpts, opt)
				}
			}
			// Keep the smallest tier if every estimate exceeded maxBytes so the user still has a video choice.
			if len(videoOpts) == 0 && len(allTierOpts) > 0 {
				videoOpts = append(videoOpts, allTierOpts[len(allTierOpts)-1])
			}
		} else {
			var bestEst int64
			for _, f := range meta.Formats {
				if !formatHasVideo(f) {
					continue
				}
				est := estimateFormatBytes(f, meta.Duration)
				if est > 0 && !formatHasAudio(f) {
					est += audioBytes
				}
				if est > 0 && (bestEst == 0 || est < bestEst) {
					bestEst = est
				}
			}
			label := "🎬 Video · Best"
			if bestEst > 0 {
				label = fmt.Sprintf("🎬 Video · Best (~%s)", formatSize(bestEst))
			}
			videoOpts = append(videoOpts, makeOption(
				label,
				"video",
				"bestvideo[vcodec^=avc]+bestaudio[acodec^=mp4a]/best[vcodec^=avc]/bestvideo[vcodec!=none]+bestaudio[acodec!=none]/best[vcodec!=none]/best",
				"vcodec:h264,acodec:aac,ext:mp4:m4a",
				"",
				bestEst,
			))
		}
	}

	opts := append([]dlOption(nil), videoOpts...)

	est320 := int64(0)
	est128 := int64(0)
	if meta.Duration > 0 {
		est320 = int64(meta.Duration * 320000 / 8)
		est128 = int64(meta.Duration * 128000 / 8)
	}
	highLabel := "🎵 Audio · MP3 High (320k)"
	if est320 > 0 {
		highLabel = fmt.Sprintf("🎵 Audio · MP3 High (~%s)", formatSize(est320))
	}
	compactLabel := "🎵 Audio · MP3 Compact (128k)"
	if est128 > 0 {
		compactLabel = fmt.Sprintf("🎵 Audio · MP3 Compact (~%s)", formatSize(est128))
	}
	opts = append(opts,
		makeOption(highLabel, "audio", "bestaudio/best", "", "320K", est320),
		makeOption(compactLabel, "audio", "bestaudio/best", "", "128K", est128),
	)
	return deduplicateOptions(opts)
}

func deduplicateOptions(opts []dlOption) []dlOption {
	seen := make(map[string]bool, len(opts))
	out := make([]dlOption, 0, len(opts))
	for _, opt := range opts {
		if seen[opt.Label] {
			continue
		}
		seen[opt.Label] = true
		out = append(out, opt)
	}
	return out
}

func presetToOption(preset string) (dlOption, bool) {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "audio", "mp3":
		return makeOption("🎵 Audio · MP3", "audio", "bestaudio/best", "", "0", 0), true
	case "video", "mp4", "best":
		return makeOption("🎬 Video · Best", "video",
			"bestvideo[height<=720][vcodec^=avc]+bestaudio[acodec^=mp4a]/best[height<=720][vcodec^=avc]/bestvideo[height<=720][vcodec!=none]+bestaudio[acodec!=none]/best[height<=720][vcodec!=none]/best[vcodec!=none]",
			"vcodec:h264,acodec:aac,res:720,ext:mp4:m4a", "", 0), true
	case "1080p", "1080":
		return makeOption("🎬 Video · 1080p", "video",
			"bestvideo[height<=1080][vcodec^=avc]+bestaudio[acodec^=mp4a]/best[height<=1080][vcodec^=avc]/bestvideo[height<=1080][vcodec!=none]+bestaudio[acodec!=none]/best[height<=1080][vcodec!=none]/best[vcodec!=none]",
			"vcodec:h264,acodec:aac,res:1080,ext:mp4:m4a", "", 0), true
	case "720p", "720":
		return makeOption("🎬 Video · 720p", "video",
			"bestvideo[height<=720][vcodec^=avc]+bestaudio[acodec^=mp4a]/best[height<=720][vcodec^=avc]/bestvideo[height<=720][vcodec!=none]+bestaudio[acodec!=none]/best[height<=720][vcodec!=none]/best[vcodec!=none]",
			"vcodec:h264,acodec:aac,res:720,ext:mp4:m4a", "", 0), true
	case "480p", "480":
		return makeOption("🎬 Video · 480p", "video",
			"bestvideo[height<=480][vcodec^=avc]+bestaudio[acodec^=mp4a]/best[height<=480][vcodec^=avc]/bestvideo[height<=480][vcodec!=none]+bestaudio[acodec!=none]/best[height<=480][vcodec!=none]/best[vcodec!=none]",
			"vcodec:h264,acodec:aac,res:480,ext:mp4:m4a", "", 0), true
	case "360p", "360":
		return makeOption("🎬 Video · 360p", "video",
			"bestvideo[height<=360][vcodec^=avc]+bestaudio[acodec^=mp4a]/best[height<=360][vcodec^=avc]/bestvideo[height<=360][vcodec!=none]+bestaudio[acodec!=none]/best[height<=360][vcodec!=none]/best[vcodec!=none]",
			"vcodec:h264,acodec:aac,res:360,ext:mp4:m4a", "", 0), true
	default:
		return dlOption{}, false
	}
}

func downloadOption(ctx context.Context, mediaURL string, opt dlOption) (*mediaFile, error) {
	release, err := acquireYTDLP(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	tmpDir, err := os.MkdirTemp("", "sonicos-ytdlp-*")
	if err != nil {
		return nil, err
	}

	outputTemplate := filepath.Join(tmpDir, "media.%(ext)s")
	commonArgs := []string{
		"-o", outputTemplate,
		"--no-playlist",
		"--playlist-items", "1",
		"--match-filter", "!is_live",
		"--no-warnings",
		"--max-filesize", "2G",
		"-N", "4",
		"--socket-timeout", "15",
		"--no-part",
	}
	commonArgs = append(commonArgs, potProviderArgs()...)
	commonArgs = append(commonArgs, cookieArgs()...)
	commonArgs = append(commonArgs, proxyArgs(mediaURL)...)

	var args []string
	if opt.Kind == "audio" {
		bitrate := opt.AudioBitrate
		if bitrate == "" {
			bitrate = "0"
		}
		formatSpec := opt.FormatSpec
		if formatSpec == "" {
			formatSpec = "bestaudio/best"
		}
		args = append(args,
			"-f", formatSpec,
			"--extract-audio",
			"--audio-format", "mp3",
			"--audio-quality", bitrate,
			"--postprocessor-args", "ExtractAudio+ffmpeg:-threads 0",
		)
	} else {
		formatSpec := opt.FormatSpec
		if formatSpec == "" {
			formatSpec = "bestvideo[height<=720][vcodec^=avc]+bestaudio[acodec^=mp4a]/best[height<=720][vcodec^=avc]/bestvideo[height<=720][vcodec!=none]+bestaudio[acodec!=none]/best[height<=720][vcodec!=none]/best[vcodec!=none]"
		}
		args = append(args, "-f", formatSpec)
		if opt.SortSpec != "" {
			args = append(args, "-S", opt.SortSpec)
		}
		args = append(args,
			"--merge-output-format", "mp4",
			"--postprocessor-args", "Merger+ffmpeg:-movflags +faststart",
		)
	}
	args = append(args, commonArgs...)
	args = append(args, "--", mediaURL)

	cmd := exec.CommandContext(ctx, ytdlpBin, args...)
	cmd.Dir = tmpDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		if opt.Kind != "audio" && strings.Contains(string(output), "Requested format is not available") {
			fallbackArgs := []string{
				"-f", "best[vcodec!=none]/best",
				"--merge-output-format", "mp4",
				"--postprocessor-args", "Merger+ffmpeg:-movflags +faststart",
			}
			fallbackArgs = append(fallbackArgs, commonArgs...)
			fallbackArgs = append(fallbackArgs, "--", mediaURL)
			fbCmd := exec.CommandContext(ctx, ytdlpBin, fallbackArgs...)
			fbCmd.Dir = tmpDir
			fbOut, fbErr := fbCmd.CombinedOutput()
			if fbErr != nil {
				_ = os.RemoveAll(tmpDir)
				return nil, fmt.Errorf("yt-dlp failed: %v\n%s", fbErr, truncateOutput(string(fbOut)))
			}
		} else if !errors.Is(err, context.Canceled) {
			_ = os.RemoveAll(tmpDir)
			return nil, fmt.Errorf("yt-dlp failed: %v\n%s", err, truncateOutput(string(output)))
		} else {
			_ = os.RemoveAll(tmpDir)
			return nil, err
		}
	}

	path, err := firstMediaFile(tmpDir)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, err
	}
	mimeType := "video/mp4"
	if opt.Kind == "audio" {
		mimeType = "audio/mpeg"
	}
	mf, ferr := finalizeMediaChecked(ctx, path, mimeType, opt.Kind == "video")
	if ferr != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, ferr
	}
	mf.cleanup = func() { _ = os.RemoveAll(tmpDir) }
	return mf, nil
}

func firstMediaFile(dir string) (string, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("failed to read downloaded file: %w", err)
	}
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		name := f.Name()
		lower := strings.ToLower(name)
		if strings.HasSuffix(lower, ".part") ||
			strings.HasSuffix(lower, ".ytdl") ||
			strings.HasSuffix(lower, ".info.json") ||
			strings.HasSuffix(lower, ".temp") {
			continue
		}
		return filepath.Join(dir, name), nil
	}
	return "", fmt.Errorf("no file downloaded (file may exceed 2 GB limit)")
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max <= 3 {
		return string(runes[:max])
	}
	return string(runes[:max-3]) + "..."
}

func formatDuration(seconds float64) string {
	total := int(seconds + 0.5)
	if total <= 0 {
		return ""
	}
	h := total / 3600
	m := (total % 3600) / 60
	sec := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%02d:%02d", m, sec)
}

func formatPollTitle(title string, duration float64) string {
	clean := strings.TrimSpace(title)
	if clean == "" {
		clean = "Media"
	}
	dur := formatDuration(duration)
	if dur != "" {
		suffix := fmt.Sprintf(" (%s)", dur)
		return "📥 " + truncateRunes(clean, 80) + suffix
	}
	return "📥 " + truncateRunes(clean, 80)
}
