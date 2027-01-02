package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	_ "modernc.org/sqlite"
)

func TestDecodeProfileClearsStaleExtraFields(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.Transact(ctx, "", func(tx *Tx) error {
		_, err := tx.Exec(`INSERT INTO users(id,carats,quiz_score,ssr_count,training_points,profile) VALUES('u',15000,0,0,0,?)`,
			`{"carats":15000,"pulls":0,"ssr_count":0,"quiz_score":0,"training":{},"owned_chars":[],"bookmarks":[],"extra":"keep"}`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Transact(ctx, "", func(tx *Tx) error {
		p, err := tx.User("u")
		if err != nil {
			return err
		}
		if p.Carats != 15000 {
			t.Fatalf("unexpected carats: %d", p.Carats)
		}
		// Simulate the row becoming clean in the same transaction.
		if _, err := tx.Exec(`UPDATE users SET profile=? WHERE id='u'`, `{"carats":15000,"pulls":0,"ssr_count":0,"quiz_score":0,"quiz_played":0,"bookmarks":[],"owned_chars":[],"streak":0,"best_streak":0,"favorites":[],"wishlist":[],"inventory":[],"title":"","last_work":0,"last_train":"","training":{},"progression":{"version":1,"pity":0,"shards":{},"star_levels":{},"attributes":{}},"quest_date":"","quest_progress":{},"quest_claimed":{}}`); err != nil {
			return err
		}
		p2, err := tx.User("u")
		if err != nil {
			return err
		}
		p2.Carats = 14999
		return tx.SaveUser("u", p2)
	}); err != nil {
		t.Fatal(err)
	}
	var extra sql.NullString
	if err := s.DB.QueryRow(`SELECT json_extract(profile,'$.extra') FROM users WHERE id='u'`).Scan(&extra); err != nil {
		t.Fatal(err)
	}
	if extra.Valid {
		t.Fatalf("stale extra field resurrected: %q", extra.String)
	}
}

func TestVerifySnapshotRejectsIncompleteSchema(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`CREATE TABLE users(id TEXT PRIMARY KEY)`,
		`CREATE TABLE settings(key TEXT PRIMARY KEY)`,
		`CREATE TABLE operations(key TEXT PRIMARY KEY)`,
		`CREATE TABLE ledger(id INTEGER PRIMARY KEY)`,
		`CREATE TABLE news(id TEXT PRIMARY KEY)`,
		`CREATE TABLE sessions(id TEXT PRIMARY KEY)`,
		`CREATE TABLE pulls(id INTEGER PRIMARY KEY)`,
	}
	for _, st := range stmts {
		if _, err := db.Exec(st); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := verifySnapshot(context.Background(), path); err == nil {
		t.Fatal("expected incomplete schema to be rejected")
	}
}

func TestImportLegacyRejectsEmptyIDs(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	users := filepath.Join(dir, "u.json")
	news := filepath.Join(dir, "n.json")
	if err := os.WriteFile(users, []byte(`{"101":{"carats":15000}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(news, []byte(`{"seen":[""]}`), 0600); err != nil {
		t.Fatal(err)
	}
	s := testStore(t)
	if _, err := s.ImportLegacy(ctx, users, news); err == nil {
		t.Fatal("expected empty seen id to fail")
	}
	count, _ := s.Count(ctx)
	if count != 0 {
		t.Fatal("partial import on empty seen id")
	}

	s2 := testStore(t)
	if err := os.WriteFile(news, []byte(`{"likes":{"":["101"]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.ImportLegacy(ctx, users, news); err == nil {
		t.Fatal("expected empty like message id to fail")
	}

	s3 := testStore(t)
	if err := os.WriteFile(news, []byte(`{"likes":{"msg":[""]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s3.ImportLegacy(ctx, users, news); err == nil {
		t.Fatal("expected empty like user id to fail")
	}
}

func TestRecordNewsAndLikeRejectEmptyIDs(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.RecordNews(ctx, domain.Article{ID: "", Title: "t", URL: "https://example.com"}, "fp", "seen", ""); err == nil {
		t.Fatal("expected empty news id error")
	}
	if _, err := s.Like(ctx, "k", "", "u"); err == nil {
		t.Fatal("expected empty message id error")
	}
	if _, err := s.Like(ctx, "k2", "m", ""); err == nil {
		t.Fatal("expected empty user id error")
	}
}

func TestBackupRejectsEmptyPath(t *testing.T) {
	s := testStore(t)
	if err := s.Backup(context.Background(), ""); err == nil {
		t.Fatal("expected empty backup path error")
	}
}
