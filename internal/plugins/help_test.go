package plugins

import (
	"bytes"
	"context"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/commands"
)

func TestHelpOverviewReturnsBannerAndCleanDirectory(t *testing.T) {
	msg := command.Message{
		Sender:     "15551234567@s.whatsapp.net",
		SenderName: "Alchemist",
	}

	var got command.Reply
	if err := help(context.Background(), msg, nil, func(_ context.Context, r command.Reply) error {
		got = r
		return nil
	}); err != nil {
		t.Fatalf("help returned error: %v", err)
	}

	if got.Image == nil || got.Image.Width != 1600 || got.Image.Height != 560 || len(got.Image.Thumb) == 0 {
		t.Fatalf("expected 1600x560 ImageReply banner, got %+v", got.Image)
	}
	if _, err := jpeg.Decode(bytes.NewReader(got.Image.Data)); err != nil {
		t.Fatalf("decoded invalid JPEG from !help: %v", err)
	}

	caption := got.Image.Caption
	for _, want := range []string{
		"*SONICOS // COMMAND INDEX*\n━━━━━━━━━━━━━━━━━━━━━",
		"── *Session Info* ──",
		"> *User:* Alchemist",
		"── *Core* ──",
		"`!help` — Menu & command guides",
		"`!git` — Website, main repo & QR banner",
		"── *Moderation & Shields* ──",
		"`!antiraid`",
		"`■ SONICOS ·",
	} {
		if !strings.Contains(caption, want) {
			t.Fatalf("expected !help caption to contain %q, got:\n%s", want, caption)
		}
	}

	// Main overview should stay compact without listing alias clutter inline.
	if strings.Contains(caption, "!blsticker") {
		t.Fatalf("did not expect noisy alias !blsticker in main overview, got:\n%s", caption)
	}
}

func TestHelpCategoryAndCommandLookup(t *testing.T) {
	var catReply command.Reply
	if err := help(context.Background(), command.Message{}, []string{"mod"}, func(_ context.Context, r command.Reply) error {
		catReply = r
		return nil
	}); err != nil {
		t.Fatalf("help(mod) error: %v", err)
	}
	if catReply.Image != nil {
		t.Fatal("expected category filter reply to be crisp fast text without banner")
	}
	if !strings.Contains(catReply.Text, "Moderation & Shields") || !strings.Contains(catReply.Text, "`!blsticker`") {
		t.Fatalf("expected aliases in category view, got:\n%s", catReply.Text)
	}

	var cmdReply command.Reply
	if err := help(context.Background(), command.Message{}, []string{"!remind"}, func(_ context.Context, r command.Reply) error {
		cmdReply = r
		return nil
	}); err != nil {
		t.Fatalf("help(!remind) error: %v", err)
	}
	if !strings.Contains(cmdReply.Text, "*!remind*") || !strings.Contains(cmdReply.Text, "`!reminder`") {
		t.Fatalf("expected command detail view with aliases for remind, got:\n%s", cmdReply.Text)
	}
}
