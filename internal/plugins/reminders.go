package plugins

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
)

func init() {
	for _, cmd := range []command.Command{
		{
			Name:        "remind",
			Aliases:     []string{"reminder", "rem"},
			Category:    "Group (Members)",
			Description: "Schedule a one-off or recurring reminder (e.g. !remind 2h Check deploy | !remind every 1d Standup)",
			Handler:     remindCmd,
		},
		{
			Name:        "reminders",
			Category:    "Group (Members)",
			Description: "List active scheduled reminders in this chat",
			Handler:     listRemindersCmd,
		},
	} {
		command.Register(cmd)
	}
}

func remindCmd(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	if msg.ModerationStore == nil {
		return reply(ctx, command.Reply{Text: "Reminder storage is unavailable right now."})
	}
	if len(args) == 0 {
		return reply(ctx, command.Reply{Text: reminderUsageText()})
	}

	first := strings.ToLower(strings.TrimSpace(args[0]))
	switch first {
	case "list", "ls", "status":
		return listRemindersCmd(ctx, msg, args[1:], reply)
	case "del", "delete", "cancel", "rm", "remove":
		return deleteReminderCmd(ctx, msg, args[1:], reply)
	case "every", "repeat":
		return scheduleRecurringReminder(ctx, msg, args[1:], reply)
	default:
		return scheduleOneOffReminder(ctx, msg, args, reply)
	}
}

func listRemindersCmd(ctx context.Context, msg command.Message, _ []string, reply command.ReplyFunc) error {
	if msg.ModerationStore == nil {
		return reply(ctx, command.Reply{Text: "Reminder storage is unavailable right now."})
	}
	reminders, err := msg.ModerationStore.ListReminders(ctx, msg.Chat)
	if err != nil {
		slog.Error("list reminders", "chat", msg.Chat, "error", err)
		return reply(ctx, command.Reply{Text: "Couldn't load reminders right now."})
	}
	if len(reminders) == 0 {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("No active reminders in this chat.\n\n%s", reminderUsageText())})
	}

	now := time.Now()
	var b strings.Builder
	fmt.Fprintf(&b, "*ACTIVE REMINDERS (%d)*\n%s\n\n", len(reminders), helpMenuRule)
	for _, r := range reminders {
		shortID := r.ID
		if len(shortID) > 6 {
			shortID = shortID[:6]
		}
		fireAt := time.Unix(r.FireAt, 0)
		in := fireAt.Sub(now)
		whenLabel := "due now"
		if in > time.Second {
			whenLabel = "in " + formatDurationShort(in)
		}
		repeatNote := ""
		if r.IntervalSec > 0 {
			repeatNote = fmt.Sprintf(" (every %s)", formatDurationShort(time.Duration(r.IntervalSec)*time.Second))
		}
		fmt.Fprintf(&b, "> `%s` · *%s*%s — %s\n", shortID, whenLabel, repeatNote, strings.TrimSpace(r.Text))
	}
	fmt.Fprintf(&b, "\n_Run `%sremind cancel <id>` to remove_", botPrefix())
	return reply(ctx, command.Reply{Text: b.String()})
}

func deleteReminderCmd(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: %sremind cancel <id>", botPrefix())})
	}
	idPrefix := strings.TrimSpace(args[0])

	if msg.Group {
		existing, err := msg.ModerationStore.ListReminders(ctx, msg.Chat)
		if err != nil {
			slog.Error("list reminders before delete", "chat", msg.Chat, "error", err)
			return reply(ctx, command.Reply{Text: "Couldn't verify reminder ownership right now."})
		}
		var target *command.Reminder
		lowPrefix := strings.ToLower(idPrefix)
		for i := range existing {
			if strings.EqualFold(existing[i].ID, lowPrefix) || strings.HasPrefix(strings.ToLower(existing[i].ID), lowPrefix) {
				target = &existing[i]
				break
			}
		}
		if target != nil && target.CreatorJID != msg.Sender {
			if msg.GroupService == nil {
				return reply(ctx, command.Reply{Text: "Only group admins can cancel someone else's reminder."})
			}
			info, err := msg.GroupService.GetInfo(ctx, msg.Chat)
			if err != nil || !isParticipantAdmin(info, msg.Sender) {
				return reply(ctx, command.Reply{Text: "Only group admins or the reminder creator can cancel this reminder."})
			}
		}
	}

	deleted, err := msg.ModerationStore.DeleteReminder(ctx, msg.Chat, idPrefix)
	if err != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Couldn't cancel reminder: %v", err)})
	}
	if !deleted {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("No reminder matching `%s` found in this chat.", idPrefix)})
	}
	return reply(ctx, command.Reply{Text: fmt.Sprintf("Cancelled reminder `%s`.", idPrefix)})
}

func scheduleRecurringReminder(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	if msg.Group {
		if _, ok, err := requireGroupAdmin(ctx, msg, reply, false); !ok || err != nil {
			return err
		}
	}
	if len(args) < 2 {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: %sremind every <duration> <message> (minimum 10m)", botPrefix())})
	}
	d, err := parseDurationExpr(args[0])
	if err != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Invalid interval %q: %v", args[0], err)})
	}
	if d < 10*time.Minute {
		return reply(ctx, command.Reply{Text: "Recurring reminders must be at least *10m* apart."})
	}
	if d > 365*24*time.Hour {
		return reply(ctx, command.Reply{Text: "Recurring interval cannot exceed 365 days."})
	}
	text := strings.TrimSpace(strings.Join(args[1:], " "))
	if text == "" {
		return reply(ctx, command.Reply{Text: "Please provide a reminder message."})
	}
	if len([]rune(text)) > 400 {
		return reply(ctx, command.Reply{Text: "Reminder message must be 400 characters or fewer."})
	}
	return saveReminder(ctx, msg, d, int64(d.Seconds()), text, reply)
}

func scheduleOneOffReminder(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	if len(args) < 2 {
		return reply(ctx, command.Reply{Text: reminderUsageText()})
	}
	d, err := parseDurationExpr(args[0])
	if err != nil {
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Invalid duration %q (examples: 30m, 2h30m, 1d, 1w).", args[0])})
	}
	if d < 10*time.Second || d > 365*24*time.Hour {
		return reply(ctx, command.Reply{Text: "Reminder delay must be between 10s and 365d."})
	}
	text := strings.TrimSpace(strings.Join(args[1:], " "))
	if text == "" {
		return reply(ctx, command.Reply{Text: "Please provide a reminder message."})
	}
	if len([]rune(text)) > 400 {
		return reply(ctx, command.Reply{Text: "Reminder message must be 400 characters or fewer."})
	}
	return saveReminder(ctx, msg, d, 0, text, reply)
}

func saveReminder(ctx context.Context, msg command.Message, delay time.Duration, intervalSec int64, text string, reply command.ReplyFunc) error {
	now := time.Now()
	id := newReminderID()
	r := command.Reminder{
		ID:          id,
		ChatJID:     msg.Chat,
		CreatorJID:  msg.Sender,
		Text:        text,
		FireAt:      now.Add(delay).Unix(),
		IntervalSec: intervalSec,
		CreatedAt:   now.Unix(),
	}
	if err := msg.ModerationStore.AddReminder(ctx, r); err != nil {
		slog.Error("save reminder", "chat", msg.Chat, "error", err)
		return reply(ctx, command.Reply{Text: "Couldn't save that reminder right now."})
	}
	shortID := id
	if len(shortID) > 6 {
		shortID = shortID[:6]
	}
	if intervalSec > 0 {
		return reply(ctx, command.Reply{
			Text: fmt.Sprintf("Recurring reminder `%s` scheduled: every *%s* — %s", shortID, formatDurationShort(delay), text),
		})
	}
	return reply(ctx, command.Reply{
		Text: fmt.Sprintf("Reminder `%s` scheduled for *%s* from now — %s", shortID, formatDurationShort(delay), text),
	})
}

func reminderUsageText() string {
	p := botPrefix()
	return fmt.Sprintf(
		"*REMINDERS*\n%s\n\n> `%sremind 30m Push hotfix`\n> `%sremind 2h30m Team sync`\n> `%sremind every 1d Daily standup` _(admins)_\n> `%sreminders` · `%sremind cancel <id>`",
		helpMenuRule, p, p, p, p, p,
	)
}

func newReminderID() string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}

// parseDurationExpr parses compound durations using s, m, h, d, and w suffixes
// (e.g. "45m", "2h30m", "3d", "1w").
func parseDurationExpr(raw string) (time.Duration, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, fmt.Errorf("duration is empty")
	}

	var total time.Duration
	i := 0
	for i < len(s) {
		startNum := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == startNum {
			return 0, fmt.Errorf("expected number at position %d", i)
		}
		val, err := strconv.ParseInt(s[startNum:i], 10, 64)
		if err != nil || val <= 0 {
			return 0, fmt.Errorf("invalid quantity %q", s[startNum:i])
		}
		if i >= len(s) {
			return 0, fmt.Errorf("missing duration unit (use s, m, h, d, or w)")
		}
		var mult time.Duration
		switch s[i] {
		case 's':
			mult = time.Second
		case 'm':
			mult = time.Minute
		case 'h':
			mult = time.Hour
		case 'd':
			mult = 24 * time.Hour
		case 'w':
			mult = 7 * 24 * time.Hour
		default:
			return 0, fmt.Errorf("unsupported unit %q (use s, m, h, d, w)", string(s[i]))
		}
		i++

		if val > int64(time.Duration(1<<63-1)/mult) {
			return 0, fmt.Errorf("duration too large")
		}
		part := time.Duration(val) * mult
		if total > time.Duration(1<<63-1)-part {
			return 0, fmt.Errorf("duration too large")
		}
		total += part
	}
	if total <= 0 {
		return 0, fmt.Errorf("duration must be positive")
	}
	return total, nil
}

func formatDurationShort(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	d = d.Round(time.Second)
	units := []struct {
		suffix string
		unit   time.Duration
	}{
		{"w", 7 * 24 * time.Hour},
		{"d", 24 * time.Hour},
		{"h", time.Hour},
		{"m", time.Minute},
		{"s", time.Second},
	}
	var parts []string
	for _, u := range units {
		if d >= u.unit {
			n := d / u.unit
			d %= u.unit
			parts = append(parts, fmt.Sprintf("%d%s", n, u.suffix))
			if len(parts) == 2 {
				break
			}
		}
	}
	if len(parts) == 0 {
		return "0s"
	}
	return strings.Join(parts, " ")
}
