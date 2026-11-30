package command

import (
	"context"
	"fmt"
	"log/slog"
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
	if !isCommand && !shouldWatch {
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
		dispatched, err = p.registry.Dispatch(ctx, p.prefix, message, reply)
		if err != nil {
			return fmt.Errorf("dispatch command: %w", err)
		}
		if !dispatched {
			p.logger.Warn("unknown bot command", "chat", message.Chat, "message_id", message.ID)
			if err := reply(ctx, Reply{Text: fmt.Sprintf("Unknown command. Send %shelp to see available commands.", p.prefix)}); err != nil {
				return fmt.Errorf("reply to unknown command: %w", err)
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
