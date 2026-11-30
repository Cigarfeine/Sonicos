// Package database owns low-level database connection management (pooling,
// timeouts, and driver-specific setup) shared by all feature stores.
package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/mattn/go-sqlite3"
)

// Open opens the database, applies pool limits, verifies connectivity, and
// applies driver-specific pragmas. The caller owns the returned handle.
func Open(ctx context.Context, driver, address string) (*sql.DB, error) {
	if driver == "sqlite3" && strings.HasPrefix(address, "file:") {
		path := strings.TrimPrefix(strings.SplitN(address, "?", 2)[0], "file:")
		if path != ":memory:" && path != "" {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return nil, fmt.Errorf("create database directory: %w", err)
			}
		}
	}

	db, err := sql.Open(driver, address)
	if err != nil {
		return nil, fmt.Errorf("open %s database: %w", driver, err)
	}

	switch driver {
	case "sqlite3":
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	case "pgx":
		db.SetMaxOpenConns(10)
		db.SetMaxIdleConns(5)
		db.SetConnMaxLifetime(30 * time.Minute)
		db.SetConnMaxIdleTime(5 * time.Minute)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err = db.PingContext(pingCtx)
	cancel()
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect to %s database: %w", driver, err)
	}

	if driver == "sqlite3" {
		pragmaCtx, pragmaCancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = db.ExecContext(pragmaCtx, "PRAGMA foreign_keys = ON; PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL; PRAGMA busy_timeout = 5000;")
		pragmaCancel()
	}

	return db, nil
}
