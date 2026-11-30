package plugins

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/config"
)

// processStart is captured at package init and used as the process uptime baseline.
var processStart = time.Now()

func init() {
	command.Register(command.Command{
		Name:        "ping",
		Category:    "General",
		Description: "Show live bot status: latency, host, OS, uptime, memory, goroutines",
		Handler:     ping,
	})
}

func ping(ctx context.Context, msg command.Message, _ []string, reply command.ReplyFunc) error {
	start := time.Now()

	platform, hasVolume, ephemeral := config.Cloud()
	dbDriver := config.DBDriver()

	host := platform
	if host == "" {
		host = "local"
	}
	if ephemeral {
		host += " (ephemeral)"
	} else if hasVolume && platform != "" {
		host += " (volume)"
	}

	// End-to-end latency: WhatsApp message timestamp → now (real round trip).
	latency := time.Since(start)
	if !msg.Timestamp.IsZero() {
		if e2e := time.Since(msg.Timestamp); e2e > 0 {
			latency = e2e
		}
	}

	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	var b strings.Builder
	b.WriteString("🏓 *Pong!*\n")
	fmt.Fprintf(&b, "⏱ Latency: %dms\n", latency.Milliseconds())
	fmt.Fprintf(&b, "🖥 Host: %s\n", host)
	fmt.Fprintf(&b, "💻 OS: %s/%s (%s)\n", runtime.GOOS, runtime.GOARCH, runtime.Version())
	fmt.Fprintf(&b, "⏳ Uptime: %s\n", time.Since(processStart).Truncate(time.Second))
	fmt.Fprintf(&b, "📊 Memory: %.1f MB heap / %.1f MB sys\n", float64(m.HeapAlloc)/1e6, float64(m.Sys)/1e6)
	fmt.Fprintf(&b, "🧵 Goroutines: %d\n", runtime.NumGoroutine())
	fmt.Fprintf(&b, "⚙️ CPU: %d cores\n", runtime.NumCPU())
	fmt.Fprintf(&b, "🗄 DB: %s\n", dbDriver)

	return reply(ctx, command.Reply{Text: b.String()})
}
