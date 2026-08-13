// Command migrate runs the SQL migrations for the identity service.
// It is a stateless CLI; the database is reached via DATABASE_URL.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// Migration is a single .sql file pair.
type Migration struct {
	Version int
	Name    string
	Up      string
	Down    string
}

// Run executes the migrate CLI.
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	dir := flag.String("dir", "db/migrations", "directory containing .sql files")
	cmd := flag.String("cmd", "up", "up, down, status")
	flag.Parse()

	if v := os.Getenv("DATABASE_URL"); v == "" {
		return errors.New("DATABASE_URL is required")
	}

	db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	connCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(connCtx); err != nil {
		return err
	}

	migs, err := loadMigrations(*dir)
	if err != nil {
		return err
	}
	if err := ensureSchemaTable(db); err != nil {
		return err
	}

	switch *cmd {
	case "up":
		return up(db, migs)
	case "down":
		return down(db, migs)
	case "status":
		return status(db, migs)
	default:
		return fmt.Errorf("unknown cmd: %s", *cmd)
	}
}

// loadMigrations reads the .sql files in dir and returns them sorted
// by version.
func loadMigrations(dir string) ([]Migration, error) {
	byVer := map[int]*Migration{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if e.Name() == ".gitkeep" {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		// Format: 0001_users.up.sql / 0001_users.down.sql
		ver, kind, ok := parseMigrationName(name)
		if !ok {
			continue
		}
		bytes, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		m := byVer[ver]
		if m == nil {
			m = &Migration{Version: ver}
			byVer[ver] = m
		}
		switch kind {
		case "up":
			m.Up = string(bytes)
			m.Name = strings.TrimSuffix(name, ".up.sql")
		case "down":
			m.Down = string(bytes)
		}
	}
	out := make([]Migration, 0, len(byVer))
	for _, m := range byVer {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// parseMigrationName extracts the version and the kind (up/down).
func parseMigrationName(name string) (int, string, bool) {
	parts := strings.SplitN(name, ".", 3)
	if len(parts) != 3 {
		return 0, "", false
	}
	ver, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, "", false
	}
	kind := parts[1]
	if kind != "up" && kind != "down" {
		return 0, "", false
	}
	return ver, kind, true
}

// ensureSchemaTable creates the migrations tracking table.
func ensureSchemaTable(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version BIGINT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`)
	return err
}

// versionsAlreadyApplied returns the set of applied versions.
func versionsAlreadyApplied(db *sql.DB) (map[int]bool, error) {
	rows, err := db.Query(`SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out[v] = true
	}
	return out, rows.Err()
}

// up applies all pending up-migrations.
func up(db *sql.DB, migs []Migration) error {
	applied, err := versionsAlreadyApplied(db)
	if err != nil {
		return err
	}
	for _, m := range migs {
		if applied[m.Version] {
			continue
		}
		if m.Up == "" {
			return fmt.Errorf("migration %d missing up", m.Version)
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(m.Up); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply up %d: %w", m.Version, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version) VALUES ($1)`, m.Version); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		fmt.Println("applied", m.Name)
	}
	return nil
}

// down reverses the most recent migration.
func down(db *sql.DB, migs []Migration) error {
	applied, err := versionsAlreadyApplied(db)
	if err != nil {
		return err
	}
	for i := len(migs) - 1; i >= 0; i-- {
		m := migs[i]
		if !applied[m.Version] {
			continue
		}
		if m.Down == "" {
			return fmt.Errorf("migration %d missing down", m.Version)
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(m.Down); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply down %d: %w", m.Version, err)
		}
		if _, err := tx.Exec(`DELETE FROM schema_migrations WHERE version = $1`, m.Version); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		fmt.Println("reverted", m.Name)
		return nil
	}
	return nil
}

// status prints the versions and which are applied.
func status(db *sql.DB, migs []Migration) error {
	applied, err := versionsAlreadyApplied(db)
	if err != nil {
		return err
	}
	for _, m := range migs {
		marker := " "
		if applied[m.Version] {
			marker = "x"
		}
		fmt.Printf("[%s] %d  %s\n", marker, m.Version, m.Name)
	}
	return nil
}

// ensure fs is used (avoids the unused-import warning in tooling).
var _ fs.FileInfo
