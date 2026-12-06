package whatsapp

import (
	"testing"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/polymorfa/hypermeow/proto/waCommon"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestDecodeMessageAcceptsDMPollUpdate(t *testing.T) {
	evt := &events.Message{
		Message: &waE2E.Message{
			PollUpdateMessage: &waE2E.PollUpdateMessage{
				PollCreationMessageKey: &waCommon.MessageKey{
					ID: proto.String("poll-123"),
				},
			},
		},
	}
	evt.Info.ID = "vote-1"
	evt.Info.Chat = types.NewJID("12345", types.DefaultUserServer)
	evt.Info.Sender = types.NewJID("12345", types.DefaultUserServer)
	evt.Info.IsGroup = false

	msg, ok := DecodeMessage(nil, evt)
	if !ok {
		t.Fatal("expected DecodeMessage to accept DM PollUpdateMessage")
	}
	if msg.ID != "vote-1" {
		t.Fatalf("expected message ID vote-1, got %q", msg.ID)
	}
}

func TestQuotedContextAndEncodeQuotedReplyForPollVote(t *testing.T) {
	evt := &events.Message{
		Message: &waE2E.Message{
			PollUpdateMessage: &waE2E.PollUpdateMessage{
				PollCreationMessageKey: &waCommon.MessageKey{
					ID: proto.String("poll-123"),
				},
			},
		},
	}
	evt.Info.ID = "vote-1"
	evt.Info.Chat = types.NewJID("12345", types.DefaultUserServer)
	evt.Info.Sender = types.NewJID("12345", types.DefaultUserServer)

	if ctxInfo := quotedContext(evt); ctxInfo != nil {
		t.Fatalf("expected nil quotedContext for PollUpdateMessage, got %+v", ctxInfo)
	}

	out := EncodeQuotedReply(evt, "Download failed")
	if out.GetConversation() != "Download failed" {
		t.Fatalf("expected Conversation text, got %+v", out)
	}

	outMention := EncodeQuotedReply(evt, "Done", "12345@s.whatsapp.net")
	if outMention.GetExtendedTextMessage().GetText() != "Done" {
		t.Fatalf("expected ExtendedTextMessage text Done, got %+v", outMention)
	}
	if len(outMention.GetExtendedTextMessage().GetContextInfo().GetMentionedJID()) != 1 {
		t.Fatalf("expected 1 mentioned JID, got %+v", outMention.GetExtendedTextMessage().GetContextInfo())
	}
}

func TestFindMediaDocumentOctetStreamByExtension(t *testing.T) {
	cases := []struct {
		name     string
		mime     string
		fileName string
		wantKind command.MediaKind
		wantMIME string
	}{
		{
			name:     "mp4 octet-stream",
			mime:     "application/octet-stream",
			fileName: "clip.mp4",
			wantKind: command.MediaVideo,
			wantMIME: "video/mp4",
		},
		{
			name:     "m4a octet-stream",
			mime:     "application/octet-stream",
			fileName: "voice.m4a",
			wantKind: command.MediaAudio,
			wantMIME: "audio/mp4",
		},
		{
			name:     "non-media document",
			mime:     "application/octet-stream",
			fileName: "notes.pdf",
			wantKind: "",
			wantMIME: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := &waE2E.Message{
				DocumentMessage: &waE2E.DocumentMessage{
					Mimetype: proto.String(tc.mime),
					FileName: proto.String(tc.fileName),
				},
			}
			dl, kind, mime := findMedia(msg)
			if tc.wantKind == "" {
				if dl != nil || kind != "" || mime != "" {
					t.Fatalf("expected non-media document to return empty, got dl=%v kind=%q mime=%q", dl, kind, mime)
				}
				return
			}
			if dl == nil || kind != tc.wantKind || mime != tc.wantMIME {
				t.Fatalf("got (%v, %q, %q), want (non-nil, %q, %q)", dl, kind, mime, tc.wantKind, tc.wantMIME)
			}
		})
	}
}
