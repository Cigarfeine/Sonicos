package whatsapp

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/dispatcher"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/polymorfa/hypermeow/types/events"
)

// processJob wraps processMessage with durable queue accounting when a message
// queue is configured. The claim is atomic, so a message delivered both via the
// in-memory channel and via the recovery sweeper is processed exactly once.
func (b *Bot) processJob(ctx context.Context, evt *events.Message) error {
	if evt == nil || evt.Message == nil {
		return nil
	}
	if b.jobProc == nil {
		return b.processMessage(ctx, evt)
	}
	return b.jobProc.Process(ctx, evt)
}

func (b *Bot) rememberSoundSticker(ctx context.Context, chatJID, messageID string, msg *waE2E.Message) {
	if b.audioCache == nil || msg == nil {
		return
	}
	b.audioCache.Remember(ctx, b.moderation, chatJID, messageID, msg)
}

var quotedAudioCommands = map[string]struct{}{
	"steal":        {},
	"take":         {},
	"rebrand":      {},
	"extract":      {},
	"toaudio":      {},
	"mp3":          {},
	"tovideo":      {},
	"mp4":          {},
	"dub":          {},
	"audiosticker": {},
	"stdio":        {},
	"sticker":      {},
	"s":            {},
	"sreact":       {},
	"sr":           {},
	"bansticker":   {},
	"blsticker":    {},
	"blocksticker": {},
	"unbansticker": {},
	"unblsticker":  {},
	"allowsticker": {},
	"mix":          {},
	"merge":        {},
	"voice":        {},
	"sound":        {},
}

func maybeNeedsQuotedStickerAudio(text string) bool {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 {
		return false
	}
	first := fields[0]
	r, _ := utf8.DecodeRuneInString(first)
	if unicode.IsLetter(r) || unicode.IsDigit(r) {
		return false
	}
	cmdWord := strings.TrimFunc(strings.ToLower(first), func(ch rune) bool {
		return !unicode.IsLetter(ch) && !unicode.IsDigit(ch)
	})
	_, ok := quotedAudioCommands[cmdWord]
	return ok
}

func (b *Bot) hydrateQuotedSoundSticker(ctx context.Context, msg *command.Message) {
	if b.audioCache == nil || msg == nil || msg.StickerAudioSource != nil {
		return
	}
	if msg.QuotedMessageID == "" && msg.QuotedSticker == nil {
		return
	}
	var quotedSHA string
	if msg.QuotedSticker != nil {
		quotedSHA = msg.QuotedSticker.FileSHA256
	}
	cachedAudio := b.audioCache.LookupMemory(msg.Chat, msg.QuotedMessageID, quotedSHA)
	if cachedAudio == nil && (msg.QuotedSticker != nil || maybeNeedsQuotedStickerAudio(msg.Text)) {
		cachedAudio = b.audioCache.Lookup(ctx, b.moderation, msg.Chat, msg.QuotedMessageID, quotedSHA)
	}
	if cachedAudio == nil {
		return
	}
	src := newAudioMediaSource(b.client, cachedAudio)
	if src == nil {
		return
	}
	msg.StickerAudioSource = src
	if msg.QuotedSticker != nil {
		msg.QuotedSticker.IsAudioSticker = true
		if msg.QuotedSticker.AudioSHA256 == "" && len(cachedAudio.GetFileSHA256()) > 0 {
			msg.QuotedSticker.AudioSHA256 = hex.EncodeToString(cachedAudio.GetFileSHA256())
		}
	}
}

func (b *Bot) processMessage(ctx context.Context, evt *events.Message) error {
	start := time.Now()
	b.rememberSoundSticker(ctx, evt.Info.Chat.String(), string(evt.Info.ID), evt.Message)

	message, ok := DecodeMessage(b.client, evt)
	if !ok {
		return nil
	}
	message.ModerationStore = b.moderation
	if b.groups != nil {
		message.GroupService = b.groups
	}
	b.hydrateQuotedSoundSticker(ctx, &message)

	reply := func(ctx context.Context, response command.Reply) error {
		var outgoing *waE2E.Message
		var err error
		switch {
		case response.StickerReaction != nil:
			outgoing, err = b.encodeStickerReaction(ctx, *response.StickerReaction, evt.Info.Chat)
		case response.Video != nil:
			outgoing, err = b.encodeVideoReply(ctx, *response.Video, evt)
		case response.VideoNote != nil:
			outgoing, err = b.encodeVideoNoteReply(ctx, *response.VideoNote, evt)
		case response.Image != nil:
			outgoing, err = b.encodeImageReply(ctx, *response.Image, evt)
		case response.Audio != nil:
			outgoing, err = b.encodeAudioReply(ctx, *response.Audio, evt)
		case response.Sticker != nil:
			outgoing, err = b.encodeSticker(ctx, *response.Sticker, evt)
		default:
			if response.Text == "" {
				return fmt.Errorf("reply must contain text or media")
			}
			outgoing = EncodeQuotedReply(evt, response.Text, response.Mentions...)
		}
		if err != nil {
			return err
		}

		sendStart := time.Now()
		resp, sent, state, err := b.sender.Send(ctx, evt.Info.Chat, outgoing)
		sendElapsed := time.Since(sendStart)
		totalElapsed := time.Since(start)
		if err != nil {
			if state == dispatcher.StateUnknown {
				return fmt.Errorf("send reply (unknown outcome, not retried): %w", err)
			}
			return fmt.Errorf("send reply: %w", err)
		}
		if b.logger != nil {
			attrs := []any{
				"chat", evt.Info.Chat.String(),
				"message_id", string(evt.Info.ID),
				"state", string(state),
				"total_ms", totalElapsed.Milliseconds(),
				"send_ms", sendElapsed.Milliseconds(),
				"wa_queue_ms", resp.DebugTimings.Queue.Milliseconds(),
				"wa_get_devices_ms", resp.DebugTimings.GetDevices.Milliseconds(),
				"wa_group_encrypt_ms", resp.DebugTimings.GroupEncrypt.Milliseconds(),
				"wa_peer_encrypt_ms", resp.DebugTimings.PeerEncrypt.Milliseconds(),
				"wa_send_ms", resp.DebugTimings.Send.Milliseconds(),
				"wa_resp_ms", resp.DebugTimings.Resp.Milliseconds(),
				"wa_retry_ms", resp.DebugTimings.Retry.Milliseconds(),
			}
			if totalElapsed >= 500*time.Millisecond {
				b.logger.Info("slow WhatsApp reply timing", attrs...)
			} else {
				b.logger.Debug("WhatsApp reply timing", attrs...)
			}
		}
		b.rememberSoundSticker(ctx, evt.Info.Chat.String(), string(resp.ID), sent)
		return nil
	}
	return b.processor.Handle(ctx, message, reply)
}
