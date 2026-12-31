package game

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

type Duel struct {
	Opponent string    `json:"opponent"`
	Teams    [2]Team   `json:"teams"`
	Scores   [2][3]int `json:"scores"`
	Wins     [2]int    `json:"wins"`
}

const (
	AcceptDuel = iota
	DeclineDuel
	CancelDuel
)

func weekStart(at time.Time) time.Time {
	d := at.In(domain.VN)
	offset := (int(d.Weekday()) + 6) % 7
	return time.Date(d.Year(), d.Month(), d.Day()-offset, 0, 0, 0, 0, domain.VN)
}

// Look up both lineups in a single snapshot. Checking the teams table first
// means inviting a newcomer never creates a profile on their behalf.
func (g *Service) Challenge(ctx context.Context, guild, owner, opponent string) (Duel, error) {
	if guild == "" || owner == "" || opponent == "" || opponent == owner {
		return Duel{}, errors.New("hãy chọn một thành viên khác trong server để thi đấu")
	}
	d := Duel{Opponent: opponent}
	err := g.Store.Transact(ctx, "", func(t *store.Tx) error {
		for i, id := range []string{owner, opponent} {
			team, err := savedTeam(t, id)
			if errors.Is(err, domain.ErrNotFound) {
				return errors.New("cả hai cần lưu đội hình 3 nhân vật bằng /uma-team trước khi thi đấu")
			}
			if err != nil {
				return err
			}
			d.Teams[i] = team
		}
		var played bool
		err := t.Row(`SELECT EXISTS(SELECT 1 FROM league_matches WHERE guild=? AND day=? AND player_a=? AND player_b=?)`, guild, domain.Date(g.Now()), min(owner, opponent), max(owner, opponent)).Scan(&played)
		if err != nil {
			return err
		}
		if played {
			return errors.New("hai bạn đã đấu hôm nay. Có thể đấu lại sau 00:00 giờ Việt Nam hoặc chọn người khác")
		}
		return nil
	})
	if err != nil {
		return Duel{}, err
	}
	return d, nil
}

func (d *Duel) race() error {
	d.Wins = [2]int{}
	for i := range Stages {
		for side, team := range d.Teams {
			n, err := rand.Int(rand.Reader, big.NewInt(21))
			if err != nil {
				return errors.New("chưa thể tính kết quả, hãy thử lại")
			}
			d.Scores[side][i] = team[i].Power + int(n.Int64())
		}
		a, b := d.Scores[0][i], d.Scores[1][i]
		if a > b {
			d.Wins[0]++
		} else if b > a {
			d.Wins[1]++
		}
	}
	return nil
}

// RespondDuel is called while holding the same write transaction that reads
// the Discord session and records its interaction ID. The caller saves the
// final session in that transaction, before any Discord edits are attempted.
func (g *Service) RespondDuel(t *store.Tx, s *domain.Session, user string, action int) (string, error) {
	now := g.Now()
	if s.Kind != "pvp" || s.State != "active" || s.Expires <= now.Unix() || s.Guild == "" || s.ID == "" || s.Owner == "" {
		return "", errors.New("lời mời đã hết hạn hoặc không hợp lệ")
	}
	d, err := store.Decode[Duel](s.Payload)
	if err != nil || d.Opponent == "" || d.Opponent == s.Owner {
		return "", errors.New("lời mời không hợp lệ")
	}
	if action == CancelDuel && user == s.Owner {
		s.State = "cancelled"
		return "Đã hủy lời mời. Điểm giải giữ nguyên.", nil
	}
	if user != d.Opponent {
		return "", errors.New("chỉ người được mời mới có thể nhận lời hoặc từ chối")
	}
	if action == DeclineDuel {
		s.State = "declined"
		return "Đã từ chối. Điểm giải giữ nguyên.", nil
	}
	if action != AcceptDuel {
		return "", errors.New("lựa chọn không hợp lệ")
	}
	for i, id := range []string{s.Owner, d.Opponent} {
		current, err := savedTeam(t, id)
		if err != nil {
			return "", err
		}
		if current != d.Teams[i] {
			s.State = "changed"
			return "Đội hình hoặc sức mạnh đã thay đổi. Dùng /uma-pvp để mời lại.", nil
		}
	}
	if err = d.race(); err != nil {
		return "", err
	}
	a, b := s.Owner, d.Opponent
	winsA, winsB := d.Wins[0], d.Wins[1]
	if a > b {
		a, b = b, a
		winsA, winsB = winsB, winsA
	}
	result, err := t.Exec(`INSERT INTO league_matches(id,guild,week,day,player_a,player_b,wins_a,wins_b,at)
	 VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(guild,day,player_a,player_b) DO NOTHING`, s.ID, s.Guild, domain.Date(weekStart(now)), domain.Date(now), a, b, winsA, winsB, now.Unix())
	if err != nil {
		return "", err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if count == 0 {
		s.State = "played"
		return "Cặp đấu này đã có kết quả hôm nay. Xem /uma-league.", nil
	}
	s.State = "completed"
	s.Payload = store.Encode(d)
	return fmt.Sprintf("Bạn thắng %d chặng, đối thủ thắng %d. Xem kết quả và điểm tuần tại /uma-league.", d.Wins[1], d.Wins[0]), nil
}

type Standing struct {
	User                                       string
	Rank, Points, Won, Drawn, Lost, Difference int
}
type RecentMatch struct {
	Opponent  string
	Won, Lost int
	At        int64
}
type League struct {
	Start    time.Time
	Top      []Standing
	Personal Standing
	Recent   []RecentMatch
}

// The match log is the only source of points. Monday rollover is just a
// change of query range, including when the bot was offline at midnight.
const standings = `WITH matches AS (
 SELECT player_a,player_b,wins_a,wins_b FROM league_matches WHERE guild=? AND week=?
), sides(player,a,b) AS (
 SELECT player_a,wins_a,wins_b FROM matches UNION ALL SELECT player_b,wins_b,wins_a FROM matches
), totals AS (
 SELECT player,SUM(CASE WHEN a>b THEN 3 WHEN a=b THEN 1 ELSE 0 END) points,
 SUM(a>b) won,SUM(a=b) drawn,SUM(a<b) lost,SUM(a-b) difference FROM sides GROUP BY player
), ranked AS (
 SELECT *,RANK() OVER (ORDER BY points DESC,won DESC,difference DESC) position,
 ROW_NUMBER() OVER (ORDER BY points DESC,won DESC,difference DESC,player) n FROM totals
) SELECT player,position,points,won,drawn,lost,difference FROM ranked WHERE n<=10 OR player=? ORDER BY n`

func (g *Service) League(ctx context.Context, guild, user string, previous bool) (League, error) {
	if guild == "" {
		return League{}, errors.New("hãy mở /uma-league trong server của bạn")
	}
	l := League{Start: weekStart(g.Now())}
	if previous {
		l.Start = l.Start.AddDate(0, 0, -7)
	}
	week := domain.Date(l.Start)
	err := g.Store.Transact(ctx, "", func(t *store.Tx) error {
		rows, err := t.Query(standings, guild, week, user)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var entry Standing
			if err := rows.Scan(&entry.User, &entry.Rank, &entry.Points, &entry.Won, &entry.Drawn, &entry.Lost, &entry.Difference); err != nil {
				return err
			}
			if len(l.Top) < 10 {
				l.Top = append(l.Top, entry)
			}
			if entry.User == user {
				l.Personal = entry
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		recent, err := t.Query(`SELECT player_a,player_b,wins_a,wins_b,at FROM league_matches WHERE guild=? AND week=? AND (player_a=? OR player_b=?) ORDER BY at DESC,id DESC LIMIT 5`, guild, week, user, user)
		if err != nil {
			return err
		}
		defer recent.Close()
		for recent.Next() {
			var m RecentMatch
			var a string
			if err = recent.Scan(&a, &m.Opponent, &m.Won, &m.Lost, &m.At); err != nil {
				return err
			}
			if a != user {
				m.Opponent = a
				m.Won, m.Lost = m.Lost, m.Won
			}
			l.Recent = append(l.Recent, m)
		}
		return recent.Err()
	})
	if err != nil {
		return League{}, err
	}
	return l, nil
}
