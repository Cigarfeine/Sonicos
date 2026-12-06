package moderation

import (
	"context"
	"database/sql"
	"reflect"
	"testing"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	_ "github.com/mattn/go-sqlite3"
)

func openTestSQLStore(t *testing.T) *SQLStore {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite3 :memory:: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := NewSQLStore(context.Background(), db, "sqlite3")
	if err != nil {
		t.Fatalf("NewSQLStore: %v", err)
	}
	return store
}

func TestSQLStoreGroupConfigShieldsAndBackground(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLStore(t)
	groupJID := "1203630001@g.us"

	// Default GroupConfig checks.
	defCfg, err := store.GetGroupConfig(ctx, groupJID)
	if err != nil {
		t.Fatalf("GetGroupConfig default: %v", err)
	}
	if !defCfg.BotEnabled || !defCfg.ModerationEnabled || defCfg.WelcomeTheme != "dark" || defCfg.GoodbyeEnabled {
		t.Fatalf("unexpected default GroupConfig: %+v", defCfg)
	}

	updates := map[string]string{
		"bot_enabled":            "0",
		"mod_enabled":            "0",
		"admin_only_commands":    "1",
		"disabled_commands":      `["tts","ptv"]`,
		"welcome_theme":          "light",
		"welcome_autodelete_sec": "300",
		"goodbye_enabled":        "1",
		"goodbye_text":           "See you around, {name}!",
		"anti_raid":              "1",
	}
	for k, v := range updates {
		if err := store.SetGroupConfigField(ctx, groupJID, k, v); err != nil {
			t.Fatalf("SetGroupConfigField(%s): %v", k, err)
		}
	}

	got, err := store.GetGroupConfig(ctx, groupJID)
	if err != nil {
		t.Fatalf("GetGroupConfig updated: %v", err)
	}
	if got.BotEnabled || got.ModerationEnabled || !got.AdminOnlyCommands {
		t.Fatalf("unexpected boolean config flags: %+v", got)
	}
	if !reflect.DeepEqual(got.DisabledCommands, []string{"tts", "ptv"}) {
		t.Fatalf("unexpected DisabledCommands: %+v", got.DisabledCommands)
	}
	if got.WelcomeTheme != "light" || got.WelcomeAutoDeleteSec != 300 || !got.GoodbyeEnabled || got.GoodbyeText != "See you around, {name}!" {
		t.Fatalf("unexpected welcome/goodbye config fields: %+v", got)
	}

	shields, err := store.GetShields(ctx, groupJID)
	if err != nil {
		t.Fatalf("GetShields: %v", err)
	}
	if !shields.AntiRaid {
		t.Fatal("expected AntiRaid shield enabled")
	}

	// Welcome background round-trip.
	sample := []byte{0xff, 0xd8, 0xff, 0xe0, 0x01, 0x02}
	if err := store.SetWelcomeBackground(ctx, groupJID, "image/jpeg", sample); err != nil {
		t.Fatalf("SetWelcomeBackground: %v", err)
	}
	bgData, bgMime, err := store.GetWelcomeBackground(ctx, groupJID)
	if err != nil {
		t.Fatalf("GetWelcomeBackground: %v", err)
	}
	if bgMime != "image/jpeg" || !reflect.DeepEqual(bgData, sample) {
		t.Fatalf("unexpected welcome background mime=%q len=%d", bgMime, len(bgData))
	}
	if err := store.ClearWelcomeBackground(ctx, groupJID); err != nil {
		t.Fatalf("ClearWelcomeBackground: %v", err)
	}
	cleared, _, err := store.GetWelcomeBackground(ctx, groupJID)
	if err != nil || len(cleared) != 0 {
		t.Fatalf("expected cleared welcome background, got len=%d err=%v", len(cleared), err)
	}
}

func TestSQLStoreActivityAndReminders(t *testing.T) {
	ctx := context.Background()
	store := openTestSQLStore(t)
	groupJID := "1203630002@g.us"

	for i := 0; i < 3; i++ {
		if err := store.RecordActivity(ctx, groupJID, "111@s.whatsapp.net", "Alice", i == 0); err != nil {
			t.Fatalf("RecordActivity Alice: %v", err)
		}
	}
	if err := store.RecordActivity(ctx, groupJID, "222@s.whatsapp.net", "Bob", false); err != nil {
		t.Fatalf("RecordActivity Bob: %v", err)
	}

	top, totalMsgs, totalStickers, err := store.GetTopActivity(ctx, groupJID, 5)
	if err != nil {
		t.Fatalf("GetTopActivity: %v", err)
	}
	if totalMsgs != 4 || totalStickers != 1 || len(top) != 2 {
		t.Fatalf("unexpected activity summary: msgs=%d stickers=%d len=%d", totalMsgs, totalStickers, len(top))
	}
	if top[0].DisplayName != "Alice" || top[0].Messages != 3 || top[0].Stickers != 1 {
		t.Fatalf("expected Alice #1 with 3 msgs / 1 sticker, got %+v", top[0])
	}

	now := time.Now().Unix()
	oneOff := command.Reminder{
		ID:         "abc11111",
		ChatJID:    groupJID,
		CreatorJID: "111@s.whatsapp.net",
		Text:       "One-shot reminder",
		FireAt:     now - 5,
		CreatedAt:  now - 60,
	}
	recurring := command.Reminder{
		ID:          "def22222",
		ChatJID:     groupJID,
		CreatorJID:  "222@s.whatsapp.net",
		Text:        "Recurring standup",
		FireAt:      now - 1,
		IntervalSec: 3600,
		CreatedAt:   now - 60,
	}
	if err := store.AddReminder(ctx, oneOff); err != nil {
		t.Fatalf("AddReminder oneOff: %v", err)
	}
	if err := store.AddReminder(ctx, recurring); err != nil {
		t.Fatalf("AddReminder recurring: %v", err)
	}

	listed, err := store.ListReminders(ctx, groupJID)
	if err != nil || len(listed) != 2 {
		t.Fatalf("expected 2 reminders listed, got len=%d err=%v", len(listed), err)
	}

	due, err := store.PopDueReminders(ctx, now, 10)
	if err != nil || len(due) != 2 {
		t.Fatalf("expected 2 due reminders popped, got len=%d err=%v", len(due), err)
	}

	// One-shot must be removed; recurring must be rescheduled ahead of now.
	afterPop, err := store.ListReminders(ctx, groupJID)
	if err != nil {
		t.Fatalf("ListReminders after pop: %v", err)
	}
	if len(afterPop) != 1 || afterPop[0].ID != "def22222" || afterPop[0].FireAt <= now {
		t.Fatalf("expected recurring reminder rescheduled > %d, got %+v", now, afterPop)
	}

	// Delete by ID prefix.
	deleted, err := store.DeleteReminder(ctx, groupJID, "def2")
	if err != nil || !deleted {
		t.Fatalf("DeleteReminder by prefix failed: deleted=%v err=%v", deleted, err)
	}
	remaining, err := store.ListReminders(ctx, groupJID)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected 0 remaining reminders, got len=%d err=%v", len(remaining), err)
	}
}
