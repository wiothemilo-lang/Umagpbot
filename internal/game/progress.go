package game

import (
	"context"
	"errors"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

// ClaimAll commits every eligible reward together, including its ledger entry.
func (g *Service) ClaimAll(ctx context.Context, key, id string) (reward int64, count int, err error) {
	err = g.Store.Transact(ctx, key, func(t *store.Tx) error {
		p, e := t.User(id)
		if e != nil {
			return e
		}
		p.Progress(g.Now(), "", 0)
		for _, q := range domain.Quests {
			if p.Claimed[q.ID] || p.Quest[q.Counter] < q.Goal {
				continue
			}
			if e = t.Change(id, &p, q.Reward, "Nhiệm vụ "+q.ID); e != nil {
				return e
			}
			p.Claimed[q.ID] = true
			reward += q.Reward
			count++
		}
		if count == 0 {
			return errors.New("chưa có thưởng để nhận; xem /uma-quests")
		}
		return t.SaveUser(id, p)
	})
	if err != nil {
		reward, count = 0, 0
	}
	return
}

func (g *Service) SetGoal(ctx context.Context, key, id string, amount int64) error {
	if amount < 0 || amount > domain.MaxBalance {
		return errors.New("mục tiêu từ 0 đến 9.000.000.000.000 Carats; 0 để bỏ")
	}
	return g.Store.Transact(ctx, key, func(t *store.Tx) error {
		p, err := t.User(id)
		if err != nil {
			return err
		}
		p.SavingsGoal = amount
		return t.SaveUser(id, p)
	})
}
