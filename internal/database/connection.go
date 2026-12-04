// Package database owns low-level database connection management (pooling,
// timeouts, and driver-specific setup) shared by all feature stores.
package database

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// Open opens the PostgreSQL database, applies pool limits, and verifies connectivity.
// The caller owns the returned handle.
func Open(ctx context.Context, driver, address string) (*sql.DB, error) {
	if driver != "pgx" {
		return nil, fmt.Errorf("unsupported database driver %q (only pgx/PostgreSQL is supported)", driver)
	}

	db, err := sql.Open(driver, address)
	if err != nil {
		return nil, fmt.Errorf("open %s database: %w", driver, err)
	}

	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(15 * time.Minute)
	db.SetConnMaxIdleTime(2 * time.Minute)

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err = db.PingContext(pingCtx)
	cancel()
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect to %s database: %w", driver, err)
	}

	return db, nil
}
