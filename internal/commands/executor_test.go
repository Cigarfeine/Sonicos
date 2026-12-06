package command

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
)

type memIdempotency struct {
	mu   sync.Mutex
	seen map[string]bool
}

func newMemIdempotency() *memIdempotency {
	return &memIdempotency{seen: make(map[string]bool)}
}

func (m *memIdempotency) Begin(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen[key] {
		return "", false, nil
	}
	m.seen[key] = true
	return "tok", true, nil
}

func (m *memIdempotency) Complete(context.Context, string, string) error { return nil }
func (m *memIdempotency) Release(_ context.Context, key, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.seen, key)
	return nil
}
func (m *memIdempotency) Close() error { return nil }

func newTestProcessor(t *testing.T, reg *Registry) *Processor {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	proc, err := NewProcessor(reg, newMemIdempotency(), "!", 5*time.Second, logger)
	if err != nil {
		t.Fatalf("NewProcessor: %v", err)
	}
	return proc
}

func TestProcessorReactsWaitingThenThumbsUpOnValidCommand(t *testing.T) {
	reg := NewRegistry()
	called := false
	if err := reg.Register(Command{
		Name: "ping",
		Handler: func(ctx context.Context, msg Message, args []string, reply ReplyFunc) error {
			called = true
			return reply(ctx, Reply{Text: "pong"})
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	proc := newTestProcessor(t, reg)
	var mu sync.Mutex
	var replies []Reply
	err := proc.Handle(context.Background(), Message{
		ID:   "m1",
		Chat: "123@s.whatsapp.net",
		Text: "!ping",
	}, func(_ context.Context, r Reply) error {
		mu.Lock()
		replies = append(replies, r)
		mu.Unlock()
		return nil
	})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if !called {
		t.Fatal("expected command handler to be called")
	}
	if len(replies) != 3 {
		t.Fatalf("expected 3 replies (⏳ + text + 👍), got %d: %+v", len(replies), replies)
	}
	var reactions []string
	var sawPong bool
	for _, r := range replies {
		if r.Reaction != "" {
			reactions = append(reactions, r.Reaction)
		}
		if r.Text == "pong" {
			sawPong = true
		}
	}
	if !sawPong || len(reactions) != 2 || reactions[0] != "⏳" || reactions[1] != "👍" {
		t.Fatalf("expected [⏳ 👍] reactions and pong text, got reactions=%v replies=%+v", reactions, replies)
	}
}

func TestProcessorReactsCrossOnCommandError(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(Command{
		Name: "fail",
		Handler: func(context.Context, Message, []string, ReplyFunc) error {
			return errors.New("boom")
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	proc := newTestProcessor(t, reg)
	var mu sync.Mutex
	var reactions []string
	err := proc.Handle(context.Background(), Message{
		ID:   "m_err",
		Chat: "123@s.whatsapp.net",
		Text: "!fail",
	}, func(_ context.Context, r Reply) error {
		if r.Reaction != "" {
			mu.Lock()
			reactions = append(reactions, r.Reaction)
			mu.Unlock()
		}
		return nil
	})
	if err == nil {
		t.Fatal("expected Handle to return command error")
	}
	if len(reactions) != 2 || reactions[0] != "⏳" || reactions[1] != "❌" {
		t.Fatalf("expected [⏳ ❌] reactions on failure, got %v", reactions)
	}
}

func TestProcessorDoesNotReactOnUnknownCommand(t *testing.T) {
	reg := NewRegistry()
	proc := newTestProcessor(t, reg)

	var replies []Reply
	err := proc.Handle(context.Background(), Message{
		ID:   "m2",
		Chat: "123@s.whatsapp.net",
		Text: "!doesnotexist",
	}, func(_ context.Context, r Reply) error {
		replies = append(replies, r)
		return nil
	})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(replies) != 1 {
		t.Fatalf("expected 1 reply (unknown command text only), got %d", len(replies))
	}
	if replies[0].Reaction != "" {
		t.Fatalf("did not expect reaction on unknown command, got %q", replies[0].Reaction)
	}
	if replies[0].Text == "" {
		t.Fatal("expected unknown command text reply")
	}
}

func TestProcessorIgnoresReactionFailure(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(Command{
		Name: "ok",
		Handler: func(ctx context.Context, msg Message, args []string, reply ReplyFunc) error {
			return reply(ctx, Reply{Text: "done"})
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	proc := newTestProcessor(t, reg)
	var mu sync.Mutex
	var textReplies []string
	err := proc.Handle(context.Background(), Message{
		ID:   "m3",
		Chat: "123@s.whatsapp.net",
		Text: "!ok",
	}, func(_ context.Context, r Reply) error {
		if r.Reaction != "" {
			return errors.New("reaction send failed")
		}
		mu.Lock()
		textReplies = append(textReplies, r.Text)
		mu.Unlock()
		return nil
	})
	if err != nil {
		t.Fatalf("expected Handle to succeed even if reaction fails, got: %v", err)
	}
	if len(textReplies) != 1 || textReplies[0] != "done" {
		t.Fatalf("expected command reply 'done', got %v", textReplies)
	}
}

func TestProcessorDispatchesPollVoteInDMAndGroupWithoutWatchers(t *testing.T) {
	reg := NewRegistry()
	watcherCalled := 0
	reg.Watch(func(context.Context, Message, ReplyFunc) error {
		watcherCalled++
		return nil
	})

	var pollCalls []string
	reg.RegisterPollHandler(func(_ context.Context, msg Message, _ ReplyFunc) error {
		pollCalls = append(pollCalls, msg.PollVote.PollMessageID)
		return nil
	})

	proc := newTestProcessor(t, reg)

	// DM poll vote
	err := proc.Handle(context.Background(), Message{
		ID:    "v1",
		Chat:  "111@s.whatsapp.net",
		Group: false,
		PollVote: &PollVote{
			PollMessageID:  "poll-dm",
			SelectedHashes: [][]byte{{1, 2, 3}},
		},
	}, func(context.Context, Reply) error { return nil })
	if err != nil {
		t.Fatalf("DM poll vote Handle: %v", err)
	}

	// Group poll vote including FromMe: true
	err = proc.Handle(context.Background(), Message{
		ID:     "v2",
		Chat:   "999@g.us",
		Group:  true,
		FromMe: true,
		PollVote: &PollVote{
			PollMessageID:  "poll-group",
			SelectedHashes: [][]byte{{4, 5, 6}},
		},
	}, func(context.Context, Reply) error { return nil })
	if err != nil {
		t.Fatalf("Group poll vote Handle: %v", err)
	}

	if watcherCalled != 0 {
		t.Fatalf("expected watchers not to run for poll votes, ran %d times", watcherCalled)
	}
	if len(pollCalls) != 2 || pollCalls[0] != "poll-dm" || pollCalls[1] != "poll-group" {
		t.Fatalf("unexpected pollCalls: %v", pollCalls)
	}
}
