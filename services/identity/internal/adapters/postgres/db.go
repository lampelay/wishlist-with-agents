// Package postgres contains the Postgres-backed implementations of
// the ports defined in the application layer. Each adapter is a
// thin wrapper around pgx; the sql.DB is used for transactions to
// keep the boilerplate close to the contract.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver

	"github.com/wishlist/identity/internal/config"
)

// Open opens a *sql.DB backed by pgx and runs the pool-tuning
// parameters from the config. The caller owns the lifecycle.
func Open(ctx context.Context, cfg config.PostgresConfig) (*sql.DB, error) {
	dc, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("parse postgres url: %w", err)
	}
	if cfg.MaxConns > 0 {
		dc.MaxConns = int32(cfg.MaxConns)
	}
	if cfg.MinConns > 0 {
		dc.MinConns = int32(cfg.MinConns)
	}
	if cfg.MaxConnLifetime > 0 {
		dc.MaxConnLifetime = cfg.MaxConnLifetime
	}
	if cfg.MaxConnIdleTime > 0 {
		dc.MaxConnIdleTime = cfg.MaxConnIdleTime
	}
	// We open a sql.DB through the pgx stdlib driver so we can use
	// database/sql semantics for transactions.
	db, err := sql.Open("pgx", cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	if cfg.MaxConns > 0 {
		db.SetMaxOpenConns(cfg.MaxConns)
	}
	if cfg.MaxConnIdleTime > 0 {
		db.SetConnMaxIdleTime(cfg.MaxConnIdleTime)
	}
	if cfg.MaxConnLifetime > 0 {
		db.SetConnMaxLifetime(cfg.MaxConnLifetime)
	}
	if cfg.MinConns > 0 {
		// sql.DB has no MinConns; closest is SetMaxIdleConns.
		db.SetMaxIdleConns(cfg.MinConns)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return db, nil
}

// ErrNoRows is a re-export of sql.ErrNoRows for adapter callers.
var ErrNoRows = sql.ErrNoRows

// IsNotFound checks whether err is sql.ErrNoRows or a wrapped form.
func IsNotFound(err error) bool {
	return errors.Is(err, sql.ErrNoRows)
}
