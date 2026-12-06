package command

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
)

// Idempotency is the deduplication contract used by the executor. It is a
// second layer beneath the durable queue.
type Idempotency interface {
	Begin(context.Context, string) (string, bool, error)
	Complete(context.Context, string, string) error
	Release(context.Context, string, string) error
	Close() error
}

// Processor routes an inbound message to a command or watcher with a bounded
// timeout and idempotency guarantees.
type Processor struct {
	registry    *Registry
	idempotency Idempotency
	prefix      string
	timeout     time.Duration
	logger      *slog.Logger
}

func NewProcessor(registry *Registry, idempotency Idempotency, prefix string, timeout time.Duration, logger *slog.Logger) (*Processor, error) {
	if registry == nil || idempotency == nil || logger == nil {
		return nil, fmt.Errorf("command registry, idempotency store, and logger are required")
	}
	if strings.TrimSpace(prefix) == "" {
		return nil, fmt.Errorf("command prefix cannot be empty")
	}
	if timeout <= 0 {
		return nil, fmt.Errorf("command timeout must be positive")
	}
	return &Processor{
		registry:    registry,
		idempotency: idempotency,
		prefix:      prefix,
		timeout:     timeout,
		logger:      logger,
	}, nil
}

func (p *Processor) Handle(parent context.Context, message Message, reply ReplyFunc) error {
	text := strings.TrimSpace(message.Text)
	isCommand := text != "" && strings.HasPrefix(text, p.prefix)
	watchers := p.registry.Watchers()
	shouldWatch := !isCommand && message.Group && !message.FromMe && len(watchers) > 0
	pollHandlers := p.registry.PollHandlers()
	isPollVote := message.PollVote != nil && len(pollHandlers) > 0
	if !isCommand && !shouldWatch && !isPollVote {
		return nil
	}

	ctx, cancel := context.WithTimeout(parent, p.timeout)
	defer cancel()

	key := message.Chat + ":" + message.ID
	token, claimed, err := p.idempotency.Begin(ctx, key)
	if err != nil {
		return fmt.Errorf("claim message processing: %w", err)
	}
	if !claimed {
		return nil
	}

	completed := false
	defer func() {
		if completed {
			return
		}
		releaseCtx, releaseCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer releaseCancel()
		if err := p.idempotency.Release(releaseCtx, key, token); err != nil {
			p.logger.Error("release message idempotency key failed", "message_id", message.ID, "error", err)
		}
	}()

	var dispatched bool
	if isCommand {
		if handled, gateErr := p.checkAndDispatchCommand(ctx, message, reply, &dispatched); gateErr != nil {
			return gateErr
		} else if handled {
			if err := p.idempotency.Complete(ctx, key, token); err != nil {
				return fmt.Errorf("complete message processing: %w", err)
			}
			completed = true
			return nil
		}
	} else if isPollVote {
		for _, h := range pollHandlers {
			if err := h(ctx, message, reply); err != nil {
				return fmt.Errorf("run poll handler: %w", err)
			}
		}
	} else {
		for _, w := range watchers {
			if err := w(ctx, message, reply); err != nil {
				return fmt.Errorf("run message watcher: %w", err)
			}
		}
	}

	if err := p.idempotency.Complete(ctx, key, token); err != nil {
		return fmt.Errorf("complete message processing: %w", err)
	}
	completed = true
	if isCommand && dispatched {
		p.logger.Info("command handled", "command", strings.Fields(strings.TrimPrefix(text, p.prefix))[0], "chat", message.Chat, "message_id", message.ID)
	}
	return nil
}

func (p *Processor) checkAndDispatchCommand(ctx context.Context, message Message, reply ReplyFunc, dispatched *bool) (bool, error) {
	name, _, parsed := ParseArgs(message.Text, p.prefix)
	var cmd Command
	var exists bool
	if parsed {
		cmd, exists = p.registry.Lookup(name)
	}

	if exists && message.Group && message.ModerationStore != nil {
		if cfg, cfgErr := message.ModerationStore.GetGroupConfig(ctx, message.Chat); cfgErr == nil {
			if !cfg.BotEnabled {
				return true, nil
			}
			normInput := normalize(name)
			if slices.Contains(cfg.DisabledCommands, cmd.Name) || slices.Contains(cfg.DisabledCommands, normInput) {
				p.sendReaction(ctx, reply, "❌", cmd.Name, message.Chat)
				if err := reply(ctx, Reply{Text: fmt.Sprintf("Command %s%s is disabled in this group.", p.prefix, cmd.Name)}); err != nil {
					return true, fmt.Errorf("reply disabled command: %w", err)
				}
				return true, nil
			}
			if cfg.AdminOnlyCommands && !message.FromMe && message.GroupService != nil {
				if !isGroupAdminUser(ctx, message) {
					p.sendReaction(ctx, reply, "❌", cmd.Name, message.Chat)
					if err := reply(ctx, Reply{Text: "Only group admins can use commands in this group."}); err != nil {
						return true, fmt.Errorf("reply admin-only restriction: %w", err)
					}
					return true, nil
				}
			}
		}
	}

	var waitDone chan struct{}
	if exists {
		waitDone = make(chan struct{})
		go func(cmdName string) {
			defer close(waitDone)
			p.sendReaction(ctx, reply, "⏳", cmdName, message.Chat)
		}(cmd.Name)
	}

	ok, err := p.registry.Dispatch(ctx, p.prefix, message, reply)
	*dispatched = ok

	if waitDone != nil {
		<-waitDone
		finalEmoji := "👍"
		if err != nil {
			finalEmoji = "❌"
		}
		p.sendReaction(ctx, reply, finalEmoji, cmd.Name, message.Chat)
	}

	if err != nil {
		return false, fmt.Errorf("dispatch command: %w", err)
	}
	if !ok {
		p.logger.Warn("unknown bot command", "chat", message.Chat, "message_id", message.ID)
		if err := reply(ctx, Reply{Text: fmt.Sprintf("Unknown command. Send %shelp to see available commands.", p.prefix)}); err != nil {
			return false, fmt.Errorf("reply to unknown command: %w", err)
		}
	}
	return false, nil
}

func (p *Processor) sendReaction(ctx context.Context, reply ReplyFunc, emoji, cmdName, chat string) {
	reactCtx, reactCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer reactCancel()
	if err := reply(reactCtx, Reply{Reaction: emoji}); err != nil {
		p.logger.Debug("command reaction failed", "reaction", emoji, "command", cmdName, "chat", chat, "error", err)
	}
}

func isGroupAdminUser(ctx context.Context, msg Message) bool {
	info, err := msg.GroupService.GetInfo(ctx, msg.Chat)
	if err != nil {
		return true // fail open if group metadata lookup transiently fails
	}
	senderUser := stripUserPart(msg.Sender)
	for _, p := range info.Participants {
		if !p.IsAdmin && !p.IsSuperAdmin {
			continue
		}
		if stripUserPart(p.JID) == senderUser ||
			(p.LID != "" && stripUserPart(p.LID) == senderUser) ||
			(p.PhoneNumber != "" && stripUserPart(p.PhoneNumber) == senderUser) {
			return true
		}
	}
	return false
}

func stripUserPart(jid string) string {
	jid = strings.TrimSpace(jid)
	if idx := strings.Index(jid, "@"); idx >= 0 {
		jid = jid[:idx]
	}
	if idx := strings.Index(jid, ":"); idx >= 0 {
		jid = jid[:idx]
	}
	return jid
}
