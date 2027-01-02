package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/game"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

type Quiz struct {
	Question    string          `json:"question"`
	Options     []string        `json:"options"`
	Correct     int             `json:"correct_index"`
	Explanation string          `json:"explanation"`
	Name        string          `json:"name,omitempty"`
	Clear       []byte          `json:"clear,omitempty"`
	Tried       map[string]bool `json:"tried,omitempty"`
	Winner      string          `json:"winner,omitempty"`
}
type Race struct {
	Started   bool           `json:"started"`
	Positions []int          `json:"positions"`
	Ranking   []int          `json:"ranking"`
	Event     string         `json:"event"`
	Runners   []string       `json:"runners"`
	Bet       int64          `json:"bet"`
	Bets      map[string]int `json:"bets"`
	Winner    int            `json:"winner"`
}
type Giveaway struct {
	Prize        string          `json:"prize"`
	Count        int             `json:"count"`
	Participants map[string]bool `json:"participants"`
	Winners      []string        `json:"winners,omitempty"`
}
type Reminder struct {
	Text     string `json:"text"`
	Attempts int    `json:"attempts"`
}
type Poll struct {
	Question string         `json:"question"`
	Options  []string       `json:"options"`
	Votes    map[string]int `json:"votes"`
}

func (b *Bot) portraits(ctx context.Context, names []string) map[string][]byte {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out := map[string][]byte{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			raw, err := b.Uma.Portrait(ctx, name)
			if err == nil {
				mu.Lock()
				out[name] = raw
				mu.Unlock()
			}
		}(n)
	}
	wg.Wait()
	return out
}
func (b *Bot) scout(r *Request, n int) error {
	if err := b.beginImage(); err != nil {
		return err
	}
	defer func() { <-b.imageJobs }()
	if err := b.limited(r.User.ID, "scout", 3*time.Second); err != nil {
		return err
	}
	pulls, p, err := b.Game.Roll(r.Ctx, r.Key(), r.User.ID, n, b.Uma.Pool())
	if err != nil {
		return err
	}
	var names, lines []string
	for _, v := range pulls {
		names = append(names, v.Name)
		suffix := pullNote(v)
		if slices.Contains(p.Wishlist, v.Name) {
			suffix += " • wishlist"
		}
		lines = append(lines, fmt.Sprintf("%s **%s**%s", strings.Repeat("★", v.Stars), plain(v.Name), suffix))
	}
	images := b.portraits(r.Ctx, names)
	raw, imageErr := b.Render.Gacha(r.Ctx, pulls, images)
	e := embed(fmt.Sprintf("Kết quả Scout (%d lượt)", n), strings.Join(lines, "\n"))
	e.Fields = []*discordgo.MessageEmbedField{{Name: "Bảo đảm 3★", Value: pityText(p) + "\nXem mảnh và nâng sao trong /uma-shards."}}
	e.Footer = &discordgo.MessageEmbedFooter{Text: fmt.Sprintf("%d Carats • %d / %d lượt trúng 3★ • sở hữu %d Uma", p.Carats, p.SSRCount, p.Pulls, len(p.Owned))}
	components := []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.Button{Label: "Scout 10 · 1.500 Carats", Style: discordgo.PrimaryButton, Disabled: p.Carats < 1500, CustomID: fmt.Sprintf("gacha:%s:%d:10", r.User.ID, time.Now().Unix()+180)}, discordgo.Button{Label: "Scout 1 · 150 Carats", Style: discordgo.SecondaryButton, Disabled: p.Carats < 150, CustomID: fmt.Sprintf("gacha:%s:%d:1", r.User.ID, time.Now().Unix()+180)}}}}
	if imageErr == nil {
		e.Image = &discordgo.MessageEmbedImage{URL: "attachment://gacha_result.png"}
		_, err = r.Reply("", e, components, file("gacha_result.png", raw))
	} else {
		_, err = r.Reply("Không dựng được ảnh; kết quả và giao dịch đã được lưu.", e, components)
	}
	return err
}
func (b *Bot) games(r *Request, name string) error {
	switch name {
	case "daily":
		p, err := b.Game.Daily(r.Ctx, r.Key(), r.User.ID)
		if err != nil {
			return err
		}
		return r.Embed("Điểm danh thành công", fmt.Sprintf("+3.000 💎 Carats\nSố dư: **%d**\nChuỗi điểm danh: %d ngày", p.Carats, p.Streak))
	case "uma-gacha":
		return b.scout(r, int(r.Int("so_luot", 10)))
	case "uma-rank":
		var lines []string
		for _, field := range []string{"quiz_score", "ssr_count"} {
			rows, err := b.Store.Ranking(r.Ctx, field)
			if err != nil {
				return err
			}
			lines = append(lines, "**"+field+"**")
			for i, row := range rows {
				if i == 5 {
					break
				}
				lines = append(lines, fmt.Sprintf("#%d <@%s> • %d", i+1, row.ID, row.Value))
			}
		}
		return r.Embed("Bảng xếp hạng UmaGP", strings.Join(lines, "\n"))
	case "my-bookmarks":
		p, err := b.Store.User(r.Ctx, r.User.ID)
		if err != nil {
			return err
		}
		var lines []string
		for i, v := range p.Bookmarks {
			lines = append(lines, fmt.Sprintf("**%d.** [%s](%s) • %s", i+1, v.Title, v.URL, v.SavedAt))
		}
		return r.Embed("Tin đã lưu", game.List(lines)+"\nDùng /bookmark-remove để xóa theo số thứ tự.")
	case "uma-collection":
		if err := b.beginImage(); err != nil {
			return err
		}
		defer func() { <-b.imageJobs }()
		p, err := b.Store.User(r.Ctx, r.Target())
		if err != nil {
			return err
		}
		images := b.portraits(r.Ctx, p.Featured())
		display := r.User.Username
		if r.Target() != r.User.ID {
			display = r.Target()
			if u := r.ResolvedUser(r.Target()); u != nil {
				display = u.Username
			}
		}
		raw, err := b.Render.Collection(r.Ctx, display, p, len(b.Uma.All()), images)
		if err != nil {
			return err
		}
		e := embed("Bộ sưu tập của "+display, game.Title(p))
		e.Image = &discordgo.MessageEmbedImage{URL: "attachment://uma_collection.png"}
		_, err = r.Reply("", e, nil, file("uma_collection.png", raw))
		return err
	case "uma-race":
		bet := r.Int("tien_cuoc", 500)
		if bet < 100 || bet > 5000 {
			return errors.New("mức cược phải trong 100..5.000")
		}
		if err := b.limited(r.User.ID, "race", 30*time.Second); err != nil {
			return err
		}
		pool := append(b.Uma.Pool(), domain.Pool2...)
		rand.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		race := Race{Runners: pool[:5], Bet: bet, Bets: map[string]int{}, Winner: -1}
		s := newSession(r, "race", 20*time.Second, store.Encode(race))
		e := embed("🏁 TRACEN GRAND PRIX", fmt.Sprintf("Chọn tay đua để đặt **%d 💎**. Thắng nhận **%d 💎**.\nĐóng cược và công bố kết quả <t:%d:R>.\n%s", bet, bet*3, s.Expires, strings.Join(race.Runners, "\n")))
		return b.publishSession(r, s, e, buttons("race", s.ID, race.Runners), nil)
	case "admin-giveaway":
		minutes, count := r.Int("so_phut", 0), r.Int("so_nguoi_thang", 1)
		prize := strings.TrimSpace(r.String("phan_thuong", ""))
		if minutes < 1 || minutes > 1440 || count < 1 || count > 10 || prize == "" || len([]rune(prize)) > 200 {
			return errors.New("thời gian 1–1.440 phút, 1–10 người thắng, phần thưởng 1–200 ký tự")
		}
		g := Giveaway{Prize: prize, Count: int(count), Participants: map[string]bool{}}
		s := newSession(r, "giveaway", time.Duration(minutes)*time.Minute, store.Encode(g))
		err := b.publishSession(r, s, embed("🎁 GIVEAWAY: "+prize, fmt.Sprintf("%d giải • Kết thúc <t:%d:R>\nBấm tham gia để đăng ký hoặc rút khỏi danh sách.", count, s.Expires)), giveawayButtons(s.ID, 0), nil)
		if err == nil {
			b.logAdmin(r, "Tạo Giveaway", prize)
		}
		return err
	case "uma-quiz":
		if err := b.limited(r.User.ID, "quiz", 30*time.Second); err != nil {
			return err
		}
		text, err := b.AI.Text(r.Ctx, `Tạo một câu hỏi trắc nghiệm Umamusume chính xác, ngắn gọn bằng tiếng Việt. Trả JSON: {"question":"...","options":["...","...","...","..."],"correct_index":0,"explanation":"..."}. Chỉ một đáp án đúng, correct_index từ 0 đến 3.`, true)
		if err != nil {
			return err
		}
		var q Quiz
		if err = json.Unmarshal([]byte(remote.JSONText(text)), &q); err != nil {
			return errors.New("AI trả câu hỏi không hợp lệ")
		}
		if err = validateQuiz(q); err != nil {
			return err
		}
		s := newSession(r, "quiz", 120*time.Second, store.Encode(q))
		var lines []string
		for i, v := range q.Options {
			lines = append(lines, fmt.Sprintf("**%c.** %s", 'A'+i, v))
		}
		return b.publishSession(r, s, embed(q.Question, strings.Join(lines, "\n")+fmt.Sprintf("\nHết hạn <t:%d:R>. Đúng +100 💎.", s.Expires)), buttons("quiz", s.ID, []string{"A", "B", "C", "D"}), nil)
	case "uma-guess":
		if err := b.beginImage(); err != nil {
			return err
		}
		defer func() { <-b.imageJobs }()
		if err := b.limited(r.User.ID, "guess", 30*time.Second); err != nil {
			return err
		}
		pool := b.Uma.All()
		rand.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		var target string
		var portrait []byte
		for i := 0; i < min(6, len(pool)); i++ {
			raw, err := b.Uma.Portrait(r.Ctx, pool[i])
			if err == nil {
				target = pool[i]
				portrait = raw
				break
			}
		}
		if target == "" {
			return errors.New("không tải được ảnh để tạo câu hỏi")
		}
		options := []string{target}
		for _, n := range pool {
			if n != target {
				options = append(options, n)
				if len(options) == 4 {
					break
				}
			}
		}
		if len(options) != 4 {
			return errors.New("pool chưa đủ 4 nhân vật")
		}
		rand.Shuffle(4, func(i, j int) { options[i], options[j] = options[j], options[i] })
		blur, clear, err := b.Render.Guess(r.Ctx, portrait, target)
		if err != nil {
			return err
		}
		q := Quiz{Question: "Đây là nhân vật nào?", Options: options, Correct: slices.Index(options, target), Name: target, Clear: clear, Tried: map[string]bool{}}
		s := newSession(r, "guess", 45*time.Second, store.Encode(q))
		e := embed("🕵️ Đoán nhân vật", fmt.Sprintf("Đúng đầu tiên +200 💎, mỗi người một lượt.\nHết hạn <t:%d:R>.", s.Expires))
		e.Image = &discordgo.MessageEmbedImage{URL: "attachment://uma_blur.png"}
		return b.publishSession(r, s, e, buttons("guess", s.ID, options), file("uma_blur.png", blur))
	}
	return errors.New("lệnh mini-game không hợp lệ")
}
func validateQuiz(q Quiz) error {
	if strings.TrimSpace(q.Question) == "" || len(q.Options) != 4 || q.Correct < 0 || q.Correct > 3 {
		return errors.New("câu hỏi cần 4 lựa chọn và đúng một đáp án hợp lệ")
	}
	seen := map[string]bool{}
	for _, v := range q.Options {
		v = strings.TrimSpace(v)
		if v == "" || len([]rune(v)) > 300 || seen[strings.ToLower(v)] {
			return errors.New("lựa chọn câu hỏi bị trống, trùng hoặc quá dài")
		}
		seen[strings.ToLower(v)] = true
	}
	return nil
}
func newSession(r *Request, kind string, duration time.Duration, payload []byte) domain.Session {
	return domain.Session{ID: r.I.ID, Kind: kind, Owner: r.User.ID, Guild: r.I.GuildID, Channel: r.I.ChannelID, Expires: time.Now().Add(duration).Unix(), State: "active", Payload: payload}
}
func (b *Bot) publishSession(r *Request, s domain.Session, e *discordgo.MessageEmbed, components []discordgo.MessageComponent, attachment *discordgo.File) error {
	err := b.Store.Transact(r.Ctx, r.Key(), func(t *store.Tx) error {
		var n int
		if err := t.Row("SELECT COUNT(*) FROM sessions WHERE state='active' AND owner=? AND kind=?", s.Owner, s.Kind).Scan(&n); err != nil {
			return err
		}
		limit := 3
		if s.Kind == "reminder" {
			limit = 10
		}
		if s.Kind == "pvp" && n > 0 {
			return errors.New("bạn đang có lời mời PvP. Hãy hủy lời mời đó hoặc đợi hết hạn rồi mời lại")
		}
		if n >= limit {
			return fmt.Errorf("đang có tối đa %d phiên %s chưa kết thúc", limit, s.Kind)
		}
		if s.Kind == "race" {
			if err := t.Row("SELECT COUNT(*) FROM sessions WHERE state='active' AND kind='race' AND channel=?", s.Channel).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return errors.New("kênh này đang có một cuộc đua")
			}
		}
		return t.SaveSession(s)
	})
	if err != nil {
		return err
	}
	files := []*discordgo.File{}
	if attachment != nil {
		files = append(files, attachment)
	}
	msg, err := r.Reply("", e, components, files...)
	// Discord may have confirmed the reply just as the interaction context
	// reached its deadline. Persist the session state with an independent
	// short context so a failed reply never orphans an active session and a
	// delivered message is always bound to its buttons.
	persistCtx, cancel := context.WithTimeout(b.ctx, 5*time.Second)
	defer cancel()
	if err != nil || msg == nil || msg.ID == "" {
		_ = b.Store.Transact(persistCtx, "", func(t *store.Tx) error {
			_, e := t.Exec("UPDATE sessions SET state='cancelled' WHERE id=? AND state='active'", s.ID)
			return e
		})
		if err != nil {
			return err
		}
		return errors.New("không xác nhận được tin nhắn phiên tương tác")
	}
	err = b.Store.Transact(persistCtx, "", func(t *store.Tx) error {
		_, e := t.Exec("UPDATE sessions SET message=? WHERE id=?", msg.ID, s.ID)
		return e
	})
	if err != nil {
		cleanupCtx, cleanupCancel := context.WithTimeout(b.ctx, 5*time.Second)
		defer cleanupCancel()
		_ = b.Store.Transact(cleanupCtx, "", func(t *store.Tx) error {
			_, e := t.Exec("UPDATE sessions SET state='cancelled' WHERE id=? AND state='active' AND message=''", s.ID)
			return e
		})
	}
	return err
}
func giveawayButtons(id string, n int) []discordgo.MessageComponent {
	return []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.Button{Label: fmt.Sprintf("Tham gia (%d)", n), Style: discordgo.SuccessButton, CustomID: "giveaway:" + id}}}}
}
func (b *Bot) createReminder(r *Request) error {
	minutes := r.Int("phut", 0)
	text := strings.TrimSpace(r.String("noi_dung", ""))
	if minutes < 1 || minutes > 43200 || text == "" || len([]rune(text)) > 500 {
		return errors.New("thời gian 1–43.200 phút, nội dung 1–500 ký tự")
	}
	s := newSession(r, "reminder", time.Duration(minutes)*time.Minute, store.Encode(Reminder{Text: text}))
	return b.publishSession(r, s, embed("Đã đặt nhắc việc", fmt.Sprintf("Mã `%s` • <t:%d:R>\n%s\nBot sẽ gửi qua DM; hãy mở nhận DM từ bot.", s.ID, s.Expires, text)), nil, nil)
}
func (b *Bot) createPoll(r *Request) error {
	if r.I.GuildID == "" {
		return errors.New("tạo bình chọn trong server")
	}
	minutes := r.Int("phut", 10)
	question := strings.TrimSpace(r.String("cau_hoi", ""))
	options := strings.Split(r.String("lua_chon", ""), "|")
	if minutes < 1 || minutes > 1440 || len(options) < 2 || len(options) > 5 || question == "" || len([]rune(question)) > 200 {
		return errors.New("câu hỏi 1–200 ký tự, 2–5 lựa chọn và thời gian 1–1.440 phút")
	}
	seen := map[string]bool{}
	for i, v := range options {
		v = strings.TrimSpace(v)
		if v == "" || len([]rune(v)) > 60 || seen[strings.ToLower(v)] {
			return errors.New("mỗi lựa chọn cần khác nhau và dài 1–60 ký tự")
		}
		options[i] = v
		seen[strings.ToLower(v)] = true
	}
	p := Poll{Question: question, Options: options, Votes: map[string]int{}}
	s := newSession(r, "poll", time.Duration(minutes)*time.Minute, store.Encode(p))
	return b.publishSession(r, s, embed(question, pollSummary(p, s)), buttons("poll", s.ID, options), nil)
}
func pollSummary(p Poll, s domain.Session) string {
	counts := make([]int, len(p.Options))
	for _, n := range p.Votes {
		if n >= 0 && n < len(counts) {
			counts[n]++
		}
	}
	var lines []string
	for i, v := range p.Options {
		lines = append(lines, fmt.Sprintf("**%s** • %d phiếu", v, counts[i]))
	}
	status := "Kết thúc"
	if s.State == "active" {
		status = "Đóng bình chọn"
	}
	return strings.Join(lines, "\n") + fmt.Sprintf("\n\n%d người đã bình chọn · %s <t:%d:R>\nMã `%s`\nMột người một phiếu. Bấm lựa chọn khác để đổi; /poll-retract để rút phiếu.", len(p.Votes), status, s.Expires, s.ID)
}
