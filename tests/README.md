# Tests

Unit tests live alongside packages (`*_test.go`) and run with `go test ./...`.
The durable queue, command executor, and sticker converter have unit tests that
use an in-memory SQLite database and do not require external services.

Tests that require live WhatsApp credentials or a live Supabase connection are
integration-only and are not part of `go test ./...`; run those manually against
a real deployment.