package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func TestTransactionRollbackAndIdempotency(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	action := func(tx *Tx) error {
		p, e := tx.User("101")
		if e != nil {
			return e
		}
		if e = tx.Change("101", &p, -100, "test"); e != nil {
			return e
		}
		return tx.SaveUser("101", p)
	}
	if err := s.Transact(ctx, "once", action); err != nil {
		t.Fatal(err)
	}
	if err := s.Transact(ctx, "once", action); !errors.Is(err, domain.ErrDuplicate) {
		t.Fatal(err)
	}
	if err := s.Transact(ctx, "rollback", func(tx *Tx) error {
		if err := action(tx); err != nil {
			return err
		}
		return errors.New("stop")
	}); err == nil {
		t.Fatal("expected rollback")
	}
	p, err := s.User(ctx, "101")
	if err != nil || p.Carats != 14900 {
		t.Fatal(p, err)
	}
	ledger, err := s.Ledger(ctx, "101")
	if err != nil || len(ledger) != 1 {
		t.Fatal(ledger, err)
	}
}
func TestLegacyImportAndBackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	users := filepath.Join(dir, "user_data.json")
	news := filepath.Join(dir, "seen_news.json")
	u := []byte(`{"101":{"carats":23456,"owned_chars":["Gold Ship"],"bookmarks":[{"title":"Saved","url":"https://example.com/news","saved_at":"29/12/2026 10:00"}]},"102":{"pulls":10,"extension":{"count":9007199254740993}}}`)
	n := []byte(`{"initialized":true,"seen":["id1","id2"],"recent_texts":["older news"],"likes":{"msg1":["101"]},"archive":[{"title":"Tin đã lưu","url":"https://example.com/news","date":"29/12/2026 10:00"}],"settings":{"news_channel_id":1234567890123456789,"auto_thread":true}}`)
	if err := os.WriteFile(users, u, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(news, n, 0600); err != nil {
		t.Fatal(err)
	}
	s := testStore(t)
	result, err := s.ImportLegacy(ctx, users, news)
	if err != nil || result.Users != 2 || result.Seen != 2 || result.Archive != 1 || result.Likes != 1 {
		t.Fatal(result, err)
	}
	p, _ := s.User(ctx, "101")
	if p.Carats != 23456 || len(p.Owned) != 1 || len(p.Bookmarks) != 1 {
		t.Fatal(p)
	}
	p, _ = s.User(ctx, "102")
	if p.Carats != 15000 || p.Pulls != 10 || p.Pity != 0 || len(p.Shards) != 0 {
		t.Fatal(p)
	}
	var extra int64
	if err := s.DB.QueryRow(`SELECT json_extract(profile,'$.extension.count') FROM users WHERE id='102'`).Scan(&extra); err != nil || extra != 9007199254740993 {
		t.Fatal("lost imported extension", extra, err)
	}
	if _, err = s.ImportLegacy(ctx, users, news); err == nil {
		t.Fatal("reimport accepted")
	}
	got, _ := os.ReadFile(users)
	if string(got) != string(u) {
		t.Fatal("source changed")
	}
	path := filepath.Join(t.TempDir(), "snapshot.db")
	if err = s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err = s.Backup(ctx, path); err == nil {
		t.Fatal("overwrote backup")
	}
	backup, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	p, err = backup.User(ctx, "101")
	if err != nil || p.Carats != 23456 {
		t.Fatal(p, err)
	}
}
func TestInvalidImportRollsBack(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	u := filepath.Join(dir, "u.json")
	n := filepath.Join(dir, "n.json")
	_ = os.WriteFile(u, []byte(`{"101":{"carats":-1}}`), 0600)
	_ = os.WriteFile(n, []byte(`{}`), 0600)
	if _, err := s.ImportLegacy(context.Background(), u, n); err == nil {
		t.Fatal("negative balance accepted")
	}
	count, _ := s.Count(context.Background())
	if count != 0 {
		t.Fatal("partial import")
	}
}
func TestLikesSessionsAndArchive(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	n, err := s.Like(ctx, "like1", "m", "u")
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	n, err = s.Like(ctx, "like2", "m", "u")
	if err != nil || n != 0 {
		t.Fatal(n, err)
	}
	session := domain.Session{ID: "s", Kind: "poll", Owner: "u", Guild: "g", Channel: "c", State: "active", Expires: time.Now().Unix() - 1, Payload: []byte(`{}`)}
	if err = s.SaveSession(ctx, session); err != nil {
		t.Fatal(err)
	}
	due, err := s.Sessions(ctx, "u", "poll", true)
	if err != nil || len(due) != 1 {
		t.Fatal(due, err)
	}
	a := domain.Article{ID: "a", Title: "test", URL: "https://example.com/news"}
	if err = s.RecordNews(ctx, a, "fingerprint", "posted", "m"); err != nil {
		t.Fatal(err)
	}
	archive, err := s.Archive(ctx)
	if err != nil || len(archive) != 1 {
		t.Fatal(archive, err)
	}
	recent, err := s.Recent(ctx)
	if err != nil || len(recent) != 1 {
		t.Fatal(recent, err)
	}
	if _, err = s.Ranking(ctx, "id; DROP TABLE users;"); err == nil {
		t.Fatal("unsafe sort accepted")
	}
}

func TestSessionSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "persistent.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Session{ID: "giveaway", Kind: "giveaway", Owner: "alice", Guild: "guild", Channel: "channel", Message: "message", State: "active", Expires: time.Now().Add(time.Hour).Unix(), Payload: []byte(`{"participants":{"alice":true}}`)}
	if err = s.SaveSession(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Session(context.Background(), want.ID)
	if err != nil || string(got.Payload) != string(want.Payload) || got.Expires != want.Expires || got.Message != want.Message || got.State != want.State {
		t.Fatal(got, err)
	}
}
