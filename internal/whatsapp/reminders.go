package whatsapp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/polymorfa/hypermeow/types"
	"google.golang.org/protobuf/proto"
)

func (b *Bot) dispatchDueReminders(ctx context.Context) {
	if b == nil || b.moderation == nil || b.client == nil || !b.client.IsConnected() {
		return
	}
	reminders, err := b.moderation.PopDueReminders(ctx, time.Now().Unix(), 20)
	if err != nil {
		if b.logger != nil {
			b.logger.Warn("pop due reminders", "error", err)
		}
		return
	}
	for _, r := range reminders {
		chatJID, err := types.ParseJID(r.ChatJID)
		if err != nil || chatJID.IsEmpty() {
			if b.logger != nil {
				b.logger.Warn("invalid reminder chat jid", "id", r.ID, "chat", r.ChatJID, "error", err)
			}
			continue
		}
		var bld strings.Builder
		bld.WriteString("⏰ *Reminder*")
		var mentions []string
		if creator := strings.TrimSpace(r.CreatorJID); creator != "" {
			if cj, err := types.ParseJID(creator); err == nil && cj.User != "" {
				bld.WriteString(" for @")
				bld.WriteString(cj.User)
				mentions = append(mentions, cj.String())
			}
		}
		bld.WriteString("\n\n")
		bld.WriteString(strings.TrimSpace(r.Text))
		if r.IntervalSec > 0 {
			bld.WriteString(fmt.Sprintf("\n\n_Repeats every %s_", formatReminderInterval(r.IntervalSec)))
		}
		ext := &waE2E.ExtendedTextMessage{
			Text: proto.String(bld.String()),
		}
		if len(mentions) > 0 {
			ext.ContextInfo = &waE2E.ContextInfo{MentionedJID: mentions}
		}
		sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err = b.client.SendMessage(sendCtx, chatJID, &waE2E.Message{ExtendedTextMessage: ext})
		cancel()
		if err != nil && b.logger != nil {
			b.logger.Warn("send due reminder", "id", r.ID, "chat", r.ChatJID, "error", err)
		}
	}
}

func formatReminderInterval(sec int64) string {
	d := time.Duration(sec) * time.Second
	switch {
	case d%(7*24*time.Hour) == 0:
		return fmt.Sprintf("%dw", d/(7*24*time.Hour))
	case d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	default:
		return d.String()
	}
}
