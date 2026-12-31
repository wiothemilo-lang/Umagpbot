package game

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

var Stages = [...]struct{ Name, Main, Secondary string }{
	{"Nước rút", "Speed", "Power"},
	{"Trung bình", "Power", "Wisdom"},
	{"Đường dài", "Stamina", "Guts"},
}

type Runner struct {
	Name  string `json:"name"`
	Stars int    `json:"stars"`
	Power int    `json:"power"`
}

type Team [3]Runner

// All five stats matter. The two specialties get extra weight. Cap each stat
// before the calculation, including imports with many years of training.
func StageRunner(p domain.Profile, name string, stage int) Runner {
	spec := Stages[stage]
	stats := p.Attributes[name]
	value := func(key string) int { return min(20, max(0, stats[key])) }
	score := value(spec.Main)*2 + value(spec.Secondary)
	for _, key := range domain.TrainingFocus {
		score += value(key)
	}
	return Runner{Name: name, Stars: p.Stars(name), Power: 2*p.Stars(name) + score/2}
}

func buildTeam(p domain.Profile, names [3]string) (Team, error) {
	var team Team
	for i, query := range names {
		if strings.TrimSpace(query) == "" {
			return Team{}, errors.New("hãy chọn đủ 3 nhân vật khác nhau hoặc dùng /uma-team không điền tên để chọn bằng menu")
		}
		name, ok := domain.FindName(p.Owned, query)
		if !ok {
			return Team{}, fmt.Errorf("bạn chưa sở hữu nhân vật chặng %d. Xem /uma-collection-list để chọn đúng tên", i+1)
		}
		for _, other := range team[:i] {
			if strings.EqualFold(strings.TrimSpace(other.Name), strings.TrimSpace(name)) {
				return Team{}, errors.New("mỗi nhân vật chỉ được tham gia một chặng. Hãy chọn 3 nhân vật khác nhau")
			}
		}
		if p.Attributes[name].Total() != p.Training[name] {
			return Team{}, errors.New("tổng điểm huấn luyện không khớp. Hãy báo quản trị viên")
		}
		team[i] = StageRunner(p, name, i)
	}
	return team, nil
}

func (g *Service) SaveTeam(ctx context.Context, key, user string, names [3]string) (Team, error) {
	var result Team
	err := g.Store.Transact(ctx, key, func(tx *store.Tx) error {
		p, err := tx.User(user)
		if err != nil {
			return err
		}
		result, err = buildTeam(p, names)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO teams(user_id,sprint,medium,long_run) VALUES(?,?,?,?)
		 ON CONFLICT(user_id) DO UPDATE SET sprint=excluded.sprint,medium=excluded.medium,long_run=excluded.long_run`, user, result[0].Name, result[1].Name, result[2].Name)
		return err
	})
	if err != nil {
		return Team{}, err
	}
	return result, nil
}

func savedTeam(tx *store.Tx, user string) (Team, error) {
	var names [3]string
	err := tx.Row("SELECT sprint,medium,long_run FROM teams WHERE user_id=?", user).Scan(&names[0], &names[1], &names[2])
	if errors.Is(err, sql.ErrNoRows) {
		return Team{}, domain.ErrNotFound
	}
	if err != nil {
		return Team{}, err
	}
	p, err := tx.User(user)
	if err != nil {
		return Team{}, err
	}
	return buildTeam(p, names)
}

func (g *Service) Team(ctx context.Context, user string) (team Team, err error) {
	err = g.Store.Transact(ctx, "", func(tx *store.Tx) error {
		var e error
		team, e = savedTeam(tx, user)
		return e
	})
	return
}
