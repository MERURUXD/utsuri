// Package sqlite persists the library in a local SQLite database.
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	driver "modernc.org/sqlite"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/watch"
)

//go:embed migrations/*.sql
var migrations embed.FS

var _ watch.Store = (*Store)(nil)
var _ library.Store = (*Store)(nil)

type Options struct {
	Key    func(string) string
	Policy watch.Policy // decides what can be resumed; zero means the default
}

type Store struct {
	owner  atomic.Int64
	db     *sql.DB
	key    func(string) string
	policy watch.Policy
}

func Open(ctx context.Context, path string, o Options) (*Store, error) {
	if o.Key == nil || path == "" {
		return nil, domain.E(domain.CodeInvalidArgument, "open database", nil)
	}
	dsn := path
	existing := false
	if path != ":memory:" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, fail(err)
		}
		path = abs
		if st, err := os.Stat(path); err == nil {
			existing = st.Size() > 0
		}
		dsn = (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
	}
	db, err := sql.Open("sqlite", dsn+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)&_txlock=immediate")
	if err != nil {
		return nil, fail(err)
	}
	if path == ":memory:" {
		db.SetMaxOpenConns(1)
	}
	if o.Policy == (watch.Policy{}) {
		o.Policy = watch.DefaultPolicy()
	}
	s := &Store{db: db, key: o.Key, policy: o.Policy}
	if err = s.migrate(ctx, path, existing); err != nil {
		db.Close()
		return nil, fail(err)
	}
	return s, nil
}

func (s *Store) Close() error { return fail(s.db.Close()) }

func (s *Store) migrate(ctx context.Context, path string, existing bool) error {
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	var version int
	if err = s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(files) || version < 0 {
		return domain.E(domain.CodeUnsupported, "schema version", nil)
	}
	if version < len(files) && existing {
		if _, err = s.db.ExecContext(ctx, "VACUUM INTO ?", fmt.Sprintf("%s.%d.bak", path, time.Now().UnixNano())); err != nil {
			return err
		}
	}
	// Two first-openers can both hold read locks during the WAL upgrade.
	// SQLite returns SQLITE_BUSY immediately for that lock upgrade, bypassing busy_timeout.
	for attempt := 0; ; attempt++ {
		var mode string
		err = s.db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode)
		if err == nil {
			if path != ":memory:" && mode != "wal" {
				return domain.E(domain.CodeUnsupported, "WAL unavailable", nil)
			}
			break
		}
		var sqliteErr *driver.Error
		if !errors.As(err, &sqliteErr) || sqliteErr.Code()&255 != 5 || attempt == 8 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond << attempt):
		}
	}
	for i, f := range files {
		if !strings.HasPrefix(f.Name(), fmt.Sprintf("%04d_", i+1)) {
			return fmt.Errorf("unexpected migration %s", f.Name())
		}
		if i < version {
			continue
		}
		script, err := migrations.ReadFile("migrations/" + f.Name())
		if err != nil {
			return err
		}
		err = s.write(ctx, func(tx *sql.Tx) error {
			// Another opener may have advanced the schema while we waited.
			var v int
			if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
				return err
			}
			if v > len(files) {
				return domain.E(domain.CodeUnsupported, "schema version", nil)
			}
			if v > i {
				return nil
			}
			_, err := tx.ExecContext(ctx, string(script)+fmt.Sprintf("\nPRAGMA user_version=%d;", i+1))
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func fail(err error) error {
	if err == nil {
		return nil
	}
	var e *domain.Error
	if errors.As(err, &e) {
		return err
	}
	code := domain.CodeInternal
	switch {
	case errors.Is(err, sql.ErrNoRows):
		code = domain.CodeNotFound
	case errors.Is(err, context.Canceled):
		code = domain.CodeCanceled
	case errors.Is(err, context.DeadlineExceeded):
		code = domain.CodeTimeout
	}
	return domain.E(code, "sqlite", err)
}

func (s *Store) write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return fail(err)
	}
	return fail(tx.Commit())
}

type database interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func change(ctx context.Context, db database, q string, args ...any) error {
	r, err := db.ExecContext(ctx, q, args...)
	if err != nil {
		return fail(err)
	}
	n, err := r.RowsAffected()
	if err == nil && n == 0 {
		return fail(sql.ErrNoRows)
	}
	return fail(err)
}

type row interface{ Scan(...any) error }

func collect[T any](ctx context.Context, db database, scan func(row) (T, error), q string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fail(err)
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, fail(err)
		}
		out = append(out, v)
	}
	return out, fail(rows.Err())
}

func stamp(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}

func instant(n int64) time.Time { return time.UnixMilli(n).UTC() }

func optional(n *int64) *time.Time {
	if n == nil {
		return nil
	}
	t := instant(*n)
	return &t
}

func duration(n int64) time.Duration { return time.Duration(n) * time.Millisecond }
