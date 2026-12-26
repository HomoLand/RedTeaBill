package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// DB wraps sql.DB with driver-aware placeholder rebinding for SQLite & PostgreSQL.
type DB struct {
	SQL    *sql.DB
	Driver string // sqlite | postgres
}

// Open connects to SQLite (pure Go) or PostgreSQL and runs schema migrations.
func Open(ctx context.Context, driver, dsn string) (*DB, error) {
	driver = strings.ToLower(strings.TrimSpace(driver))
	if driver == "postgresql" {
		driver = "postgres"
	}
	if driver == "" {
		driver = "sqlite"
	}

	var sqlDriver string
	switch driver {
	case "sqlite":
		sqlDriver = "sqlite"
		if dsn == "" {
			return nil, fmt.Errorf("sqlite dsn cannot be empty")
		}
		if dsn != ":memory:" && !strings.HasPrefix(dsn, "file:") {
			if err := os.MkdirAll(filepath.Dir(dsn), 0o700); err != nil {
				return nil, fmt.Errorf("create sqlite parent dir: %w", err)
			}
		}
	case "postgres":
		sqlDriver = "pgx"
		if dsn == "" {
			return nil, fmt.Errorf("postgres DB_DSN is required")
		}
	default:
		return nil, fmt.Errorf("unsupported DB_DRIVER: %s", driver)
	}

	sqldb, err := sql.Open(sqlDriver, dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s db: %w", driver, err)
	}

	if driver == "sqlite" {
		sqldb.SetMaxOpenConns(1)
		sqldb.SetMaxIdleConns(1)
		pragmas := []string{
			"PRAGMA journal_mode=WAL;",
			"PRAGMA foreign_keys=ON;",
			"PRAGMA busy_timeout=5000;",
			"PRAGMA temp_store=MEMORY;",
		}
		for _, p := range pragmas {
			if _, err := sqldb.ExecContext(ctx, p); err != nil {
				_ = sqldb.Close()
				return nil, fmt.Errorf("apply sqlite pragma %q: %w", p, err)
			}
		}
	} else {
		sqldb.SetMaxOpenConns(20)
		sqldb.SetMaxIdleConns(5)
		sqldb.SetConnMaxLifetime(30 * time.Minute)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := sqldb.PingContext(pingCtx); err != nil {
		_ = sqldb.Close()
		return nil, fmt.Errorf("ping %s db: %w", driver, err)
	}

	d := &DB{SQL: sqldb, Driver: driver}
	if err := d.Migrate(ctx); err != nil {
		_ = sqldb.Close()
		return nil, fmt.Errorf("migrate %s db: %w", driver, err)
	}
	return d, nil
}

// Close closes the underlying database connection pool.
func (d *DB) Close() error {
	if d == nil || d.SQL == nil {
		return nil
	}
	return d.SQL.Close()
}

// Rebind translates '?' placeholders into '$1, $2, ...' for PostgreSQL.
func (d *DB) Rebind(query string) string {
	if d.Driver != "postgres" {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)
	idx := 1
	inSingle := false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if ch == '\'' {
			inSingle = !inSingle
			b.WriteByte(ch)
			continue
		}
		if ch == '?' && !inSingle {
			fmt.Fprintf(&b, "$%d", idx)
			idx++
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func (d *DB) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return d.SQL.ExecContext(ctx, d.Rebind(query), args...)
}

func (d *DB) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return d.SQL.QueryContext(ctx, d.Rebind(query), args...)
}

func (d *DB) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return d.SQL.QueryRowContext(ctx, d.Rebind(query), args...)
}

func NowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339)
}
