package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound                  = errors.New("记录不存在")
	ErrAlreadySubmitted          = errors.New("该类别已提交，不可重复提交")
	ErrDuplicateName             = errors.New("名称已存在")
	ErrDuplicateOrder            = errors.New("序号已被使用")
	ErrCategoryHasSubmissions    = errors.New("该类别已有评委提交记录")
	ErrParticipantHasSubmissions = errors.New("该选手已有评分或投票记录")
)

// RequestError carries a domain/validation HTTP status code, optional structured payload fields,
// and a user-facing message from the store layer.
type RequestError struct {
	Status  int
	Message string
	Extra   map[string]any
}

func (e *RequestError) Error() string {
	return e.Message
}

func reqErr(status int, format string, args ...any) error {
	return &RequestError{
		Status:  status,
		Message: fmt.Sprintf(format, args...),
	}
}

func reqErrExtra(status int, extra map[string]any, format string, args ...any) error {
	return &RequestError{
		Status:  status,
		Message: fmt.Sprintf(format, args...),
		Extra:   extra,
	}
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type Store struct {
	db     *sql.DB
	driver string
}

// Open connects to SQLite or MySQL and configures safe pool settings.
func Open(driver, dsn string) (*Store, error) {
	d := strings.ToLower(strings.TrimSpace(driver))
	if d == "" {
		d = "sqlite"
	}

	switch d {
	case "sqlite":
		if dsn == "" {
			dsn = "./data/score.db"
		}
		if dsn != ":memory:" && !strings.HasPrefix(dsn, "file:") {
			dir := filepath.Dir(dsn)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create sqlite dir: %w", err)
			}
		}
		fullDSN := dsn
		sep := "?"
		if strings.Contains(fullDSN, "?") {
			sep = "&"
		}
		if !strings.Contains(fullDSN, "foreign_keys") {
			fullDSN += sep + "_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
		}
		db, err := sql.Open("sqlite", fullDSN)
		if err != nil {
			return nil, fmt.Errorf("open sqlite: %w", err)
		}
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		db.SetConnMaxLifetime(0)
		if err := db.Ping(); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("ping sqlite: %w", err)
		}
		return &Store{db: db, driver: "sqlite"}, nil

	case "mysql":
		if dsn == "" {
			return nil, errors.New("mysql DSN is required")
		}
		fullDSN := dsn
		if !strings.Contains(fullDSN, "parseTime=") {
			sep := "?"
			if strings.Contains(fullDSN, "?") {
				sep = "&"
			}
			fullDSN += sep + "parseTime=true&charset=utf8mb4"
		}
		db, err := sql.Open("mysql", fullDSN)
		if err != nil {
			return nil, fmt.Errorf("open mysql: %w", err)
		}
		db.SetMaxOpenConns(25)
		db.SetMaxIdleConns(10)
		db.SetConnMaxLifetime(5 * time.Minute)
		if err := db.Ping(); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("ping mysql: %w", err)
		}
		return &Store{db: db, driver: "mysql"}, nil

	default:
		return nil, fmt.Errorf("unsupported db driver: %s", driver)
	}
}

func (s *Store) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *Store) Driver() string {
	return s.driver
}

// withTx runs fn inside a database transaction, rolling back on error or panic.
func (s *Store) withTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
			panic(r)
		}
	}()
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// lockSiteConfigShareTx acquires a shared lock on site_config(1) in MySQL so concurrent
// judge submissions run in parallel with each other while serializing against global config edits.
func (s *Store) lockSiteConfigShareTx(ctx context.Context, tx *sql.Tx) error {
	if s.driver != "mysql" {
		return nil
	}
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM site_config WHERE id = 1 LOCK IN SHARE MODE`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// lockSiteConfigUpdateTx acquires an exclusive lock on site_config(1) in MySQL.
func (s *Store) lockSiteConfigUpdateTx(ctx context.Context, tx *sql.Tx) error {
	if s.driver != "mysql" {
		return nil
	}
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM site_config WHERE id = 1 FOR UPDATE`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// lockCategoriesUpdateTx acquires exclusive row locks on specific categories (or all categories
// when no IDs are provided) in canonical ascending ID order to prevent MySQL cross-operation races and deadlocks.
func (s *Store) lockCategoriesUpdateTx(ctx context.Context, tx *sql.Tx, categoryIDs ...int64) error {
	if s.driver != "mysql" {
		return nil
	}
	if len(categoryIDs) == 0 {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM categories ORDER BY id ASC FOR UPDATE`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return err
			}
		}
		return rows.Close()
	}
	sorted := slices.Clone(categoryIDs)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	for _, cid := range sorted {
		if cid <= 0 {
			continue
		}
		var id int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM categories WHERE id = ? FOR UPDATE`, cid).Scan(&id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

// lockJudgesUpdateTx acquires exclusive row locks on specific judges (or all judges in ascending ID order)
// in MySQL, strictly following site_config -> categories -> judges lock ordering to avoid deadlocks.
func (s *Store) lockJudgesUpdateTx(ctx context.Context, tx *sql.Tx, judgeIDs ...int64) error {
	if s.driver != "mysql" {
		return nil
	}
	if len(judgeIDs) == 0 {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM judges ORDER BY id ASC FOR UPDATE`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return err
			}
		}
		return rows.Close()
	}
	sorted := slices.Clone(judgeIDs)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	for _, jid := range sorted {
		if jid <= 0 {
			continue
		}
		var id int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM judges WHERE id = ? FOR UPDATE`, jid).Scan(&id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

// lockJudgeByTokenShareTx acquires a shared lock on the matching judge row by token in MySQL,
// synchronizing submissions against concurrent judge edits, permission changes, and non-force deletes.
func (s *Store) lockJudgeByTokenShareTx(ctx context.Context, tx *sql.Tx, token string) error {
	if s.driver != "mysql" {
		return nil
	}
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM judges WHERE token = ? LOCK IN SHARE MODE`, strings.TrimSpace(token)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}
