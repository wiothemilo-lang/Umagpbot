package search

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/news"
	"golang.org/x/text/unicode/norm"
)

func terms(s string) []string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		if r == 'đ' {
			return 'd'
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return ' '
		}
		return r
	}, norm.NFD.String(strings.ToLower(s)))
	return strings.Fields(s)
}

func has(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, " "+w+" ") {
			return true
		}
	}
	return false
}

func normalized(s string) string { return " " + strings.Join(terms(s), " ") + " " }

func canonicalTopic(s string) string {
	return strings.ReplaceAll(normalized(s), " uma musume ", " umamusume ")
}

// Retain the subject when filtering noisy index matches. Never use domain
// names as evidence of relevance: a hit needs text about the requested topic.
func topic(q string) []string {
	const filler = " toi minh hay cho giup biet tim kiem thong tin ve cua la gi ai nao the nao hien tai bay gio hom nay moi nhat gan day dang co khong cac va voi hay duoc o dau tai sao what who when where how why is are an the of for about and in on to latest current news today now please "
	var words []string
	for _, w := range strings.Fields(canonicalTopic(q)) {
		if !has(filler, w) && !slices.Contains(words, w) {
			words = append(words, w)
		}
	}
	if len(words) == 0 {
		return terms(q)
	}
	return words
}

func relevant(words []string, text string) bool {
	body := canonicalTopic(text)
	matched := 0
	for _, w := range words {
		if has(body, w) || len(w) >= 5 && strings.Contains(body, w) {
			matched++
		}
	}
	return len(words) > 0 && matched >= min(2, len(words))
}

// QueryIntent is local: it never forwards an ordinary /ask to a web index.
// The second return value distinguishes recent questions from general help.
func QueryIntent(question string) (gameScope string, timely bool) {
	q := normalized(question)
	timely = has(q,
		"hom nay", "toi nay", "hom qua", "ngay mai", "hien tai", "hien gio", "luc nay", "bay gio", "thoi gian thuc",
		"moi nhat", "moi day", "gan day", "co gi moi", "tin tuc", "tin moi", "tuan nay", "thang nay", "dang mo",
		"dang chay", "dang dien ra", "sap toi", "sap co", "sap ra", "sap mo", "vua cap nhat", "vua ra", "moi ra",
		"con mo", "ket thuc khi nao", "khi nao ket thuc", "bao gio ket thuc", "khi nao het", "bao gio het", "den may gio",
		"latest", "current", "currently", "recent", "today", "yesterday", "tomorrow", "now", "upcoming", "this week",
		"this month", "ongoing", "live", "real time", "news")
	// In “mới nhất bản Global”, accent folding makes “nhất bản” look like “Nhật Bản”.
	region := strings.ReplaceAll(q, " moi nhat ", " ")
	jp := has(region, "jp", "japan", "nhat ban", "ban nhat", "server nhat")
	global := has(q, "global", "quoc te", "server en", "ban en")
	if !has(q, "umamusume", "uma musume", "uma", "pretty derby", "banner", "banners", "gacha", "scout", "tracen", "champions meeting", "cygames", "support card", "legend race", "chara") && !strings.Contains(q, "ウマ娘") &&
		!(has(region, "jp", "global", "server nhat", "ban nhat", "server en", "ban en") && has(q, "tin", "news", "event", "su kien", "bao tri", "maintenance", "update", "cap nhat", "server", "game")) {
		return "", timely
	}
	if jp && !global {
		return "JP", timely
	}
	if global && !jp {
		return "Global", timely
	}
	return "game", timely
}

func bannerQuestion(q string) bool {
	return has(q, "banner", "banners", "gacha", "scout", "scouts", "pickup", "pick up", "support card", "support cards", "quay")
}

func (s *Service) gameProviders(question, scope string) []provider {
	var out []provider
	query := normalized(question)
	if scope != "Global" && bannerQuestion(query) {
		out = append(out, provider{"Banner JP", func(ctx context.Context) ([]Result, error) {
			return s.banners(ctx, namedRunners(query))
		}})
	}
	for _, region := range []string{"Global", "JP"} {
		if scope == "game" || scope == region {
			out = append(out, provider{"Tin " + region, func(ctx context.Context) ([]Result, error) { return s.notices(ctx, query, region) }})
		}
	}
	return out
}

type notice struct {
	ID     int    `json:"announce_id"`
	Title  string `json:"title"`
	EN     string `json:"title_english"`
	Body   string `json:"message"`
	BodyEN string `json:"message_english"`
	Posted int64  `json:"post_at"`
}

func (s *Service) notices(ctx context.Context, q, region string) ([]Result, error) {
	prefix, amount := "", 24
	if region == "Global" {
		prefix, amount = "en/", 32
	}
	var data []notice
	endpoint := fmt.Sprintf("https://umapyoi.net/api/v1/%snews/latest/%d", prefix, amount)
	if err := s.fetch(ctx, endpoint, &data); err != nil || data == nil {
		return nil, ErrUnavailable
	}
	type ranked struct {
		item  Result
		score int
	}
	var hits []ranked
	match := subjectFilter(q, true)
	for _, n := range data[:min(amount, len(data))] {
		if n.ID <= 0 || n.Posted <= 0 || n.Posted > s.now().Unix() {
			continue
		}
		title, body := n.Title, n.Body
		if region == "JP" {
			if n.EN != "" {
				title = n.EN
			}
			if n.BodyEN != "" {
				body = n.BodyEN
			}
		}
		if title == "" || body == "" || len(title) > 4096 {
			continue
		}
		title = domain.Clip(news.Clean(title), 140)
		score := matchNotice(q, title)
		if score < 0 {
			continue
		}
		// The API mixes HTML and text. Bound parsing even for long patch logs.
		body = news.Clean(domain.Clip(body, 8000))
		if body == "" {
			continue
		}
		body = matchingExcerpt(title, body, match)
		if body == "" {
			continue
		}
		link := fmt.Sprintf("https://umapyoi.net/%snews/%d", prefix, n.ID)
		item := Result{Provider: "Umapyoi · " + region, Title: title, Excerpt: body, URL: link, Published: time.Unix(n.Posted, 0)}
		hits = append(hits, ranked{item, score})
	}
	slices.SortStableFunc(hits, func(a, b ranked) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return b.item.Published.Compare(a.item.Published)
	})
	var items []Result
	for _, hit := range hits[:min(len(hits), MaxResults)] {
		items = append(items, hit.item)
	}
	return items, nil
}

var characterNames = func() []string {
	names := domain.FallbackPool()
	for i, name := range names {
		names[i] = strings.TrimSpace(normalized(name))
	}
	return names
}()

func namedRunners(q string) []string {
	var names []string
	for _, name := range characterNames {
		if has(q, name) {
			names = append(names, name)
		}
	}
	return names
}

// An index hit on “Umamusume Gold City” shares two terms with “Umamusume
// Gold Ship”. Require a full requested name in the passage we actually cite.
func subjectFilter(q string, game bool) func(string) bool {
	if names := namedRunners(q); len(names) != 0 {
		return func(s string) bool { return has(normalized(s), names...) }
	}
	if game && generalNotice(q) {
		return nil
	}
	words := topic(q)
	return func(s string) bool { return relevant(words, s) }
}

// Search overlapping sections of long notices. The part that matched must
// actually reach Gemini, including a name near the end of an announcement.
func matchingExcerpt(title, body string, match func(string) bool) string {
	if match == nil {
		return body
	}
	text := []rune(body)
	for len(text) > 0 {
		section := string(text[:min(len(text), maxExcerpt)])
		if match(title + " " + section) {
			return section
		}
		if len(text) <= maxExcerpt {
			break
		}
		text = text[maxExcerpt-200:]
	}
	return ""
}

func generalNotice(q string) bool {
	return bannerQuestion(q) || has(q, "event", "events", "su kien", "chien dich", "bao tri", "maintenance", "loi game", "su co", "bug", "tin", "news", "cap nhat", "update", "umamusume", "uma", "pretty derby")
}

// Match game terminology across Vietnamese, English and JP translations.
// For broad questions prefer dated announcements, never infer an end date.
func matchNotice(q, title string) int {
	t := normalized(title)
	switch {
	case bannerQuestion(q):
		if !bannerQuestion(t) {
			return -1
		}
	case has(q, "su kien", "event", "events", "chien dich"):
		if !has(t, "event", "events", "campaign", "celebration", "challenge", "missions", "meeting", "cup", "festival", "anniversary", "transfer requests", "legend race", "login bonus", "story") {
			return -1
		}
	case has(q, "bao tri", "maintenance"):
		if !has(t, "maintenance") {
			return -1
		}
	case has(q, "loi game", "su co", "bug"):
		if !has(t, "issue", "issues", "error", "bug") {
			return -1
		}
	}
	score := 0
	for _, word := range strings.Fields(q) {
		if len(word) > 2 && !has(" uma umamusume pretty derby global jp game news latest hom nay hien tai tin tuc nhat ", word) && has(t, word) {
			score++
		}
	}
	return score
}

// Umapyoi includes both trainees and support cards in the JP gacha feed.
// A feed item must be within its published interval to appear as active.
func (s *Service) banners(ctx context.Context, runners []string) ([]Result, error) {
	var data []struct {
		ID      int    `json:"id"`
		Type    string `json:"card_type"`
		Image   string `json:"image_url"`
		Start   int64  `json:"start_date"`
		End     int64  `json:"end_date"`
		Pickups []struct {
			Chara struct {
				Name string `json:"name_en"`
				JP   string `json:"name"`
			} `json:"chara_data"`
			Title string `json:"title_en"`
		} `json:"pickups"`
	}
	if err := s.fetch(ctx, "https://umapyoi.net/api/v1/gacha/current", &data); err != nil || data == nil {
		return nil, ErrUnavailable
	}
	var lines []string
	var image string
	now := s.now().Unix()
	for _, b := range data {
		if b.ID <= 0 || b.Start <= 0 || b.Start > now || b.End < now || b.End > 253402300799 {
			continue
		}
		kind := "Nhân vật"
		if b.Type == "Support Card" {
			kind = "Support Card"
		} else if b.Type != "Outfit" {
			continue
		}
		var names []string
		for _, p := range b.Pickups[:min(8, len(b.Pickups))] {
			name := p.Chara.Name
			if name == "" {
				name = p.Chara.JP
			}
			if name == "" {
				continue
			}
			if p.Title != "" {
				name += " " + p.Title
			}
			name = domain.Clip(news.Clean(name), 75)
			if name != "" && (len(runners) == 0 || has(normalized(name), runners...)) {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			continue
		}
		if image == "" && len(b.Image) < 1024 && strings.HasPrefix(b.Image, "https://prd-info-umamusume.akamaized.net/announce/") {
			image = b.Image
		}
		end := time.Unix(b.End, 0).In(domain.VN).Format("15:04 02/01/2006")
		line := fmt.Sprintf("%s · hết lúc %s UTC+7: %s", kind, end, strings.Join(names, ", "))
		lines = append(lines, line)
		if len(lines) == 8 {
			break
		}
	}
	if len(lines) == 0 {
		return nil, nil
	}
	return []Result{{Provider: "Umapyoi · JP", Title: "Banner JP đang mở theo Umapyoi", Excerpt: strings.Join(lines, "\n"), URL: "https://umapyoi.net/api/v1/gacha/current", Image: image}}, nil
}

// Banners is also used by /uma-banner, without asking Gemini for a summary.
func (s *Service) Banners(ctx context.Context) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	ch := s.group.DoChan("banners/JP", func() (any, error) {
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		default:
			return nil, ErrUnavailable
		}
		s.Requests.Add(1)
		attempt, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		r, err := s.banners(attempt, nil)
		if err != nil || len(r) == 0 {
			s.Empty.Add(1)
			if err != nil {
				return nil, err
			}
			return nil, ErrNoResults
		}
		return r[0], nil
	})
	select {
	case <-ctx.Done():
		return Result{}, ctx.Err()
	case got := <-ch:
		if got.Err != nil {
			return Result{}, got.Err
		}
		return got.Val.(Result), nil
	}
}
