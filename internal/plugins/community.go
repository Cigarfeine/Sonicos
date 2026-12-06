package plugins

import (
	"context"
	"fmt"
	"image"
	"log/slog"
	"strings"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/functions/welcomecard"
	"github.com/SafwanGanz/Sonicos/internal/shared"
)

func init() {
	command.Watch(watchGroupActivity)

	for _, cmd := range []command.Command{
		{
			Name:        "q",
			Aliases:     []string{"quote", "qc"},
			Category:    "Group (Members)",
			Description: "Turn a quoted message or text into an editorial quote card",
			Handler:     quoteCardCmd,
		},
		{
			Name:        "top",
			Aliases:     []string{"stats", "leaderboard", "lb"},
			Category:    "Group (Members)",
			Description: "Show the group activity leaderboard card",
			Handler:     groupTopCmd,
		},
	} {
		command.Register(cmd)
	}
}

var activityWriteSem = make(chan struct{}, 32)

func watchGroupActivity(_ context.Context, msg command.Message, _ command.ReplyFunc) error {
	if !msg.Group || msg.FromMe || msg.ModerationStore == nil {
		return nil
	}
	store := msg.ModerationStore
	chat := msg.Chat
	sender := msg.Sender
	senderName := msg.SenderName
	isSticker := msg.Sticker != nil

	select {
	case activityWriteSem <- struct{}{}:
		go func() {
			defer func() { <-activityWriteSem }()
			saveCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := store.RecordActivity(saveCtx, chat, sender, senderName, isSticker); err != nil {
				slog.Debug("record group activity", "chat", chat, "sender", sender, "error", err)
			}
		}()
	default:
		// Drop best-effort activity update under heavy DB backpressure so command lanes never stall.
	}
	return nil
}

func quoteCardCmd(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	quoteText := strings.TrimSpace(msg.QuotedText)
	targetJID := strings.TrimSpace(msg.QuotedSender)
	nameHint := ""

	if quoteText == "" {
		quoteText = strings.TrimSpace(strings.Join(args, " "))
		targetJID = msg.Sender
		nameHint = msg.SenderName
	} else if len(args) > 0 && targetJID != "" {
		// Allow overriding the quoted snippet while still attributing the replied member.
		quoteText = strings.TrimSpace(strings.Join(args, " "))
	}

	if quoteText == "" {
		return reply(ctx, command.Reply{
			Text: fmt.Sprintf("Reply to a text message with %sq, or pass custom text: %sq <quote>", botPrefix(), botPrefix()),
		})
	}
	if targetJID == "" {
		targetJID = msg.Sender
		nameHint = msg.SenderName
	} else if targetJID == msg.Sender && nameHint == "" {
		nameHint = msg.SenderName
	}

	authorName := nameHint
	var avatarImg image.Image
	if msg.ProfileLookup != nil {
		if resolved := strings.TrimSpace(msg.ProfileLookup.ResolvePublicName(ctx, msg.Chat, targetJID, nameHint)); resolved != "" && resolved != "New Member" {
			authorName = resolved
		}
		avatarImg = msg.ProfileLookup.FetchAvatar(ctx, msg.Chat, targetJID)
	}
	if strings.TrimSpace(authorName) == "" {
		authorName = "@" + jidUser(targetJID)
	}

	groupName := "SonicOS"
	if msg.Group && msg.GroupService != nil {
		if info, err := msg.GroupService.GetInfo(ctx, msg.Chat); err == nil && strings.TrimSpace(info.Name) != "" {
			groupName = info.Name
		}
	}

	themeMode := "dark"
	if msg.Group && msg.ModerationStore != nil {
		if cfg, err := msg.ModerationStore.GetGroupConfig(ctx, msg.Chat); err == nil && cfg.WelcomeTheme != "" {
			themeMode = cfg.WelcomeTheme
		}
	}

	release, err := shared.AcquireRenderSlot(ctx)
	if err != nil {
		return err
	}
	jpegData, thumbData, w, h, renderErr := welcomecard.GenerateQuoteJPEG(welcomecard.QuoteOptions{
		Quote:       quoteText,
		AuthorName:  authorName,
		GroupName:   groupName,
		AvatarImage: avatarImg,
		ThemeMode:   themeMode,
		Timestamp:   time.Now(),
	})
	release()
	if renderErr != nil {
		slog.Error("render quote card", "chat", msg.Chat, "error", renderErr)
		return reply(ctx, command.Reply{Text: "Couldn't render the quote card right now."})
	}

	return reply(ctx, command.Reply{
		Image: &command.ImageReply{
			Data:     jpegData,
			Thumb:    thumbData,
			MIMEType: "image/jpeg",
			Width:    uint32(w),
			Height:   uint32(h),
		},
	})
}

func groupTopCmd(ctx context.Context, msg command.Message, _ []string, reply command.ReplyFunc) error {
	info, ok, err := requireGroup(ctx, msg, reply)
	if !ok || err != nil {
		return err
	}
	if msg.ModerationStore == nil {
		return reply(ctx, command.Reply{Text: "Activity tracking storage is unavailable right now."})
	}

	entries, totalMsgs, totalStickers, err := msg.ModerationStore.GetTopActivity(ctx, msg.Chat, 7)
	if err != nil {
		slog.Error("get top activity", "chat", msg.Chat, "error", err)
		return reply(ctx, command.Reply{Text: "Couldn't load the activity leaderboard right now."})
	}
	if len(entries) == 0 {
		return reply(ctx, command.Reply{Text: "No group activity has been recorded yet. Chat a bit and check back soon!"})
	}

	cardEntries := make([]welcomecard.LeaderboardEntry, 0, len(entries))
	groupTitle := strings.ToUpper(strings.TrimSpace(info.Name))
	var cardCap strings.Builder
	fmt.Fprintf(&cardCap, "*TOP CONTRIBUTORS — %s*\n_%d messages · %d stickers tracked_\n\n`■ SONICOS`", groupTitle, totalMsgs, totalStickers)

	var fallbackCap strings.Builder
	fmt.Fprintf(&fallbackCap, "*TOP CONTRIBUTORS — %s*\n_%d messages · %d stickers tracked_\n", groupTitle, totalMsgs, totalStickers)

	for i, e := range entries {
		name := strings.TrimSpace(e.DisplayName)
		if msg.ProfileLookup != nil {
			if resolved := strings.TrimSpace(msg.ProfileLookup.ResolvePublicName(ctx, msg.Chat, e.UserJID, name)); resolved != "" && resolved != "New Member" {
				name = resolved
			}
		}
		if name == "" {
			name = jidUser(e.UserJID)
		}
		cardEntries = append(cardEntries, welcomecard.LeaderboardEntry{
			Name:     name,
			Messages: e.Messages,
			Stickers: e.Stickers,
		})
		fmt.Fprintf(&fallbackCap, "\n%d. *%s* — %d msgs (%d stickers)", i+1, name, e.Messages, e.Stickers)
	}

	var groupIcon image.Image
	if msg.ProfileLookup != nil {
		groupIcon = msg.ProfileLookup.FetchGroupIcon(ctx, msg.Chat)
	}
	themeMode := "dark"
	if cfg, err := msg.ModerationStore.GetGroupConfig(ctx, msg.Chat); err == nil && cfg.WelcomeTheme != "" {
		themeMode = cfg.WelcomeTheme
	}

	if release, slotErr := shared.AcquireRenderSlot(ctx); slotErr == nil {
		jpegData, thumbData, w, h, renderErr := welcomecard.GenerateLeaderboardJPEG(welcomecard.LeaderboardOptions{
			GroupName:     info.Name,
			GroupIcon:     groupIcon,
			TotalMessages: totalMsgs,
			TotalStickers: totalStickers,
			Entries:       cardEntries,
			ThemeMode:     themeMode,
		})
		release()
		if renderErr == nil && len(jpegData) > 0 {
			return reply(ctx, command.Reply{
				Image: &command.ImageReply{
					Data:     jpegData,
					Thumb:    thumbData,
					MIMEType: "image/jpeg",
					Width:    uint32(w),
					Height:   uint32(h),
					Caption:  cardCap.String(),
				},
			})
		} else if renderErr != nil {
			slog.Warn("render leaderboard card failed, falling back to text", "chat", msg.Chat, "error", renderErr)
		}
	}

	return reply(ctx, command.Reply{Text: fallbackCap.String()})
}
