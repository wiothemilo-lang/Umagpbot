package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

var VN = time.FixedZone("Asia/Ho_Chi_Minh", 7*60*60)
var ErrFunds = errors.New("không đủ Carats")
var ErrDuplicate = errors.New("yêu cầu này đã được xử lý")
var ErrNotFound = errors.New("không tìm thấy dữ liệu")

const MaxBalance int64 = 9_000_000_000_000

func Date(t time.Time) string { return t.In(VN).Format("2006-01-02") }
func Clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// ClipUTF16 follows Discord's text limits while preserving complete Unicode code points.
func ClipUTF16(s string, limit int) string {
	used := 0
	for offset, r := range s {
		width := 1
		if r > 0xffff {
			width = 2
		}
		if used+width > limit {
			return s[:offset]
		}
		used += width
	}
	return s
}

type Bookmark struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	SavedAt string `json:"saved_at"`
}

type Profile struct {
	Carats      int64          `json:"carats"`
	Pulls       int            `json:"pulls"`
	SSRCount    int            `json:"ssr_count"`
	LastDaily   string         `json:"last_daily"`
	QuizScore   int            `json:"quiz_score"`
	QuizPlayed  int            `json:"quiz_played"`
	Bookmarks   []Bookmark     `json:"bookmarks"`
	Owned       []string       `json:"owned_chars"`
	Streak      int            `json:"streak"`
	BestStreak  int            `json:"best_streak"`
	Favorites   []string       `json:"favorites"`
	Wishlist    []string       `json:"wishlist"`
	Inventory   []string       `json:"inventory"`
	Title       string         `json:"title"`
	LastWork    int64          `json:"last_work"`
	LastTrain   string         `json:"last_train"`
	Training    map[string]int `json:"training"`
	Progression `json:"progression"`
	QuestDate   string          `json:"quest_date"`
	Quest       map[string]int  `json:"quest_progress"`
	Claimed     map[string]bool `json:"quest_claimed"`
	SavingsGoal int64           `json:"savings_goal,omitempty"`
}

func NewProfile() Profile { p := Profile{Carats: 15000}; p.Init(); return p }
func (p *Profile) Init() {
	if p.Training == nil {
		p.Training = map[string]int{}
	}
	p.Progression.init(p.Training)
	if p.Quest == nil {
		p.Quest = map[string]int{}
	}
	if p.Claimed == nil {
		p.Claimed = map[string]bool{}
	}
	if p.Owned == nil {
		p.Owned = []string{}
	}
	if p.Bookmarks == nil {
		p.Bookmarks = []Bookmark{}
	}
}
func (p *Profile) Progress(now time.Time, key string, amount int) {
	p.Init()
	if p.QuestDate != Date(now) {
		p.QuestDate = Date(now)
		p.Quest = map[string]int{}
		p.Claimed = map[string]bool{}
	}
	p.Quest[key] += amount
}
func (p Profile) TrainingPoints() int {
	total := 0
	for _, n := range p.Training {
		total += n
	}
	return total
}
func (p Profile) Achievements() []string {
	var out []string
	for _, a := range []struct {
		yes   bool
		label string
	}{
		{p.Pulls >= 1, "Scout đầu tiên"}, {p.Pulls >= 100, "100 lượt Scout"}, {p.Pulls >= 1000, "1.000 lượt Scout"},
		{p.SSRCount >= 1, "Ánh cầu vồng đầu tiên"}, {p.SSRCount >= 10, "10 nhân vật 3★"},
		{len(p.Owned) >= 10, "Nhà sưu tập"}, {len(p.Owned) >= 50, "Học viện đông đủ"},
		{p.QuizScore >= 10, "Hiểu biết Uma"}, {p.BestStreak >= 7, "Một tuần chăm chỉ"}, {p.TrainingPoints() >= 50, "Huấn luyện viên"},
	} {
		if a.yes {
			out = append(out, a.label)
		}
	}
	return out
}

type Quest struct {
	ID, Label, Counter string
	Goal               int
	Reward             int64
}

var Quests = []Quest{{"daily", "Điểm danh một lần", "daily", 1, 200}, {"scout", "Scout 10 lượt", "scout", 10, 300}, {"quiz", "Trả lời đúng một câu hỏi/đoán ảnh", "quiz", 1, 200}, {"work", "Làm việc một lần", "work", 1, 150}}

type ShopItem struct {
	ID, Name string
	Price    int64
}

var Shop = []ShopItem{{"title-rookie", "Tân binh Tracen", 1000}, {"title-trainer", "Huấn luyện viên", 5000}, {"title-champion", "Nhà vô địch", 15000}, {"title-collector", "Nhà sưu tập", 8000}, {"title-rainbow", "Người săn cầu vồng", 12000}}

type Pull struct {
	Name       string `json:"name"`
	Stars      int    `json:"stars"`
	New        bool   `json:"is_new"`
	Shards     int    `json:"shards,omitempty"`
	Guaranteed bool   `json:"guaranteed,omitempty"`
}
type Article struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	URL       string    `json:"url"`
	Source    string    `json:"source"`
	SourceID  string    `json:"source_id"`
	Type      string    `json:"type"`
	Lang      string    `json:"lang"`
	Image     string    `json:"image"`
	Video     string    `json:"video_url"`
	Published time.Time `json:"published_at"`
	Category  string    `json:"category"`
	ENTitle   string    `json:"en_title"`
	Snippet   string    `json:"snippet"`
	Date      string    `json:"date"`
}
type Session struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Owner   string `json:"owner"`
	Guild   string `json:"guild"`
	Channel string `json:"channel"`
	Message string `json:"message"`
	Expires int64  `json:"expires"`
	State   string `json:"state"`
	Payload []byte `json:"payload"`
}
type LedgerEntry struct {
	Delta   int64  `json:"delta"`
	Balance int64  `json:"balance"`
	Reason  string `json:"reason"`
	At      int64  `json:"at"`
}
type Rank struct {
	ID    string
	Value int64
}

func Toggle(list []string, value string, limit int) ([]string, bool, error) {
	if i := slices.Index(list, value); i >= 0 {
		return slices.Delete(list, i, i+1), false, nil
	}
	if len(list) >= limit {
		return list, false, fmt.Errorf("tối đa %d mục", limit)
	}
	return append(list, value), true, nil
}
func FindName(list []string, query string) (string, bool) {
	// A button carries the exact owned name. Prefer this match if a legacy
	// collection has multiple spellings differing only by upper/lower case.
	if slices.Contains(list, query) {
		return query, true
	}
	query = strings.TrimSpace(query)
	for _, n := range list {
		if strings.EqualFold(query, n) {
			return n, true
		}
	}
	return "", false
}
