package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"kindlescreensaver/internal/library"

	_ "modernc.org/sqlite"
)

type Store struct {
	db      *sql.DB
	DataDir string
}

func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "covers"), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "kindlewall.db"))
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, DataDir: dataDir}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
PRAGMA journal_mode=WAL;
CREATE TABLE IF NOT EXISTS books (
 id TEXT PRIMARY KEY, asin TEXT NOT NULL DEFAULT '', isbn TEXT NOT NULL DEFAULT '',
 title TEXT NOT NULL, author TEXT NOT NULL DEFAULT '', status TEXT NOT NULL,
 confidence TEXT NOT NULL, max_progress REAL NOT NULL DEFAULT 0, read_at TEXT NOT NULL DEFAULT '',
 cover_url TEXT NOT NULL DEFAULT '', cover_path TEXT NOT NULL DEFAULT '', cover_source TEXT NOT NULL DEFAULT '',
 excluded INTEGER NOT NULL DEFAULT 0, first_imported TEXT NOT NULL, last_imported TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS imports (
 id INTEGER PRIMARY KEY AUTOINCREMENT, imported_at TEXT NOT NULL, source_name TEXT NOT NULL,
 recognized INTEGER NOT NULL, completed INTEGER NOT NULL, warnings TEXT NOT NULL DEFAULT ''
);`)
	return err
}

func (s *Store) UpsertBooks(ctx context.Context, books []library.Book) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := `INSERT INTO books(id,asin,isbn,title,author,status,confidence,max_progress,read_at,cover_url,cover_path,cover_source,excluded,first_imported,last_imported)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET
 asin=CASE WHEN excluded.asin<>'' THEN excluded.asin ELSE books.asin END,
 isbn=CASE WHEN excluded.isbn<>'' THEN excluded.isbn ELSE books.isbn END,
 title=CASE WHEN excluded.title<>'' THEN excluded.title ELSE books.title END,
 author=CASE WHEN excluded.author<>'' THEN excluded.author ELSE books.author END,
 status=CASE WHEN books.status='read' OR excluded.status='read' THEN 'read' ELSE excluded.status END,
 confidence=CASE WHEN books.confidence='explicit' OR excluded.confidence='explicit' THEN 'explicit' ELSE excluded.confidence END,
 max_progress=MAX(books.max_progress,excluded.max_progress),
 read_at=CASE WHEN excluded.read_at<>'' THEN excluded.read_at ELSE books.read_at END,
 cover_url=CASE WHEN excluded.cover_url<>'' THEN excluded.cover_url ELSE books.cover_url END,
 last_imported=excluded.last_imported`
	for _, b := range books {
		_, err = tx.ExecContext(ctx, q, b.ID, b.ASIN, b.ISBN, b.Title, b.Author, b.Status, b.Confidence, b.MaxProgress, timeText(b.ReadAt), b.CoverURL, b.CoverPath, b.CoverSource, boolInt(b.Excluded), timeText(b.FirstImported), timeText(b.LastImported))
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) RecordImport(ctx context.Context, name string, recognized, completed int, warnings string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO imports(imported_at,source_name,recognized,completed,warnings) VALUES(?,?,?,?,?)`, time.Now().UTC().Format(time.RFC3339Nano), name, recognized, completed, warnings)
	return err
}

func (s *Store) Books(ctx context.Context) ([]library.Book, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,asin,isbn,title,author,status,confidence,max_progress,read_at,cover_url,cover_path,cover_source,excluded,first_imported,last_imported FROM books ORDER BY COALESCE(NULLIF(read_at,''),first_imported) DESC,title`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []library.Book
	for rows.Next() {
		var b library.Book
		var readAt, first, last string
		var excluded int
		if err := rows.Scan(&b.ID, &b.ASIN, &b.ISBN, &b.Title, &b.Author, &b.Status, &b.Confidence, &b.MaxProgress, &readAt, &b.CoverURL, &b.CoverPath, &b.CoverSource, &excluded, &first, &last); err != nil {
			return nil, err
		}
		b.Excluded = excluded != 0
		b.ReadAt = parseTime(readAt)
		b.FirstImported = parseTime(first)
		b.LastImported = parseTime(last)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) SetExcluded(ctx context.Context, id string, excluded bool) error {
	r, err := s.db.ExecContext(ctx, `UPDATE books SET excluded=? WHERE id=?`, boolInt(excluded), id)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n == 0 {
		return fmt.Errorf("book not found")
	}
	return nil
}

func (s *Store) SetCover(ctx context.Context, id, url, path, source string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE books SET cover_url=?,cover_path=?,cover_source=? WHERE id=?`, url, path, source, id)
	return err
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
func timeText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
func parseTime(v string) time.Time { t, _ := time.Parse(time.RFC3339Nano, v); return t }
