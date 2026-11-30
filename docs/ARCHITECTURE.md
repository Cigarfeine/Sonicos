# Sonicos Architecture

Sonicos is a modular monolith with event-driven, Supabase-backed processing.

## Layers
- `cmd/sonicos`: tiny entrypoint → `internal/app`.
- `internal/app`: bootstrap (wiring) + graceful shutdown.
- `internal/config`: configuration + validation.
- `internal/whatsapp`: whatsmeow connection lifecycle, session, events, codec, media adapters.
- `internal/queue`: durable PostgreSQL-backed message queue (persist-before-process, atomic claim, bounded retry with backoff+jitter, crash recovery) + in-memory idempotency.
- `internal/workers`: bounded worker pool + periodic scheduler.
- `internal/dispatcher`: controlled outgoing send with a single fallback attempt.
- `internal/commands`: centralized registry, parser, executor, permissions.
- `internal/functions/*`: isolated feature packages (sticker, downloader, moderation, welcome, welcomecard, media).
- `internal/plugins`: command plugins (self-register into the command registry).
- `internal/database`: connection/pool management + Supabase helpers.
- `internal/observability`: structured logging, metrics, audit log.
- `internal/shared`: cross-cutting constants/errors/types.

## Message flow
WhatsApp Event → ingestion (lightweight) → validation/dedup → durable queue → bounded workers → command/feature execution → dispatcher → WhatsApp.

## Data
Supabase PostgreSQL is the primary store. WhatsApp session credentials, moderation data, and the durable queue all live in the same database. No Redis.