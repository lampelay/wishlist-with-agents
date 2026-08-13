//go:build integration

// Package testkit — Testcontainers harness. The integration suite
// brings up one Postgres + one Redis + one Redpanda container per
// `SpinUp(t)` call and tears them down on t.Cleanup. Within a suite
// the tests share the same three containers; per-test isolation is
// achieved with a dedicated Postgres database.
package testkit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver

	"github.com/redis/go-redis/v9"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
)

// Containers is the bundle of test infrastructure URLs and clients.
type Containers struct {
	PostgresDSN  string
	RedisAddr    string
	KafkaBrokers []string
	KafkaTopic   string
	SQLDB        *sql.DB
	RedisClient  *redis.Client

	pgC testcontainers.Container
	rdC testcontainers.Container
	rpC testcontainers.Container
}

var (
	onceSession     *Containers
	onceSessionErr  error
	onceSessionOnce sync.Once
)

// SpinUp returns the shared test infrastructure. The first call
// boots the three containers; subsequent calls reuse them.
func SpinUp(t *testing.T) *Containers {
	t.Helper()
	onceSessionOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		onceSessionErr = bootOnce(ctx)
	})
	if onceSessionErr != nil {
		t.Fatalf("SpinUp: %v", onceSessionErr)
	}
	return onceSession
}

func bootOnce(ctx context.Context) error {
	// Postgres 16 (per ADR 0002).
	pgC, err := tcpostgres.RunContainer(ctx,
		tcpostgres.WithImage("postgres:16-alpine"),
		tcpostgres.WithDatabase("postgres"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
	)
	if err != nil {
		return fmt.Errorf("postgres.RunContainer: %w", err)
	}
	pgDSN, err := pgC.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		_ = pgC.Terminate(context.Background())
		return fmt.Errorf("postgres ConnectionString: %w", err)
	}

	// Redis 7 (per ADR 0002).
	rdC, err := tcredis.RunContainer(ctx,
		tcredis.WithImage("redis:7-alpine"),
	)
	if err != nil {
		_ = pgC.Terminate(context.Background())
		return fmt.Errorf("redis.RunContainer: %w", err)
	}
	rdAddr, err := rdC.Endpoint(ctx, "")
	if err != nil {
		_ = pgC.Terminate(context.Background())
		_ = rdC.Terminate(context.Background())
		return fmt.Errorf("redis Endpoint: %w", err)
	}

	// Redpanda single-node. The Testcontainers Redpanda module is
	// gated behind its own module; using a generic container keeps
	// the dependency surface small.
	rpC, rpBrokers, err := startRedpanda(ctx)
	if err != nil {
		_ = pgC.Terminate(context.Background())
		_ = rdC.Terminate(context.Background())
		return fmt.Errorf("redpanda: %w", err)
	}

	sqlDB, err := sql.Open("pgx", pgDSN)
	if err != nil {
		_ = rpC.Terminate(context.Background())
		return fmt.Errorf("sql.Open: %w", err)
	}
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		_ = rpC.Terminate(context.Background())
		return fmt.Errorf("ping postgres: %w", err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: rdAddr})
	if err := rdb.Ping(ctx).Err(); err != nil {
		_ = sqlDB.Close()
		_ = rpC.Terminate(context.Background())
		return fmt.Errorf("redis Ping: %w", err)
	}

	onceSession = &Containers{
		PostgresDSN:  pgDSN,
		RedisAddr:    rdAddr,
		KafkaBrokers: rpBrokers,
		KafkaTopic:   "identity.events.v1",
		SQLDB:        sqlDB,
		RedisClient:  rdb,
		pgC:          pgC,
		rdC:          rdC,
		rpC:          rpC,
	}
	runtime.SetFinalizer(onceSession, func(c *Containers) {
		_ = c.SQLDB.Close()
		_ = c.RedisClient.Close()
	})
	return nil
}

// startRedpanda launches a single-node Redpanda container with
// auto-topic-creation enabled. The Kafka-API listener is exposed on
// port 9092 (the in-container default), which we surface as the
// broker address tests use.
func startRedpanda(ctx context.Context) (testcontainers.Container, []string, error) {
	req := testcontainers.ContainerRequest{
		Image:        "redpandadata/redpanda:v24.1.7",
		ExposedPorts: []string{"9092/tcp", "9644/tcp"},
		WaitingFor:   wait.ForListeningPort("9092/tcp").WithStartupTimeout(60 * time.Second),
		Env: map[string]string{
			"REDPANDA_NODE_ID":            "0",
			"REDPANDA_KAFKA_ADDRESS":      "0.0.0.0:9092",
			"REDPANDA_API_ADDRESS":        "0.0.0.0:9644",
			"REDPANDA_AUTO_CREATE_TOPICS": "true",
		},
		Cmd: []string{
			"redpanda", "start",
			"--kafka-addr", "PLAINTEXT://0.0.0.0:9092",
			"--advertise-kafka-addr", "PLAINTEXT://127.0.0.1:9092",
			"--smp", "1",
			"--memory", "512M",
			"--reserve-memory", "0M",
			"--overprovisioned",
			"--node-id", "0",
			"--check=false",
		},
	}
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		return nil, nil, err
	}
	host, err := c.Host(ctx)
	if err != nil {
		_ = c.Terminate(context.Background())
		return nil, nil, err
	}
	port, err := c.MappedPort(ctx, "9092")
	if err != nil {
		_ = c.Terminate(context.Background())
		return nil, nil, err
	}
	brokers := []string{fmt.Sprintf("%s:%s", host, port.Port())}
	return c, brokers, nil
}

// NewTestDB creates an isolated database for the test, runs the
// migrations on it, and returns a *sql.DB scoped to that database.
// The database is dropped on t.Cleanup.
func NewTestDB(t *testing.T, c *Containers) *sql.DB {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	raw := strings.ToLower(t.Name())
	slug := make([]byte, 0, len(raw)+8)
	for _, ch := range raw {
		switch {
		case ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9':
			slug = append(slug, byte(ch))
		default:
			slug = append(slug, '_')
		}
	}
	dbName := fmt.Sprintf("it_%d_%s", time.Now().UnixNano()%1_000_000, string(slug))
	if len(dbName) > 60 {
		dbName = dbName[:60]
	}

	if _, err := c.SQLDB.ExecContext(ctx, `CREATE DATABASE `+quoteIdent(dbName)); err != nil {
		t.Fatalf("CREATE DATABASE %s: %v", dbName, err)
	}
	t.Cleanup(func() {
		_, _ = c.SQLDB.ExecContext(context.Background(),
			fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, quoteIdent(dbName)))
	})

	dsn, err := withDatabase(c.PostgresDSN, dbName)
	if err != nil {
		t.Fatalf("withDatabase: %v", err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := runMigrations(ctx, dsn); err != nil {
		t.Fatalf("runMigrations: %v", err)
	}
	return db
}

// runMigrations applies the .up.sql files in db/migrations. We
// inline the same logic the prod cmd/migrate uses so we don't pull
// another binary into the test path.
func runMigrations(ctx context.Context, dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	if _, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version BIGINT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	dir, err := migrationsDir()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read migrations dir: %w", err)
	}

	type mig struct {
		version int
		name    string
		sql     string
	}
	var ups []mig
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".up.sql") {
			continue
		}
		ver, err := parseVer(name)
		if err != nil {
			return fmt.Errorf("parse %s: %w", name, err)
		}
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		ups = append(ups, mig{version: ver, name: name, sql: string(body)})
	}
	for i := 0; i < len(ups); i++ {
		for j := i + 1; j < len(ups); j++ {
			if ups[j].version < ups[i].version {
				ups[i], ups[j] = ups[j], ups[i]
			}
		}
	}

	for _, m := range ups {
		var applied bool
		if err := db.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)`,
			m.version).Scan(&applied); err != nil {
			return fmt.Errorf("query applied %d: %w", m.version, err)
		}
		if applied {
			continue
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin tx %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply %s: %w", m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, m.version); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit %d: %w", m.version, err)
		}
	}
	return nil
}

// migrationsDir finds services/identity/db/migrations relative to
// this file's location. We assume `go test ./test/integration/...`
// runs from `services/identity/`, so the path is `../../db/migrations`.
func migrationsDir() (string, error) {
	candidates := []string{
		"db/migrations",
		"../../db/migrations",
		"../../../db/migrations",
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			abs, err := filepath.Abs(p)
			if err != nil {
				return "", err
			}
			return abs, nil
		}
	}
	return "", errors.New("could not locate db/migrations from the test working dir")
}

func parseVer(name string) (int, error) {
	parts := strings.SplitN(name, "_", 2)
	if len(parts) == 0 {
		return 0, fmt.Errorf("invalid migration name %s", name)
	}
	var v int
	_, err := fmt.Sscanf(parts[0], "%d", &v)
	return v, err
}

// quoteIdent quotes an identifier for safe use in DDL. Database
// names from the slug are constrained to [a-z0-9_] but we still
// bracket them defensively.
func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// withDatabase returns a copy of dsn with a different database name.
func withDatabase(dsn, dbName string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", err
	}
	u.Path = "/" + dbName
	return u.String(), nil
}

// FlushRedis wipes the shared Redis between tests. The cache and
// the rate limiter both live in the same DB 0 by convention.
func FlushRedis(t *testing.T, c *Containers) {
	t.Helper()
	if err := c.RedisClient.FlushDB(context.Background()).Err(); err != nil {
		t.Fatalf("FlushDB: %v", err)
	}
}
