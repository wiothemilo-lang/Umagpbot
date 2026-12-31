package game

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func seedLeague(t *testing.T, g *Service) {
	t.Helper()
	ctx := context.Background()
	for _, id := range []string{"a", "b"} {
		p := domain.NewProfile()
		p.Owned = []string{"Haru Urara", "Gold Ship", "Special Week", "Vodka"}
		p.Shards["Haru Urara"] = 5
		p.Pity = 30
		p.Carats = 12345
		if id == "a" {
			for _, name := range p.Owned {
				p.Training[name] = 500
			}
		}
		if err := g.Store.Transact(ctx, "", func(tx *store.Tx) error { return tx.SaveUser(id, p) }); err != nil {
			t.Fatal(err)
		}
		if _, err := g.SaveTeam(ctx, "team"+id, id, [3]string{"haru urara", "Gold Ship", "Special Week"}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTeamsOwnedDistinctAndDynamic(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	seedLeague(t, g)
	initial, err := g.Team(ctx, "b")
	if err != nil || initial[0].Name != "Haru Urara" || initial[0].Power != 2 {
		t.Fatal(initial, err)
	}
	for _, invalid := range [][3]string{{"Haru Urara", "Gold Ship", ""}, {"Haru Urara", "haru urara", "Gold Ship"}, {"Unknown", "Gold Ship", "Haru Urara"}} {
		if _, err := g.SaveTeam(ctx, "change", "b", invalid); err == nil {
			t.Fatal(invalid)
		}
	}
	if again, err := g.Team(ctx, "b"); err != nil || initial != again {
		t.Fatal(again, err)
	}
	if _, err := g.Upgrade(ctx, "upgrade", "b", "Haru Urara", 1); err != nil {
		t.Fatal(err)
	}
	if now, err := g.Team(ctx, "b"); err != nil || now[0].Power != 4 || now[0].Stars != 2 {
		t.Fatal(now, err)
	}
	names := [3]string{"Vodka", "Gold Ship", "Special Week"}
	if now, err := g.SaveTeam(ctx, "change", "b", names); err != nil || now[0].Name != "Vodka" {
		t.Fatal(now, err)
	}
	if _, err := g.SaveTeam(ctx, "change", "b", names); !errors.Is(err, domain.ErrDuplicate) {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"a", "a"}, {"a", "new"}} {
		if _, err := g.Challenge(ctx, "guild", pair[0], pair[1]); err == nil {
			t.Fatal(pair)
		}
	}
	if n, err := g.Store.Count(ctx); err != nil || n != 2 {
		t.Fatal("created unexpected profile", n, err)
	}
	p := domain.NewProfile()
	p.Attributes["Haru Urara"] = domain.TrainingStats{"Speed": 10, "Power": 2}
	if a, b := StageRunner(p, "Haru Urara", 0), StageRunner(p, "Haru Urara", 2); a.Power != 19 || b.Power != 8 {
		t.Fatal(a, b)
	}
	if team, err := g.Team(ctx, "a"); err != nil || team[0].Power != 82 {
		t.Fatal(team, err)
	}
}

func invite(t *testing.T, g *Service, id, a, b string) domain.Session {
	t.Helper()
	ctx := context.Background()
	d, err := g.Challenge(ctx, "guild", a, b)
	if err != nil {
		t.Fatal(err)
	}
	s := domain.Session{ID: id, Owner: a, Kind: "pvp", Guild: "guild", State: "active", Expires: g.Now().Add(2 * time.Minute).Unix(), Payload: store.Encode(d)}
	if err = g.Store.SaveSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	return s
}

func decide(g *Service, id, key, user string, action int) error {
	return g.Store.Transact(context.Background(), key, func(tx *store.Tx) error {
		s, err := tx.Session(id)
		if err != nil {
			return err
		}
		if _, err = g.RespondDuel(tx, &s, user, action); err != nil {
			return err
		}
		return tx.SaveSession(s)
	})
}

func TestLeagueParallelDecisionsAndWeeklyBoundary(t *testing.T) {
	g := service(t)
	now := time.Date(2027, 1, 3, 16, 59, 59, 0, time.UTC)
	g.Now = func() time.Time { return now }
	ctx := context.Background()
	seedLeague(t, g)
	p, _ := g.Store.User(ctx, "a")
	invite(t, g, "one", "a", "b")
	invite(t, g, "two", "b", "a")
	var wg sync.WaitGroup
	var accepted atomic.Int64
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, user := "one", "b"
			if i%2 == 1 {
				id, user = "two", "a"
			}
			if decide(g, id, fmt.Sprintf("decision-%d", i), user, AcceptDuel) == nil {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 2 {
		t.Fatal("expected one completion and one closed reverse invitation", accepted.Load())
	}
	states := map[string]int{}
	for _, id := range []string{"one", "two"} {
		s, err := g.Store.Session(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		states[s.State]++
	}
	if states["completed"] != 1 || states["played"] != 1 {
		t.Fatal(states)
	}
	if _, err := g.Challenge(ctx, "guild", "b", "a"); err == nil {
		t.Fatal("same pair played twice in a day")
	}
	if _, err := g.Challenge(ctx, "other", "b", "a"); err != nil {
		t.Fatal(err)
	}
	l, err := g.League(ctx, "guild", "a", false)
	if err != nil || domain.Date(l.Start) != "2026-12-28" || len(l.Top) != 2 || l.Personal.Points != 3 || l.Personal.Won != 1 || l.Personal.Difference != 3 || len(l.Recent) != 1 || l.Recent[0].Won != 3 {
		t.Fatal(l, err)
	}
	if other, err := g.League(ctx, "other", "a", false); err != nil || len(other.Top) != 0 {
		t.Fatal(other, err)
	}
	now = now.Add(time.Second)
	if next, err := g.League(ctx, "guild", "b", false); err != nil || len(next.Top) != 0 || domain.Date(next.Start) != "2027-01-04" {
		t.Fatal(next, err)
	}
	if prev, err := g.League(ctx, "guild", "b", true); err != nil || prev.Personal.Lost != 1 || prev.Personal.Points != 0 || prev.Recent[0].Lost != 3 {
		t.Fatal(prev, err)
	}
	invite(t, g, "three", "b", "a")
	if err = decide(g, "three", "again", "a", AcceptDuel); err != nil {
		t.Fatal(err)
	}
	if after, err := g.Store.User(ctx, "a"); err != nil || !reflect.DeepEqual(after, p) {
		t.Fatal("changed wallet or collection", err)
	}
	if history, err := g.Store.Ledger(ctx, "b"); err != nil || len(history) != 0 {
		t.Fatal(history, err)
	}
	path := filepath.Join(t.TempDir(), "snapshot.db")
	if err = g.Store.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	restored, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	restart := New(restored)
	restart.Now = g.Now
	if again, err := restart.League(ctx, "guild", "a", true); err != nil || !reflect.DeepEqual(l, again) {
		t.Fatal(again, err)
	}
	if team, err := restart.Team(ctx, "a"); err != nil || team[0].Name != "Haru Urara" {
		t.Fatal(team, err)
	}
}

func TestLeagueAuthorizationRollbackAndStaleInvite(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	now := time.Date(2027, 1, 3, 17, 0, 0, 0, time.UTC)
	g.Now = func() time.Time { return now }
	seedLeague(t, g)
	invite(t, g, "one", "a", "b")
	for _, tc := range []struct {
		user   string
		action int
	}{{"a", AcceptDuel}, {"c", AcceptDuel}, {"b", CancelDuel}, {"a", DeclineDuel}, {"b", -1}} {
		if err := decide(g, "one", "action", tc.user, tc.action); err == nil {
			t.Error(tc)
		}
	}
	if err := decide(g, "one", "action", "b", DeclineDuel); err != nil {
		t.Fatal(err)
	}
	if err := decide(g, "one", "action", "b", AcceptDuel); !errors.Is(err, domain.ErrDuplicate) {
		t.Fatal(err)
	}
	invite(t, g, "two", "a", "b")
	if err := decide(g, "two", "abort", "a", CancelDuel); err != nil {
		t.Fatal(err)
	}
	invite(t, g, "three", "a", "b")
	now = now.Add(2 * time.Minute)
	if err := decide(g, "three", "expired", "b", AcceptDuel); err == nil {
		t.Fatal("expired invitation accepted")
	}
	invite(t, g, "four", "a", "b")
	if _, err := g.Upgrade(ctx, "upgrade", "b", "Haru Urara", 1); err != nil {
		t.Fatal(err)
	}
	if err := decide(g, "four", "changed", "b", AcceptDuel); err != nil {
		t.Fatal(err)
	}
	if s, err := g.Store.Session(ctx, "four"); err != nil || s.State != "changed" {
		t.Fatal(s.State, err)
	}
	invite(t, g, "five", "a", "b")
	rollback := errors.New("simulate failed session write")
	err := g.Store.Transact(ctx, "rollback", func(tx *store.Tx) error {
		s, err := tx.Session("five")
		if err != nil {
			return err
		}
		if _, err = g.RespondDuel(tx, &s, "b", AcceptDuel); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if l, err := g.League(ctx, "guild", "a", false); err != nil || len(l.Top) != 0 {
		t.Fatal(l, err)
	}
	if err = decide(g, "five", "rollback", "b", AcceptDuel); err != nil {
		t.Fatal(err)
	}
}

func TestLeagueTiesTopTenAndRecentLimit(t *testing.T) {
	g := service(t)
	ctx := context.Background()
	week := domain.Date(weekStart(g.Now()))
	for i := range 13 {
		id := fmt.Sprintf("u%02d", i)
		if _, err := g.Store.DB.Exec(`INSERT INTO league_matches VALUES(?,?,?,?,?,?,?,?,?)`, id, "guild", week, week, id, "z", 1, 1, 100+i); err != nil {
			t.Fatal(err)
		}
	}
	l, err := g.League(ctx, "guild", "u12", false)
	if err != nil || len(l.Top) != 10 || l.Top[0].User != "z" || l.Top[9].Rank != 2 || l.Personal.Rank != 2 || l.Personal.Points != 1 || l.Personal.Drawn != 1 {
		t.Fatal(l, err)
	}
	if leader, err := g.League(ctx, "guild", "z", false); err != nil || len(leader.Recent) != 5 || leader.Recent[0].Opponent != "u12" || leader.Personal.Points != 13 {
		t.Fatal(leader, err)
	}
}
