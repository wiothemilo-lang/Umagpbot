package bot

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func TestRaceFinishSkipsPersistentPayoutError(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()

	// Simulate a winner whose balance is already at cap so crediting payout overflows.
	err := b.Store.Transact(ctx, "", func(tx *store.Tx) error {
		p, e := tx.User("capped")
		if e != nil {
			return e
		}
		p.Carats = domain.MaxBalance
		return tx.SaveUser("capped", p)
	})
	if err != nil {
		t.Fatal(err)
	}

	race := Race{Runners: []string{"A", "B"}, Bet: 500, Bets: map[string]int{"capped": 0, "ok": 0, "loser": 1}, Winner: 0}
	s := domain.Session{ID: "race-cap", Kind: "race", Owner: "owner", Guild: "guild", Channel: "channel", Message: "message", State: "active", Expires: time.Now().Unix() - 1, Payload: store.Encode(race)}
	if err := b.Store.SaveSession(ctx, s); err != nil {
		t.Fatal(err)
	}

	got, err := b.finishSession(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "closed" {
		t.Fatalf("state=%s want closed", got.State)
	}

	capped, err := b.Store.User(ctx, "capped")
	if err != nil {
		t.Fatal(err)
	}
	if capped.Carats != domain.MaxBalance {
		t.Fatalf("capped balance=%d want %d", capped.Carats, domain.MaxBalance)
	}

	okUser, err := b.Store.User(ctx, "ok")
	if err != nil {
		t.Fatal(err)
	}
	if okUser.Carats != 16500 {
		t.Fatalf("ok balance=%d want 16500", okUser.Carats)
	}

	_, err = b.finishSession(ctx, s.ID)
	if !errors.Is(err, domain.ErrDuplicate) {
		t.Fatalf("second finish err=%v want duplicate", err)
	}
}

func TestRaceFinishCancelsCorruptPayload(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	s := domain.Session{ID: "race-bad", Kind: "race", Owner: "owner", Guild: "guild", Channel: "channel", Message: "message", State: "active", Expires: time.Now().Unix() - 1, Payload: []byte("{")}
	if err := b.Store.SaveSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	got, err := b.finishSession(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "cancelled" {
		t.Fatalf("state=%s want cancelled", got.State)
	}
	_, err = b.finishSession(ctx, s.ID)
	if !errors.Is(err, domain.ErrDuplicate) {
		t.Fatalf("second finish err=%v want duplicate", err)
	}
}
