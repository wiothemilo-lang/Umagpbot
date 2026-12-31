package game

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func save(t *testing.T, g *Service, p domain.Profile) {
	t.Helper()
	if err := g.Store.Transact(context.Background(), "", func(tx *store.Tx) error { return tx.SaveUser("player", p) }); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, g *Service) domain.Profile {
	t.Helper()
	p, err := g.Store.User(context.Background(), "player")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPityAcrossSinglesAndBundles(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	random := func() float64 { return .9 }
	first := func(int) int { return 0 }
	for i := range 5 {
		pulls, p, err := g.roll(ctx, fmt.Sprintf("ten-%d", i), "player", 10, domain.Pool3, random, first)
		if err != nil || p.Pity != (i+1)*10 || p.SSRCount != 0 || pulls[9].Stars != 2 || pulls[0].New != (i == 0) || pulls[1].Shards != 1 || pulls[9].New != (i == 0) {
			t.Fatal(i, p, pulls, err)
		}
	}
	for i := range 9 {
		pulls, p, err := g.roll(ctx, fmt.Sprintf("single-%d", i), "player", 1, domain.Pool3, random, first)
		if err != nil || p.Pity != 51+i || pulls[0].Stars != 1 || pulls[0].Guaranteed {
			t.Fatal(i, p, pulls, err)
		}
	}
	pulls, p, err := g.roll(ctx, "guarantee", "player", 10, domain.Pool3, random, first)
	if err != nil || p.Pity != 9 || p.Pulls != 69 || p.Carats != 4650 || p.SSRCount != 1 || p.Quest["scout"] != 69 || !pulls[0].Guaranteed || pulls[0].Stars != 3 || !pulls[0].New || pulls[0].Shards != 0 || pulls[9].Stars != 2 || pulls[9].Shards != 3 || len(p.Owned) != 3 {
		t.Fatal(pulls, p, err)
	}
	if p.Shards[domain.Pool1[0]] != 61 || p.Shards[domain.Pool2[0]] != 15 {
		t.Fatal(p.Shards)
	}
	if got, _, err := g.Roll(ctx, "guarantee", "player", 10, domain.Pool3); !errors.Is(err, domain.ErrDuplicate) || got != nil || !reflect.DeepEqual(load(t, g), p) {
		t.Fatal("duplicate spent twice", err)
	}
	pulls, p, err = g.roll(ctx, "early", "player", 1, domain.Pool3, func() float64 { return .02 }, first)
	if err != nil || p.Pity != 0 || pulls[0].Guaranteed || pulls[0].New || pulls[0].Shards != 10 || p.SSRCount != 2 || p.Shards[domain.Pool3[0]] != 10 {
		t.Fatal(p, pulls, err)
	}
	history, err := g.Store.PullHistory(ctx, "player")
	var last, prev []domain.Pull
	if err != nil || len(history) != 10 || json.Unmarshal(history[0], &last) != nil || json.Unmarshal(history[1], &prev) != nil || !reflect.DeepEqual(last, pulls) || !prev[0].Guaranteed || prev[9].Shards != 3 {
		t.Fatal(history, err)
	}
}

func TestPityTenthAndEarlyReset(t *testing.T) {
	for _, at := range []int{0, 2, 6, 9} {
		g := service(t)
		p := domain.NewProfile()
		p.Pity = domain.PityLimit - 1 - at
		save(t, g, p)
		pulls, p, err := g.roll(context.Background(), "roll", "player", 10, domain.Pool3, func() float64 { return .9 }, func(int) int { return 0 })
		if err != nil || p.Pity != 9-at || p.SSRCount != 1 || !pulls[at].Guaranteed || pulls[at].Stars != 3 || pulls[9].Stars < 2 {
			t.Fatal(at, p, pulls, err)
		}
	}
	g := service(t)
	p := domain.NewProfile()
	p.Pity = 58
	save(t, g, p)
	i := 0
	pulls, p, err := g.roll(context.Background(), "roll", "player", 10, domain.Pool3, func() float64 {
		i++
		if i == 1 {
			return 0
		}
		return .8
	}, func(int) int { return 0 })
	if err != nil || p.Pity != 9 || p.SSRCount != 1 || pulls[0].Guaranteed || pulls[1].Stars != 1 {
		t.Fatal(p, pulls, err)
	}
}

func TestRollRollbackWhenSaveFails(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	p := domain.NewProfile()
	p.Owned = []string{domain.Pool3[0]}
	p.Pity = 59
	save(t, g, p)
	if _, err := g.Store.DB.Exec(`CREATE TRIGGER stop_save BEFORE UPDATE ON users BEGIN SELECT RAISE(ABORT,'save failed'); END`); err != nil {
		t.Fatal(err)
	}
	if pulls, _, err := g.Roll(ctx, "id", "player", 10, domain.Pool3[:1]); err == nil || len(pulls) > 0 {
		t.Fatal(pulls, err)
	}
	if got := load(t, g); !reflect.DeepEqual(got, p) {
		t.Fatal("partial update", got)
	}
	for _, table := range []string{"ledger", "pulls", "operations"} {
		var n int
		if err := g.Store.DB.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Fatal(table, n, err)
		}
	}
	if _, err := g.Store.DB.Exec("DROP TRIGGER stop_save"); err != nil {
		t.Fatal(err)
	}
	if pulls, _, err := g.Roll(ctx, "id", "player", 1, domain.Pool3[:1]); err != nil || pulls[0].Shards != 10 || !pulls[0].Guaranteed {
		t.Fatal(pulls, err)
	}
	p = load(t, g)
	p.Carats = 149
	save(t, g, p)
	if _, _, err := g.Roll(ctx, "funds", "player", 1, domain.Pool3); !errors.Is(err, domain.ErrFunds) || !reflect.DeepEqual(load(t, g), p) {
		t.Fatal(err)
	}
}

func TestUpgradeSpendsOnlyThisCharactersShards(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	p := domain.NewProfile()
	a, b := domain.Pool1[0], domain.Pool2[0]
	p.Owned = []string{a, b}
	p.Shards[a], p.Shards[b] = 110, 14
	p.Training[a] = 13
	p.Pity = 45
	save(t, g, p)
	if _, err := g.Upgrade(ctx, "wrong", "player", "not owned", 1); err == nil {
		t.Fatal("unowned upgrade")
	}
	if _, err := g.Upgrade(ctx, "too-few", "player", b, 2); err == nil {
		t.Fatal("insufficient shards")
	}
	var wg sync.WaitGroup
	var upgraded atomic.Int64
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.Upgrade(ctx, fmt.Sprint(i), "player", a, 1); err == nil {
				upgraded.Add(1)
			}
		}()
	}
	wg.Wait()
	p = load(t, g)
	if upgraded.Load() != 1 || p.Stars(a) != 2 || p.Shards[a] != 105 || p.Shards[b] != 14 {
		t.Fatal(upgraded.Load(), p)
	}
	for level := 2; level < 5; level++ {
		key := fmt.Sprintf("up-%d", level)
		var err error
		p, err = g.Upgrade(ctx, key, "player", "  "+a+"  ", level)
		if err != nil || p.Stars(a) != level+1 {
			t.Fatal(level, p, err)
		}
		if _, err = g.Upgrade(ctx, key, "player", a, level+1); !errors.Is(err, domain.ErrDuplicate) {
			t.Fatal(err)
		}
	}
	if _, err := g.Upgrade(ctx, "max", "player", a, 5); err == nil {
		t.Fatal("level > 5 allowed")
	}
	if p.Carats != 15000 || p.Pity != 45 || p.SSRCount != 0 || p.Pulls != 0 || p.TrainingPoints() != 13 || p.Shards[a] != 0 || p.Stars(b) != 2 {
		t.Fatal(p)
	}
	pulls, p, err := g.roll(ctx, "after", "player", 1, domain.Pool3, func() float64 { return .9 }, func(int) int { return 0 })
	if err != nil || p.Stars(a) != 5 || pulls[0].Shards != 1 || pulls[0].Stars != 1 || p.Shards[a] != 1 || p.SSRCount != 0 {
		t.Fatal(pulls, p, err)
	}
}

func TestFocusedTrainingDailyConcurrencyAndRank(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 16, 59, 0, 0, time.UTC)
	g.Now = func() time.Time { return now }
	p := domain.NewProfile()
	p.Owned = []string{"Runner", "Other"}
	p.Training["Runner"] = 23
	save(t, g, p)
	if _, err := g.TrainStat(ctx, "test", "player", "missing", "Speed"); err == nil {
		t.Fatal("unknown runner")
	}
	if _, err := g.TrainStat(ctx, "test", "player", "Runner", "invalid"); err == nil {
		t.Fatal("invalid stat")
	}
	first, err := g.TrainStat(ctx, "test", "player", "runner", "")
	if err != nil || first.Focus != "Guts" || first.Points < 1 || first.Points > 10 || first.Profile.Attributes["Runner"]["Guts"] != 4+first.Points {
		t.Fatal(first, err)
	}
	if _, err := g.TrainStat(ctx, "test", "player", "Other", "Speed"); !errors.Is(err, domain.ErrDuplicate) {
		t.Fatal(err)
	}
	if _, err := g.TrainStat(ctx, "second", "player", "Other", "Power"); err == nil {
		t.Fatal("shared daily limit bypassed")
	}
	now = now.Add(time.Minute)
	if got, err := g.TrainOnDay(ctx, "previous-day", "player", "Other", "Speed", "2026-12-31"); err == nil || got.Points != 0 || !reflect.DeepEqual(load(t, g), first.Profile) {
		t.Fatal("charged a stale training confirmation", got, err)
	}
	var wg sync.WaitGroup
	var ok atomic.Int64
	for i := range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.TrainStat(ctx, fmt.Sprint(i), "player", "Other", domain.TrainingFocus[i%5]); err == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	p = load(t, g)
	if ok.Load() != 1 || p.LastTrain != "2027-01-01" || p.Carats != 14800 || p.Training["Other"] < 1 || p.Training["Other"] != p.Attributes["Other"].Total() {
		t.Fatal(ok.Load(), p)
	}
	for i, key := range domain.TrainingFocus {
		now = now.AddDate(0, 0, 1)
		result, err := g.TrainStat(ctx, fmt.Sprint("day", i), "player", "Runner", key)
		if err != nil || result.Focus != key || result.Profile.Attributes["Runner"][key] != p.Attributes["Runner"][key]+result.Points {
			t.Fatal(result, err)
		}
		p = result.Profile
	}
	rank, err := g.Store.Ranking(ctx, "training_points")
	if err != nil || len(rank) != 1 || rank[0].Value != int64(p.TrainingPoints()) || p.TrainingPoints() != p.Attributes["Runner"].Total()+p.Attributes["Other"].Total() {
		t.Fatal(p, rank, err)
	}
	ledger, err := g.Store.Ledger(ctx, "player")
	if err != nil || len(ledger) != 7 || ledger[0].Delta != -100 || p.Carats != 14300 {
		t.Fatal(ledger, err)
	}
	p.Carats = 99
	save(t, g, p)
	now = now.AddDate(0, 0, 1)
	if got, err := g.TrainStat(ctx, "last", "player", "Other", "Power"); !errors.Is(err, domain.ErrFunds) || got.Points != 0 || !reflect.DeepEqual(load(t, g), p) {
		t.Fatal(got, err)
	}
}
