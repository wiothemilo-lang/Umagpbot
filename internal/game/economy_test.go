package game

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func service(t *testing.T) *Service {
	t.Helper()
	s, e := store.Open(filepath.Join(t.TempDir(), "game.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return New(s)
}
func TestStars(t *testing.T) {
	for _, v := range []struct {
		roll float64
		last bool
		want int
	}{{0, false, 3}, {.02999, true, 3}, {.03, false, 2}, {.20999, false, 2}, {.21, false, 1}, {.99, true, 2}} {
		if got := Star(v.roll, v.last); got != v.want {
			t.Fatalf("%+v = %d", v, got)
		}
	}
}
func TestConcurrentDailyAndSpending(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	var successes atomic.Int64
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := g.Daily(ctx, fmt.Sprint("daily", i), "101"); err == nil {
				successes.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal(successes.Load())
	}
	p, _ := g.Store.User(ctx, "101")
	if p.Carats != 18000 {
		t.Fatal(p.Carats)
	}
	successes.Store(0)
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, _, err := g.Roll(ctx, fmt.Sprint("roll", i), "102", 10, domain.Pool3); err == nil {
				successes.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if successes.Load() != 10 {
		t.Fatal(successes.Load())
	}
	p, _ = g.Store.User(ctx, "102")
	if p.Carats != 0 || p.Pulls != 100 {
		t.Fatal(p)
	}
}
func TestEconomyFeatures(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, domain.VN)
	g.Now = func() time.Time { return now }
	p, err := g.Daily(ctx, "d1", "101")
	if err != nil || p.Streak != 1 {
		t.Fatal(p, err)
	}
	now = now.AddDate(0, 0, 1)
	p, err = g.Daily(ctx, "d2", "101")
	if err != nil || p.Streak != 2 {
		t.Fatal(p, err)
	}
	if err = g.Transfer(ctx, "gift", "101", "202", 500); err != nil {
		t.Fatal(err)
	}
	if err = g.Transfer(ctx, "gift", "101", "202", 500); err == nil {
		t.Fatal("duplicate gift")
	}
	other, _ := g.Store.User(ctx, "202")
	if other.Carats != 15500 {
		t.Fatal(other)
	}
	if err = g.Transfer(ctx, "bad", "101", "101", 1); err == nil {
		t.Fatal("self transfer")
	}
	if err = g.Transfer(ctx, "bad2", "101", "202", -1); err == nil {
		t.Fatal("negative transfer")
	}
	if err = g.Buy(ctx, "buy", "101", "title-rookie"); err != nil {
		t.Fatal(err)
	}
	if err = g.Buy(ctx, "buy2", "101", "title-rookie"); err == nil {
		t.Fatal("duplicate purchase")
	}
	if err = g.Equip(ctx, "equip", "101", "title-rookie"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = g.Work(ctx, "work", "101"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = g.Work(ctx, "work2", "101"); err == nil {
		t.Fatal("work cooldown bypass")
	}
	if reward, e := g.Claim(ctx, "claim", "101", "daily"); e != nil || reward != 200 {
		t.Fatal(reward, e)
	}
	if _, e := g.Claim(ctx, "claim2", "101", "daily"); e == nil {
		t.Fatal("repeat claim")
	}
	if err = g.Store.Transact(ctx, "seed", func(tx *store.Tx) error {
		p, e := tx.User("101")
		if e != nil {
			return e
		}
		p.Owned = []string{"Gold Ship"}
		return tx.SaveUser("101", p)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = g.Favorite(ctx, "favorite", "101", "gold ship", false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = g.Favorite(ctx, "wish", "101", "Special Week", true, domain.FallbackPool()); err != nil {
		t.Fatal(err)
	}
	if points, e := g.Train(ctx, "train", "101", "Gold Ship"); e != nil || points < 1 || points > 10 {
		t.Fatal(points, e)
	}
	if _, err = g.Train(ctx, "train2", "101", "Gold Ship"); err == nil {
		t.Fatal("repeat training")
	}
	if err = g.Bookmark(ctx, "bookmark", "101", domain.Bookmark{Title: "News", URL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}
	if err = g.Bookmark(ctx, "bookmark2", "101", domain.Bookmark{Title: "News", URL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}
	p, _ = g.Store.User(ctx, "101")
	if len(p.Bookmarks) != 1 {
		t.Fatal(p.Bookmarks)
	}
	if err = g.RemoveBookmark(ctx, "remove", "101", 1); err != nil {
		t.Fatal(err)
	}
}
func TestGachaGuaranteeAndValidation(t *testing.T) {
	g := service(t)
	pulls, p, err := g.Roll(context.Background(), "roll", "101", 10, domain.Pool3)
	if err != nil || len(pulls) != 10 || pulls[9].Stars < 2 || p.Carats != 13500 {
		t.Fatal(pulls, p, err)
	}
	if _, _, err = g.Roll(context.Background(), "invalid", "101", -10, domain.Pool3); err == nil {
		t.Fatal("negative rolls accepted")
	}
}
func BenchmarkSQLiteUpdate10000(b *testing.B) {
	s, err := store.Open(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err = s.Transact(ctx, "", func(tx *store.Tx) error {
		for i := 0; i < 10000; i++ {
			p := domain.NewProfile()
			p.Owned = []string{"Gold Ship", "Haru Urara", "Oguri Cap", "Special Week"}
			if err := tx.SaveUser(fmt.Sprint(i), p); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err = s.Transact(ctx, "", func(tx *store.Tx) error {
			p, e := tx.User("0")
			if e != nil {
				return e
			}
			p.Carats++
			return tx.SaveUser("0", p)
		}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestWorkAndClaimDoNotLeakRewardOnError(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, domain.VN)
	g.Now = func() time.Time { return now }

	p, reward, err := g.Work(ctx, "work-1", "u1")
	if err != nil || reward < 400 || reward > 800 || p.Carats != 15000+reward {
		t.Fatal(p.Carats, reward, err)
	}
	// duplicate key must not report a reward
	p2, reward2, err := g.Work(ctx, "work-1", "u1")
	if !errors.Is(err, domain.ErrDuplicate) || reward2 != 0 {
		t.Fatal(p2.Carats, reward2, err)
	}
	// cooldown must not report a reward
	_, reward3, err := g.Work(ctx, "work-2", "u1")
	if err == nil || reward3 != 0 {
		t.Fatal(reward3, err)
	}

	// claim setup: give daily progress
	if err := g.Store.Transact(ctx, "", func(tx *store.Tx) error {
		p, e := tx.User("u2")
		if e != nil {
			return e
		}
		p.Progress(now, "daily", 1)
		return tx.SaveUser("u2", p)
	}); err != nil {
		t.Fatal(err)
	}
	got, err := g.Claim(ctx, "claim-1", "u2", "daily")
	if err != nil || got != 200 {
		t.Fatal(got, err)
	}
	// duplicate key must not report a reward
	got2, err := g.Claim(ctx, "claim-1", "u2", "daily")
	if !errors.Is(err, domain.ErrDuplicate) || got2 != 0 {
		t.Fatal(got2, err)
	}
	// already claimed (different key) must not report a reward
	got3, err := g.Claim(ctx, "claim-2", "u2", "daily")
	if err == nil || got3 != 0 {
		t.Fatal(got3, err)
	}
}
