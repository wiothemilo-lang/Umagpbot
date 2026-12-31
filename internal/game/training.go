package game

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

type TrainingResult struct {
	Name, Focus string
	Points      int
	Profile     domain.Profile
}

// Train keeps the original daily action. An unspecified focus builds the
// lowest attribute; ties follow the order shown in the Discord command.
func (g *Service) Train(ctx context.Context, key, id, name string) (int, error) {
	result, err := g.TrainStat(ctx, key, id, name, "")
	return result.Points, err
}

func (g *Service) TrainStat(ctx context.Context, key, id, name, focus string) (TrainingResult, error) {
	return g.TrainOnDay(ctx, key, id, name, focus, "")
}

// TrainOnDay checks the day shown by a confirmation button inside the same
// transaction as the charge, even if it had to wait for another writer.
func (g *Service) TrainOnDay(ctx context.Context, key, id, name, focus, expectedDay string) (TrainingResult, error) {
	var result TrainingResult
	if focus != "" && !slices.Contains(domain.TrainingFocus[:], focus) {
		return result, errors.New("chọn một chỉ số trong /uma-train: " + strings.Join(domain.TrainingFocus[:], ", "))
	}
	err := g.Store.Transact(ctx, key, func(t *store.Tx) error {
		p, err := t.User(id)
		if err != nil {
			return err
		}
		n, ok := domain.FindName(p.Owned, name)
		if !ok {
			return errors.New("bạn chưa sở hữu nhân vật này; xem /uma-collection-list")
		}
		today := domain.Date(g.Now())
		if expectedDay != "" && today != expectedDay {
			return errors.New("đã sang ngày mới; mở lại /uma-collection-list để chọn buổi tập")
		}
		if p.LastTrain == today {
			return errors.New("bạn đã huấn luyện hôm nay. Lượt mới lúc 00:00 giờ Việt Nam")
		}
		stats := p.Attributes[n]
		if stats == nil {
			stats = domain.TrainingStats{}
			p.Attributes[n] = stats
		}
		if stats.Total() != p.Training[n] {
			return errors.New("tổng điểm chưa khớp, hãy báo quản trị viên. Chưa trừ Carats")
		}
		if focus == "" {
			focus = stats.Weakest()
		}
		if err = t.Change(id, &p, -domain.TrainingCost, "Huấn luyện "+n+" • "+focus); err != nil {
			return err
		}
		points := 1 + rand.IntN(10)
		stats[focus] += points
		p.LastTrain = today
		p.Training[n] += points
		result = TrainingResult{Name: n, Focus: focus, Points: points, Profile: p}
		return t.SaveUser(id, p)
	})
	if err != nil {
		return TrainingResult{}, err
	}
	return result, nil
}

// Upgrade requires the level shown in the preview. Two clicks on the same
// preview cannot spend shards for a second level, even with distinct IDs.
func (g *Service) Upgrade(ctx context.Context, key, id, name string, expected int) (domain.Profile, error) {
	var result domain.Profile
	err := g.Store.Transact(ctx, key, func(t *store.Tx) error {
		p, err := t.User(id)
		if err != nil {
			return err
		}
		n, ok := domain.FindName(p.Owned, name)
		if !ok {
			return errors.New("bạn chưa sở hữu nhân vật này; xem /uma-collection-list")
		}
		current := p.Stars(n)
		if expected != current {
			return errors.New("số sao đã thay đổi, mở lại /uma-upgrade để xem mức mới")
		}
		cost := domain.UpgradeCost(current)
		if cost == 0 {
			return errors.New("nhân vật đã đạt tối đa 5★")
		}
		if p.Shards[n] < cost {
			return fmt.Errorf("cần thêm %d mảnh của nhân vật này để nâng lên %d★", cost-p.Shards[n], current+1)
		}
		p.Shards[n] -= cost
		p.StarLevels[n] = current + 1
		result = p
		return t.SaveUser(id, p)
	})
	if err != nil {
		return domain.Profile{}, err
	}
	return result, nil
}
