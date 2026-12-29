package game

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

type Service struct {
	Store *store.Store
	Now   func() time.Time
}

func New(s *store.Store) *Service { return &Service{s, time.Now} }
func (g *Service) Daily(ctx context.Context, key, id string) (p domain.Profile, err error) {
	now := g.Now()
	err = g.Store.Transact(ctx, key, func(t *store.Tx) error {
		var e error
		p, e = t.User(id)
		if e != nil {
			return e
		}
		if p.LastDaily == domain.Date(now) {
			return errors.New("bạn đã điểm danh hôm nay")
		}
		if p.LastDaily == domain.Date(now.AddDate(0, 0, -1)) {
			p.Streak++
		} else {
			p.Streak = 1
		}
		p.BestStreak = max(p.BestStreak, p.Streak)
		p.LastDaily = domain.Date(now)
		p.Progress(now, "daily", 1)
		if e = t.Change(id, &p, 3000, "Điểm danh"); e != nil {
			return e
		}
		return t.SaveUser(id, p)
	})
	return
}
func Star(roll float64, lastOfTen bool) int {
	if roll < .03 {
		return 3
	}
	if lastOfTen || roll < .21 {
		return 2
	}
	return 1
}
func (g *Service) Roll(ctx context.Context, key, id string, n int, pool3 []string) (pulls []domain.Pull, p domain.Profile, err error) {
	if n != 1 && n != 10 {
		return nil, p, errors.New("số lượt phải là 1 hoặc 10")
	}
	if len(pool3) == 0 {
		return nil, p, errors.New("bể 3★ rỗng")
	}
	err = g.Store.Transact(ctx, key, func(t *store.Tx) error {
		var e error
		p, e = t.User(id)
		if e != nil {
			return e
		}
		if e = t.Change(id, &p, -int64(n)*150, "Scout"); e != nil {
			return e
		}
		for i := 0; i < n; i++ {
			stars := Star(rand.Float64(), n == 10 && i == 9)
			pool := domain.Pool1
			if stars == 2 {
				pool = domain.Pool2
			}
			if stars == 3 {
				pool = pool3
				p.SSRCount++
			}
			name := pool[rand.IntN(len(pool))]
			fresh := !slices.Contains(p.Owned, name)
			if fresh {
				p.Owned = append(p.Owned, name)
			}
			pulls = append(pulls, domain.Pull{Name: name, Stars: stars, New: fresh})
		}
		slices.Sort(p.Owned)
		p.Pulls += n
		p.Progress(g.Now(), "scout", n)
		if _, e = t.Exec("INSERT INTO pulls(user_id,payload,at) VALUES(?,?,?)", id, string(store.Encode(pulls)), g.Now().Unix()); e != nil {
			return e
		}
		return t.SaveUser(id, p)
	})
	return
}
func (g *Service) Transfer(ctx context.Context, key, from, to string, amount int64) error {
	if from == to {
		return errors.New("không thể tự tặng cho mình")
	}
	if amount <= 0 || amount > 1_000_000 {
		return errors.New("số lượng phải trong 1..1.000.000")
	}
	return g.Store.Transact(ctx, key, func(t *store.Tx) error {
		a, err := t.User(from)
		if err != nil {
			return err
		}
		b, err := t.User(to)
		if err != nil {
			return err
		}
		if err = t.Change(from, &a, -amount, "Tặng cho "+to); err != nil {
			return err
		}
		if err = t.Change(to, &b, amount, "Nhận từ "+from); err != nil {
			return err
		}
		if err = t.SaveUser(from, a); err != nil {
			return err
		}
		return t.SaveUser(to, b)
	})
}
func (g *Service) Work(ctx context.Context, key, id string) (p domain.Profile, reward int64, err error) {
	now := g.Now()
	reward = 400 + rand.Int64N(401)
	err = g.Store.Transact(ctx, key, func(t *store.Tx) error {
		var e error
		p, e = t.User(id)
		if e != nil {
			return e
		}
		if now.Unix()-p.LastWork < 4*3600 {
			return fmt.Errorf("có thể làm việc lại <t:%d:R>", p.LastWork+4*3600)
		}
		p.LastWork = now.Unix()
		p.Progress(now, "work", 1)
		if e = t.Change(id, &p, reward, "Làm việc ở Tracen"); e != nil {
			return e
		}
		return t.SaveUser(id, p)
	})
	return
}
func (g *Service) Buy(ctx context.Context, key, id, itemID string) error {
	var item domain.ShopItem
	for _, v := range domain.Shop {
		if v.ID == itemID {
			item = v
		}
	}
	if item.ID == "" {
		return errors.New("mã vật phẩm không tồn tại")
	}
	return g.Store.Transact(ctx, key, func(t *store.Tx) error {
		p, e := t.User(id)
		if e != nil {
			return e
		}
		if slices.Contains(p.Inventory, item.ID) {
			return errors.New("bạn đã sở hữu vật phẩm này")
		}
		if e = t.Change(id, &p, -item.Price, "Mua "+item.Name); e != nil {
			return e
		}
		p.Inventory = append(p.Inventory, item.ID)
		return t.SaveUser(id, p)
	})
}
func (g *Service) Claim(ctx context.Context, key, id, questID string) (reward int64, err error) {
	var quest domain.Quest
	for _, v := range domain.Quests {
		if v.ID == questID {
			quest = v
		}
	}
	if quest.ID == "" {
		return 0, errors.New("mã nhiệm vụ không tồn tại")
	}
	reward = quest.Reward
	err = g.Store.Transact(ctx, key, func(t *store.Tx) error {
		p, e := t.User(id)
		if e != nil {
			return e
		}
		p.Progress(g.Now(), "", 0)
		if p.Claimed[questID] {
			return errors.New("đã nhận thưởng nhiệm vụ này hôm nay")
		}
		if p.Quest[quest.Counter] < quest.Goal {
			return errors.New("chưa hoàn thành nhiệm vụ")
		}
		p.Claimed[questID] = true
		if e = t.Change(id, &p, reward, "Nhiệm vụ "+quest.ID); e != nil {
			return e
		}
		return t.SaveUser(id, p)
	})
	return
}
func (g *Service) Train(ctx context.Context, key, id, name string) (points int, err error) {
	points = 1 + rand.IntN(10)
	err = g.Store.Transact(ctx, key, func(t *store.Tx) error {
		p, e := t.User(id)
		if e != nil {
			return e
		}
		n, ok := domain.FindName(p.Owned, name)
		if !ok {
			return errors.New("bạn chưa sở hữu nhân vật này")
		}
		if p.LastTrain == domain.Date(g.Now()) {
			return errors.New("mỗi ngày huấn luyện được một lần")
		}
		if e = t.Change(id, &p, -100, "Huấn luyện "+n); e != nil {
			return e
		}
		p.LastTrain = domain.Date(g.Now())
		p.Training[n] += points
		return t.SaveUser(id, p)
	})
	return
}
func (g *Service) Favorite(ctx context.Context, key, id, name string, wish bool, pool []string) (added bool, err error) {
	err = g.Store.Transact(ctx, key, func(t *store.Tx) error {
		p, e := t.User(id)
		if e != nil {
			return e
		}
		allowed := p.Owned
		if wish {
			allowed = pool
		}
		n, ok := domain.FindName(allowed, name)
		if !ok {
			return errors.New("không có nhân vật phù hợp trong danh sách")
		}
		if wish {
			p.Wishlist, added, e = domain.Toggle(p.Wishlist, n, 30)
		} else {
			p.Favorites, added, e = domain.Toggle(p.Favorites, n, 6)
		}
		if e != nil {
			return e
		}
		return t.SaveUser(id, p)
	})
	return
}
func (g *Service) Equip(ctx context.Context, key, id, itemID string) error {
	return g.Store.Transact(ctx, key, func(t *store.Tx) error {
		p, e := t.User(id)
		if e != nil {
			return e
		}
		if itemID == "none" {
			p.Title = ""
		} else {
			if !slices.Contains(p.Inventory, itemID) {
				return errors.New("bạn chưa mua danh hiệu này")
			}
			p.Title = itemID
		}
		return t.SaveUser(id, p)
	})
}
func (g *Service) Bookmark(ctx context.Context, key, id string, b domain.Bookmark) error {
	return g.Store.Transact(ctx, key, func(t *store.Tx) error {
		p, e := t.User(id)
		if e != nil {
			return e
		}
		for _, old := range p.Bookmarks {
			if old.URL == b.URL && old.Title == b.Title {
				return nil
			}
		}
		p.Bookmarks = append(p.Bookmarks, b)
		if len(p.Bookmarks) > 30 {
			p.Bookmarks = p.Bookmarks[len(p.Bookmarks)-30:]
		}
		return t.SaveUser(id, p)
	})
}
func (g *Service) RemoveBookmark(ctx context.Context, key, id string, index int) error {
	return g.Store.Transact(ctx, key, func(t *store.Tx) error {
		p, e := t.User(id)
		if e != nil {
			return e
		}
		if index < 1 || index > len(p.Bookmarks) {
			return errors.New("số thứ tự bookmark không hợp lệ")
		}
		p.Bookmarks = slices.Delete(p.Bookmarks, index-1, index)
		return t.SaveUser(id, p)
	})
}
func Title(p domain.Profile) string {
	for _, v := range domain.Shop {
		if v.ID == p.Title {
			return v.Name
		}
	}
	return "Huấn luyện viên Tracen"
}
func List(names []string) string {
	if len(names) == 0 {
		return "Chưa có."
	}
	return strings.Join(names, ", ")
}
