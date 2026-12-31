package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
)

func seedV20(t *testing.T, s *Store) {
	t.Helper()
	err := s.Transact(context.Background(), "legacy-key", func(tx *Tx) error {
		_, err := tx.Exec(`INSERT INTO users(id,carats,quiz_score,ssr_count,training_points,profile) VALUES('old',10200,17,4,23,?)`,
			`{"carats":10200,"pulls":32,"ssr_count":4,"quiz_score":17,"training":{"A":17,"B":6},"owned_chars":["A","B"],"last_train":"2026-12-31","favorites":["A"],"bookmarks":[],"savings_goal":30000,"extra":"untouched"}`)
		if err != nil {
			return err
		}
		for _, raw := range []string{
			`[{"name":"A","stars":3,"is_new":true}]`,
			`[{"name":"A","stars":3,"is_new":false}]`,
			`[{"name":"B","stars":1,"is_new":true}]`,
			`[{"name":"B","stars":1,"is_new":false}]`,
			`[{"name":"B","stars":1,"is_new":false}]`,
		} {
			if _, err = tx.Exec(`INSERT INTO pulls(user_id,payload,at) VALUES('old',?,1)`, raw); err != nil {
				return err
			}
		}
		return tx.Set("news_channel_id", "channel")
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCreditOldPullsOnceAcrossRollbackRestartAndRestore(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	seedV20(t, s)
	reject := errors.New("rollback")
	if err := s.Transact(ctx, "first", func(tx *Tx) error {
		p, err := tx.User("old")
		if err != nil || p.Pity != 3 || p.Shards["A"] != 10 || p.Shards["B"] != 2 {
			t.Fatal(p, err)
		}
		return reject
	}); !errors.Is(err, reject) {
		t.Fatal(err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT count(*) FROM users WHERE json_type(profile,'$.progression') IS NOT NULL`).Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	check := func(db *Store) {
		p, err := db.User(ctx, "old")
		if err != nil || p.Carats != 10200 || p.SSRCount != 4 || p.Pulls != 32 || p.QuizScore != 17 || p.LastTrain != "2026-12-31" || p.SavingsGoal != 30000 || len(p.Favorites) != 1 || len(p.Owned) != 2 || p.Pity != 3 || p.Shards["A"] != 10 || p.Shards["B"] != 2 || p.Attributes["A"].Total() != 17 || p.Attributes["B"].Total() != 6 {
			t.Error(p, err)
		}
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() { defer wg.Done(); check(s) }()
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	if err := s.DB.QueryRow(`SELECT count(*) FROM users WHERE json_extract(profile,'$.extra')='untouched' AND json_extract(profile,'$.progression.version')=1 AND training_points=23 AND carats=10200`).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err := s.DB.QueryRow(`SELECT count(*) FROM ledger`).Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if history, err := s.PullHistory(ctx, "old"); err != nil || len(history) != 5 || string(history[0]) != `[{"name":"B","stars":1,"is_new":false}]` {
		t.Fatal(history, err)
	}
	now := time.Now()
	if _, err := s.DailyBackup(ctx, now, 7); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{s.path, filepath.Join(s.path+".backups", now.In(domain.VN).Format(dailyLayout))} {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		check(db)
		var channel string
		if err := db.Setting(ctx, "news_channel_id", &channel); err != nil || channel != "channel" {
			t.Fatal(channel, err)
		}
		if err := db.Transact(ctx, "legacy-key", func(*Tx) error { return nil }); !errors.Is(err, domain.ErrDuplicate) {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLegacyPityUsesAllBatchesAndOnlyKnownDuplicates(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	seedV20(t, s)
	if err := s.Transact(ctx, "prepare", func(tx *Tx) error {
		for _, raw := range []string{`invalid`, `[{"name":"unknown","stars":3,"is_new":false}]`, `[{"name":"B","stars":2}]`} {
			if _, err := tx.Exec("INSERT INTO pulls(user_id,payload,at) VALUES('old',?,1)", raw); err != nil {
				return err
			}
		}
		batch := make([]domain.Pull, 10)
		for i := range batch {
			batch[i] = domain.Pull{Name: "B", Stars: 1}
		}
		for i := range 12 {
			if _, err := tx.Exec("INSERT INTO pulls(user_id,payload,at) VALUES('old',?,?)", string(Encode(batch)), i); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p, err := s.User(ctx, "old")
	if err != nil || p.Pity != domain.PityLimit-1 || p.Shards["B"] != 122 || p.Shards["unknown"] != 0 {
		t.Fatal(p, err)
	}
	if _, err := s.DB.Exec(`UPDATE users SET profile=json_set(profile,'$.progression.version',?)`, domain.ProgressionVersion+1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.User(ctx, "old"); err == nil {
		t.Fatal("future profile silently accepted")
	}
	for i := range 3 {
		p, err = s.User(ctx, fmt.Sprint(i))
		if err != nil || p.Pity != 0 || len(p.Shards) != 0 {
			t.Fatal(p, err)
		}
	}
}

func TestFirstWriteMigratesWithoutLosingExtraFields(t *testing.T) {
	s := testStore(t)
	seedV20(t, s)
	if _, err := s.DB.Exec(`UPDATE users SET profile=replace(profile, 'savings_goal', 'Savings_Goal') WHERE id='old'`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := range 2 {
		if err := s.Transact(ctx, fmt.Sprint("write", i), func(tx *Tx) error {
			p, err := tx.User("old")
			if err != nil {
				return err
			}
			p.SavingsGoal = 0
			p.Shards["A"]--
			if err = tx.SaveUser("old", p); err != nil {
				return err
			}
			return tx.SaveUser("other", domain.NewProfile())
		}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE json_extract(profile, '$.extra')='untouched' AND id='old' AND json_extract(profile,'$.progression.shards.A')=8 AND json_type(profile,'$.savings_goal') IS NULL`).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE json_type(profile, '$.extra') IS NOT NULL`).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if p, err := s.User(ctx, "old"); err != nil || p.SavingsGoal != 0 {
		t.Fatal("old goal returned", p.SavingsGoal, err)
	}
	for _, raw := range []string{`null`, `{} {}`, `{"carats":"abc"}`, `{"owned_chars":["A"],"progression":{"shards":{"A":5}}}`} {
		if _, err := s.DB.Exec(`UPDATE users SET profile=? WHERE id='old'`, raw); err != nil {
			t.Fatal(err)
		}
		if _, err := s.User(ctx, "old"); err == nil {
			t.Fatal("accepted a damaged profile")
		}
	}
}
