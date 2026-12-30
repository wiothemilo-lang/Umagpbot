package game

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func TestClaimAllConcurrentAndRollover(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 23, 59, 0, 0, domain.VN)
	g.Now = func() time.Time { return now }
	if err := g.Store.Transact(ctx, "", func(tx *store.Tx) error {
		p := domain.NewProfile()
		for _, q := range domain.Quests {
			p.Progress(now, q.Counter, q.Goal)
		}
		return tx.SaveUser("alice", p)
	}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var successes, total atomic.Int64
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			reward, count, err := g.ClaimAll(ctx, fmt.Sprint("claim", i), "alice")
			if err == nil {
				if count != 4 {
					t.Errorf("count = %d", count)
				}
				successes.Add(1)
				total.Add(reward)
			}
		}(i)
	}
	wg.Wait()
	if successes.Load() != 1 || total.Load() != 850 {
		t.Fatal(successes.Load(), total.Load())
	}
	p, _ := g.Store.User(ctx, "alice")
	entries, _ := g.Store.Ledger(ctx, "alice")
	if p.Carats != 15850 || len(entries) != 4 {
		t.Fatal(p.Carats, len(entries))
	}
	now = now.Add(2 * time.Minute)
	if _, _, err := g.ClaimAll(ctx, "tomorrow", "alice"); err == nil {
		t.Fatal("claimed yesterday's progress")
	}
}

func TestClaimAllRollsBackOverflow(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	_ = g.Store.Transact(ctx, "", func(tx *store.Tx) error {
		p := domain.NewProfile()
		p.Carats = domain.MaxBalance - 250
		p.Progress(g.Now(), "daily", 1)
		p.Progress(g.Now(), "scout", 10)
		return tx.SaveUser("alice", p)
	})
	reward, count, err := g.ClaimAll(ctx, "overflow", "alice")
	if err == nil || reward != 0 || count != 0 {
		t.Fatal(reward, count, err)
	}
	p, _ := g.Store.User(ctx, "alice")
	ledger, _ := g.Store.Ledger(ctx, "alice")
	if len(ledger) != 0 || p.Claimed["daily"] || p.Carats != domain.MaxBalance-250 {
		t.Fatal("partial commit")
	}
}

func TestGoalPersistsWithoutSpending(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	for i, value := range []int64{30000, 0, domain.MaxBalance} {
		if err := g.SetGoal(ctx, fmt.Sprint(i), "alice", value); err != nil {
			t.Fatal(err)
		}
		p, _ := g.Store.User(ctx, "alice")
		if p.SavingsGoal != value || p.Carats != 15000 {
			t.Fatal(p)
		}
	}
	for _, value := range []int64{-1, domain.MaxBalance + 1} {
		if err := g.SetGoal(ctx, "bad", "alice", value); err == nil {
			t.Fatal("accepted invalid goal")
		}
	}
}
