// Package core holds agenda's rules and its database. Everything else (the MCP
// server, the scheduler, the TUI) goes through a Store, so the same rules apply
// however a change arrives. It is the only package that contains SQL.
package core

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Names that agents cannot use.
const (
	System = "agenda" // agenda itself
	User   = "user"   // the person at the keyboard
)

// busyTimeout is how long to wait for another process to release the database.
const busyTimeout = 10 * time.Second

// Store is a handle on the database. It is safe for concurrent use, and several
// processes may have the same file open.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open opens the database at path, creating and migrating it as needed.
func Open(ctx context.Context, path string) (*Store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// Plans can be personal, so only the owner may read the file. SQLite gives
	// its companion files the same mode.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	// Write transactions take the lock up front, so everything a transaction
	// reads is still true when it writes. Read-only ones stay deferred.
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: url.Values{
		"_busy_timeout": {strconv.FormatInt(busyTimeout.Milliseconds(), 10)},
		"_journal_mode": {"WAL"},
		"_synchronous":  {"NORMAL"},
		"_foreign_keys": {"1"},
		"_txlock":       {"immediate"},
	}.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, now: time.Now}
	// Turning on WAL needs the file to itself for a moment, and SQLite reports
	// that as busy without waiting for _busy_timeout. It matters when the server
	// and the UI are started together on a new database.
	err = s.migrate(ctx)
	for deadline := time.Now().Add(busyTimeout); isBusy(err) && time.Now().Before(deadline); err = s.migrate(ctx) {
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return s, nil
}

// isBusy reports whether another connection held the database.
func isBusy(err error) bool {
	var e *sqlite.Error
	return errors.As(err, &e) && e.Code()&0xff == sqlite3.SQLITE_BUSY // the rest is detail
}

func (s *Store) Close() error { return s.db.Close() }

// Backup writes a complete, consistent copy to a new file. It is safe while
// other processes are using the database.
func (s *Store) Backup(ctx context.Context, path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err // most often because the file exists, which is never overwritten
	}
	f.Close()
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

// migrate applies the numbered files that the database has not seen yet. It
// runs in one write transaction, so two processes starting together are safe.
func (s *Store) migrate(ctx context.Context) error {
	files, err := fs.Glob(migrations, "migrations/*.sql") // sorted by name
	if err != nil {
		return err
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		var version int
		if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if version > len(files) {
			return fmt.Errorf("the database is at version %d but this agenda only knows %d; upgrade agenda", version, len(files))
		}
		for _, name := range files[version:] {
			b, err := migrations.ReadFile(name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(string(b)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		if version < len(files) {
			if err := nameNewPlans(tx); err != nil { // those from before plans had codes
				return err
			}
		}
		_, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", len(files)))
		return err
	})
}

// write runs fn in a transaction that holds the write lock from the start.
func (s *Store) write(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.tx(ctx, nil, fn)
}

// read runs fn against one consistent snapshot, without blocking writers.
func (s *Store) read(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.tx(ctx, &sql.TxOptions{ReadOnly: true}, fn)
}

func (s *Store) tx(ctx context.Context, opts *sql.TxOptions, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, opts)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// query runs a SELECT and calls scan once per row.
func query(tx *sql.Tx, scan func(*sql.Rows) error, q string, args ...any) error {
	rows, err := tx.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// insert runs an INSERT and returns the new row's ID.
func insert(tx *sql.Tx, q string, args ...any) (int64, error) {
	res, err := tx.Exec(q, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// millis scans Unix milliseconds into a time. NULL leaves the zero time.
type millis struct{ t *time.Time }

func (m millis) Scan(v any) error {
	switch v := v.(type) {
	case nil:
		*m.t = time.Time{}
	case int64:
		*m.t = time.UnixMilli(v)
	default:
		return fmt.Errorf("cannot read a time from %T", v)
	}
	return nil
}

// notFound turns sql.ErrNoRows into something a caller can act on.
func notFound(err error, what string, id int64) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("there is no %s %d", what, id)
	}
	return err
}

// required trims *s and rejects it when nothing is left.
func required(what string, s *string) error {
	if *s = strings.TrimSpace(*s); *s == "" {
		return fmt.Errorf("%s is required", what)
	}
	return nil
}

// requiredAll applies required to every item.
func requiredAll(what string, items []string) error {
	for i := range items {
		if err := required(fmt.Sprintf("%s %d", what, i+1), &items[i]); err != nil {
			return err
		}
	}
	return nil
}
