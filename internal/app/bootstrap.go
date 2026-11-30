package app

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/api"
	"github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/config"
	"github.com/SafwanGanz/Sonicos/internal/functions/moderation"
	"github.com/SafwanGanz/Sonicos/internal/observability/audit"
	"github.com/SafwanGanz/Sonicos/internal/owner"
	_ "github.com/SafwanGanz/Sonicos/internal/plugins"
	"github.com/SafwanGanz/Sonicos/internal/queue"
	"github.com/SafwanGanz/Sonicos/internal/whatsapp"
	"go.mau.fi/whatsmeow/store/sqlstore"
)

// App holds the fully-wired application dependencies.
type App struct {
	cfg      config.Config
	logger   *slog.Logger
	audit    *audit.Logger
	registry *command.Registry
	db       *sql.DB
	store    *sqlstore.Container
	queue    *queue.Queue
	modStore *moderation.SQLStore
	bot      *whatsapp.Bot
	server   *http.Server
}

// Bootstrap loads configuration, opens storage, and constructs every component.
// It does not start any long-running work.
func Bootstrap(ctx context.Context) (*App, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel(cfg.LogLevel)}))
	slog.SetDefault(logger)

	owner.Set(cfg.OwnerJIDs)
	auditLog := audit.New(logger, 1000)

	registry, err := command.Default()
	if err != nil {
		return nil, err
	}

	store, db, err := whatsapp.OpenStoreWithDB(ctx, cfg.DatabaseDriver, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}

	deduper := queue.NewMemory()
	processor, err := command.NewProcessor(registry, deduper, cfg.Prefix, cfg.CommandTimeout, logger)
	if err != nil {
		_ = store.Close()
		_ = db.Close()
		return nil, err
	}

	bot, err := whatsapp.NewBot(store, processor, cfg.Workers, cfg.QueueSize, logger, cfg.AutoApproveRequests, cfg.BlockedNumbers)
	if err != nil {
		_ = store.Close()
		_ = db.Close()
		return nil, err
	}
	if cfg.DatabaseDriver == "pgx" {
		bot.EnableFastStore(ctx, db)
	}

	q, err := queue.New(ctx, db, cfg.DatabaseDriver, logger)
	if err != nil {
		_ = store.Close()
		_ = db.Close()
		return nil, err
	}
	bot.SetMessageQueue(q)

	modStore, err := moderation.NewSQLStore(ctx, db, cfg.DatabaseDriver)
	if err != nil {
		_ = store.Close()
		_ = db.Close()
		return nil, err
	}
	bot.SetModerationStore(modStore)

	app := &App{
		cfg:      cfg,
		logger:   logger,
		audit:    auditLog,
		registry: registry,
		db:       db,
		store:    store,
		queue:    q,
		modStore: modStore,
		bot:      bot,
	}

	app.server = app.buildServer()
	return app, nil
}

func (a *App) buildServer() *http.Server {
	cfg := a.cfg
	modBackend := cfg.DatabaseDriver
	persistent := !cfg.CloudEphemeral

	switch {
	case cfg.DashboardPassword != "":
		apiServer := api.NewServer(a.bot, a.registry, a.modStore, a.audit, cfg.DashboardPassword, cfg.CORSAllowedOrigins, a.logger)
		apiServer.SetStorageInfo(cfg.DatabaseDriver, modBackend, persistent, cfg.CloudPlatform)
		a.bot.SetEventListener(apiServer.HandleBotEvent)
		a.audit.Record("system", "info", "system", "web-dashboard", "dashboard_started", "success", "", "web onboarding dashboard enabled", map[string]any{"port": cfg.Port})
		return &http.Server{Addr: ":" + cfg.Port, Handler: apiServer.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	case cfg.PortExplicit:
		a.logger.Warn("web dashboard disabled (DASHBOARD_PASSWORD not set); binding PORT with locked health server", "port", cfg.Port)
		a.audit.Record("system", "warning", "system", "web-dashboard", "dashboard_disabled_cloud_port", "success", "", "DASHBOARD_PASSWORD empty; locked health endpoint bound on PORT", map[string]any{"port": cfg.Port})
		return &http.Server{Addr: ":" + cfg.Port, Handler: api.NewDisabledHandler(a.audit), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	default:
		a.logger.Info("web dashboard disabled (DASHBOARD_PASSWORD not set); terminal pairing active")
		a.audit.Record("system", "info", "system", "web-dashboard", "dashboard_disabled", "success", "", "web dashboard disabled; terminal pairing mode active", nil)
		return nil
	}
}

func logLevel(value string) slog.Level {
	switch value {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
