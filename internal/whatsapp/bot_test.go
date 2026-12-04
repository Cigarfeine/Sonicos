package whatsapp

import (
	"testing"
	"time"

	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
)

func TestShouldIgnoreIncomingMessageSkewAndOfflineExpiry(t *testing.T) {
	base := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	now := base
	b := &Bot{
		acceptAfter: base,
		now:         func() time.Time { return now },
	}

	makeEvt := func(ts time.Time) *events.Message {
		evt := &events.Message{}
		evt.Info.Chat = types.NewJID("12345", types.GroupServer)
		evt.Info.Timestamp = ts
		return evt
	}

	// Message within 15s skew tolerance must be accepted.
	if reason, ignore := b.shouldIgnoreIncomingMessage(makeEvt(base.Add(-10 * time.Second))); ignore {
		t.Fatalf("expected message within skew tolerance to be accepted, got ignore=%v reason=%s", ignore, reason)
	}

	// Message older than 15s skew tolerance must be rejected.
	if reason, ignore := b.shouldIgnoreIncomingMessage(makeEvt(base.Add(-20 * time.Second))); !ignore || reason != "before_connect" {
		t.Fatalf("expected old message to be ignored as before_connect, got ignore=%v reason=%s", ignore, reason)
	}

	// Stuck offline sync should auto-expire after offlineSyncMaxAge.
	b.markOfflineSyncStarted(10)
	now = base.Add(35 * time.Second)
	b.acceptAfter = now
	if reason, ignore := b.shouldIgnoreIncomingMessage(makeEvt(now)); ignore {
		t.Fatalf("expected live message after offline sync expiry to be accepted, got ignore=%v reason=%s", ignore, reason)
	}
}
