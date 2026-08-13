// Command outbox-relay runs the Kafka publisher loop for the
// identity service. It is a separate deployment unit in production
// (so the HTTP-fronted pod and the publisher pod scale independently)
// and is co-located with the server in the single-pod dev container.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/wishlist/identity/internal/adapters/broker"
	"github.com/wishlist/identity/internal/adapters/postgres"
	"github.com/wishlist/identity/internal/config"
	"github.com/wishlist/identity/internal/obs"
	"github.com/wishlist/identity/internal/outbox"
)

func main() {
	if err := run(); err != nil {
		slog.Error("relay exited with error", slog.Any("error", err))
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger, shutdownObs, err := obs.Init(ctx, obs.Config{
		Service:      cfg.Service + "-relay",
		Version:      cfg.Version,
		Env:          cfg.Env,
		Level:        cfg.LogLevel,
		OTLPEndpoint: cfg.OTLP.Endpoint,
		OTLPInsecure: cfg.OTLP.Insecure,
		SampleRatio:  cfg.OTLP.Ratio,
	})
	if err != nil {
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdownObs(ctx)
	}()

	db, err := postgres.Open(ctx, cfg.Postgres)
	if err != nil {
		return err
	}
	defer db.Close()

	repo := postgres.NewRepository(db)
	pub := broker.New(cfg.Kafka.Brokers, cfg.Kafka.Topic, cfg.Kafka.BatchSize, cfg.Kafka.BatchInterval)
	defer pub.Close()

	relay := &outbox.Relay{
		Repo:      repo,
		Publisher: pub,
		Log:       logger,
		BatchSize: cfg.Kafka.BatchSize,
		Now:       time.Now,
	}
	logger.Info("relay starting", slog.Any("brokers", cfg.Kafka.Brokers))
	if err := relay.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	logger.Info("relay stopped")
	return nil
}
