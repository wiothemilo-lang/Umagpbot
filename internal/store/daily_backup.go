package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
)

// Each database has its own directory. Only the filenames produced here are
// eligible for rotation. Never include .env, the runtime or hand-made archives.
const dailyLayout = "umagp-2006-01-02.db"

type DailySnapshot struct {
	Date    string
	Created bool
	Kept    int
}

func existingDB(path, mode string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "mode=" + mode}
	if filepath.VolumeName(abs) != "" {
		u.Path = "/" + u.Path
	}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func dirEntryRegular(entry os.DirEntry) (bool, error) {
	if t := entry.Type(); t != 0 {
		return t.IsRegular(), nil
	}
	info, err := entry.Info()
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

func verifySnapshot(ctx context.Context, path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("invalid daily snapshot file")
	}
	db, err := existingDB(path, "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New("daily snapshot failed SQLite quick_check")
	}
	// A valid but unrelated SQLite file must not trigger pruning.
	required := []string{"meta", "users", "operations", "ledger", "pulls", "settings", "news", "recent", "likes", "sessions", "feedback", "teams", "league_matches"}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('meta','users','operations','ledger','pulls','settings','news','recent','likes','sessions','feedback','teams','league_matches')`).Scan(&count); err != nil {
		return err
	}
	if count != len(required) {
		return errors.New("unexpected daily snapshot schema")
	}
	return nil
}

func (s *Store) createDaily(ctx context.Context, dir, dst string) error {
	// Keep writes to the live database available while SQLite reads its WAL.
	// VACUUM INTO opens an attached destination for writing. mode=rw avoids
	// ever creating an empty source if the live file was moved.
	db, err := existingDB(s.path, "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	tmp, err := os.MkdirTemp(dir, ".building-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, "snapshot.db")
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return fmt.Errorf("daily snapshot: %w", err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	if err := verifySnapshot(ctx, path); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Publishing a hard link is atomic and fails if another snapshot won.
	return os.Link(path, dst)
}

// DailyBackup is called only by the live bot. Reopening on the same Vietnam
// date revalidates the existing file, including after an interrupted rotation.
func (s *Store) DailyBackup(ctx context.Context, now time.Time, keep int) (DailySnapshot, error) {
	result := DailySnapshot{Date: domain.Date(now)}
	if keep < 1 || keep > 30 || s.path == "" || s.path == ":memory:" {
		return result, errors.New("invalid daily backup settings")
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	dir := s.path + ".backups"
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return result, err
	}
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		return result, errors.New("invalid daily backup directory")
	}
	name := now.In(domain.VN).Format(dailyLayout)
	dst := filepath.Join(dir, name)
	if _, err := os.Lstat(dst); os.IsNotExist(err) {
		err = s.createDaily(ctx, dir, dst)
		if err != nil && !os.IsExist(err) {
			return result, err
		}
		result.Created = err == nil
	} else if err != nil {
		return result, err
	}
	if !result.Created {
		if err := verifySnapshot(ctx, dst); err != nil {
			return result, err
		}
	}
	entries, err := os.ReadDir(dir) // sorted oldest first for our date format
	if err != nil {
		return result, err
	}
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		regular, err := dirEntryRegular(entry)
		if err != nil {
			return result, err
		}
		if !regular || entry.Name() > name {
			continue
		}
		if d, err := time.Parse(dailyLayout, entry.Name()); err != nil || d.Format(dailyLayout) != entry.Name() {
			continue
		}
		if result.Kept < keep {
			result.Kept++
			continue
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !os.IsNotExist(err) {
			return result, err
		}
	}
	return result, nil
}
