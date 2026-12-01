package welcome

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/functions/welcomecard"
	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
)

func TestBuildCaption(t *testing.T) {
	caption := buildCaption("Safwan Ganz")
	if !strings.HasPrefix(caption, "@Safwan Ganz") {
		t.Fatalf("caption must start with mention, got %q", caption)
	}
	if !strings.Contains(caption, "Welcome to the group! Glad to have you here.") {
		t.Fatalf("caption missing welcome line: %q", caption)
	}
	if !strings.Contains(caption, "read the group description") {
		t.Fatalf("caption missing description reminder: %q", caption)
	}
}

func TestJoinDedup(t *testing.T) {
	s := &Service{seen: make(map[string]time.Time)}
	evt := &events.GroupInfo{
		JID:       types.NewJID("123@g.us", types.GroupServer),
		Join:      []types.JID{types.NewJID("15551234", types.DefaultUserServer)},
		Timestamp: time.Now(),
	}
	if s.isDuplicateJoin(evt) {
		t.Fatal("first join must not be considered duplicate")
	}
	if !s.isDuplicateJoin(evt) {
		t.Fatal("second identical join within window must be deduplicated")
	}
}

func TestWelcomeCardGenerates(t *testing.T) {
	cases := []struct {
		name string
		opts welcomecard.Options
	}{
		{"normal", welcomecard.Options{GroupName: "Sonicos Developers", MemberName: "Safwan Ganz"}},
		{"long", welcomecard.Options{GroupName: "Super Long Group Name That Should Wrap Across Two Lines Nicely", MemberName: "A Very Long Member Display Name Indeed"}},
		{"fallback", welcomecard.Options{GroupName: "Design Lounge", MemberName: "New Member"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := welcomecard.GeneratePNG(tc.opts)
			if err != nil {
				t.Fatalf("generate: %v", err)
			}
			if len(data) < 1000 {
				t.Fatalf("suspiciously small png: %d bytes", len(data))
			}
		})
	}
}

func TestHandleGroupInfoDisabled(t *testing.T) {
	s := &Service{seen: make(map[string]time.Time)}
	// No client/store: must return nil without panicking when disabled path is
	// unreachable; here we only assert the nil-guard for empty join.
	if err := s.HandleGroupInfo(context.Background(), &events.GroupInfo{}); err != nil {
		t.Fatalf("empty join should be a no-op, got %v", err)
	}
}
