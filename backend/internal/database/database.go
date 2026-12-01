package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// Open membuka koneksi SQLite dan mengaktifkan PRAGMA yang diwajibkan
// kontrak: journal_mode=WAL dan foreign_keys=ON.
//
// Pragma dipasang lewat DSN (bukan sekali Exec) supaya setiap koneksi baru
// yang dibuat connection pool juga mendapat PRAGMA foreign_keys=ON.
// Opsi _txlock=immediate membuat setiap transaksi dimulai dengan
// BEGIN IMMEDIATE sesuai aturan atomisitas di AGENTS.md.
func Open(dbPath string) (*sql.DB, error) {
	dsn := fmt.Sprintf(
		"file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_txlock=immediate",
		dbPath,
	)

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("buka koneksi sqlite: %w", err)
	}

	// Satu koneksi tulis agar BEGIN IMMEDIATE tidak saling mengunci diri sendiri.
	db.SetMaxOpenConns(1)

	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	// Verifikasi pragma benar-benar aktif; gagal keras kalau tidak.
	if err := verifyPragmas(ctx, db); err != nil {
		db.Close()
		return nil, err
	}

	return db, nil
}

func verifyPragmas(ctx context.Context, db *sql.DB) error {
	var journalMode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		return fmt.Errorf("baca journal_mode: %w", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		return fmt.Errorf("journal_mode tidak WAL (dapat %q)", journalMode)
	}

	var foreignKeys int
	if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		return fmt.Errorf("baca foreign_keys: %w", err)
	}
	if foreignKeys != 1 {
		return fmt.Errorf("foreign_keys tidak aktif")
	}

	return nil
}

// Migrate menjalankan skema dari berkas SQL (specs/schema.sql).
// Migrasi bersifat idempotent: dilewati bila tabel inti sudah ada.
func Migrate(ctx context.Context, db *sql.DB, schemaPath string) error {
	exists, err := tableExists(ctx, db, "products")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	raw, err := os.ReadFile(schemaPath)
	if err != nil {
		return fmt.Errorf("baca skema %s: %w", schemaPath, err)
	}

	for _, stmt := range splitStatements(string(raw)) {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "already exists") {
				continue
			}
			return fmt.Errorf("jalankan migrasi: %w", err)
		}
	}

	return nil
}

func tableExists(ctx context.Context, db *sql.DB, name string) (bool, error) {
	var count int
	err := db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sqlite_master WHERE type = 'table' AND name = ?`, name,
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("cek tabel %s: %w", name, err)
	}
	return count > 0, nil
}

// splitStatements memecah berkas .sql menjadi statement individual.
func splitStatements(sqlText string) []string {
	var out []string
	for _, part := range strings.Split(sqlText, ";") {
		stmt := strings.TrimSpace(part)
		if stmt == "" {
			continue
		}
		out = append(out, stmt)
	}
	return out
}

// LocateSchema mencari specs/schema.sql dengan menelusuri direktori kerja
// ke atas sampai root. Mendukung layout Development/specs/ maupun specs/.
func LocateSchema() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("ambil direktori kerja: %w", err)
	}

	for {
		candidates := []string{
			filepath.Join(dir, "Development", "specs", "schema.sql"),
			filepath.Join(dir, "specs", "schema.sql"),
		}
		for _, candidate := range candidates {
			if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
				return candidate, nil
			}
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("schema.sql tidak ditemukan (dicari dari direktori kerja ke atas)")
		}
		dir = parent
	}
}
