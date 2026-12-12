package store

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"vibeq/internal/paths"

	_ "modernc.org/sqlite"
)

const requestIndex = `CREATE UNIQUE INDEX IF NOT EXISTS request_keys ON parents(requester,request_key)`

// Compare both the installed definitions and SQLite's own schema counter.
// A changed binary or a restored older schema must still run the upgrader.
var schemaDigest = Hash(strings.Join([]string{schema, strings.Join(alters, "\x00"), requestIndex, eventSchema}, "\x00"))

func Open(repo string) (*Store, error) {
	if err := os.MkdirAll(paths.Dir(repo), 0755); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(paths.DB(repo))
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Set("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Set("_txlock", "immediate")
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(repo); err != nil {
		db.Close()
		return nil, fmt.Errorf("open project database: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) currentSchema() (bool, error) {
	var found bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='vibeq_schema')`).Scan(&found); err != nil || !found {
		return false, err
	}
	var ready bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM vibeq_schema WHERE digest=? AND generation=(SELECT schema_version FROM pragma_schema_version))`, schemaDigest).Scan(&ready)
	return ready, err
}

func (s *Store) migrate(repo string) error {
	// Changing journal mode on a new database can return SQLITE_BUSY
	// immediately, even with busy_timeout. Serialize connection startup
	// across the TUI, clients and worker. The lock ends before any normal
	// reads, transactions or external work.
	dir, err := os.Open(paths.Dir(repo))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	if ready, err := s.currentSchema(); err != nil || ready {
		return err
	}

	// WAL persists in the file. Connection-local settings live in the DSN.
	if _, err := s.db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		return fmt.Errorf("enable WAL: %w", err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(schema); err != nil {
		return fmt.Errorf("create tables: %w", err)
	}
	for _, stmt := range alters {
		if _, err := tx.Exec(stmt); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return fmt.Errorf("upgrade tables: %w", err)
		}
	}
	if _, err := tx.Exec(requestIndex); err != nil {
		return err
	}
	if _, err := tx.Exec(eventSchema); err != nil {
		return fmt.Errorf("upgrade task activity: %w", err)
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS vibeq_schema (
       id INTEGER PRIMARY KEY CHECK(id=1), digest TEXT NOT NULL, generation INTEGER NOT NULL
    )`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO vibeq_schema(id,digest,generation)
        SELECT 1,?,schema_version FROM pragma_schema_version`, schemaDigest); err != nil {
		return err
	}
	return tx.Commit()
}

// DataVersion changes when another connection commits. Compare values only
// on the same open Store, and use that connection solely for observation.
func (s *Store) DataVersion() (int64, error) {
	var version int64
	err := s.db.QueryRow("PRAGMA data_version").Scan(&version)
	return version, err
}
