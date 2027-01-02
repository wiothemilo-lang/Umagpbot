package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/game"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func (b *Bot) background() {
	launch := func(period time.Duration, fn func(context.Context)) {
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			ticker := time.NewTicker(period)
			defer ticker.Stop()
			for {
				ctx, cancel := context.WithTimeout(b.ctx, 80*time.Second)
				fn(ctx)
				cancel()
				select {
				case <-b.ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
	launch(b.Config.Poll, func(ctx context.Context) {
		if b.Ready.Load() {
			if _, err := b.checkNews(ctx, false); err != nil && !errors.Is(err, context.Canceled) {
				slog.Warn("scheduled news check failed", "error", err)
				b.warn(issueSources)
			}
		}
	})
	launch(12*time.Hour, func(ctx context.Context) {
		if err := b.Uma.Sync(ctx, true); err != nil {
			slog.Warn("pool sync failed; retaining previous pool")
		}
	})
	launch(time.Minute, b.autoPosts)
	if b.Config.BackupKeep > 0 {
		launch(time.Minute, func(ctx context.Context) { b.dailyBackup(ctx, time.Now()) })
	}
	launch(time.Minute, func(ctx context.Context) { b.maintenance(ctx, time.Now()) })
	// A delivery interrupted by process shutdown may be retried; see README delivery guarantees.
	_, _ = b.Store.DB.ExecContext(b.ctx, "UPDATE sessions SET state='active' WHERE kind='reminder' AND state='delivering'")
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()
	cleanup := time.Now()
	lastSweep := time.Now()
	for {
		if b.Ready.Load() {
			ctx, cancel := context.WithTimeout(b.ctx, 30*time.Second)
			due, err := b.Store.Sessions(ctx, "", "", true)
			if err == nil {
				for _, s := range due {
					if ctx.Err() != nil {
						break
					}
					if s.Kind == "reminder" {
						b.deliverReminder(ctx, s)
					} else {
						updated, err := b.finishSession(ctx, s.ID)
						if err != nil && !errors.Is(err, domain.ErrDuplicate) {
							slog.Warn("session completion failed", "kind", s.Kind)
						} else if err == nil {
							b.updateSessionMessage(ctx, updated)
						}
					}
				}
			}
			cancel()
		}
		if time.Since(lastSweep) >= time.Minute {
			b.pruneCooldowns(time.Now())
			lastSweep = time.Now()
		}
		if time.Since(cleanup) > time.Hour {
			_, _ = b.Store.DB.ExecContext(b.ctx, "DELETE FROM sessions WHERE state NOT IN ('active','delivering') AND expires<?", time.Now().AddDate(0, 0, -7).Unix())
			_, _ = b.Store.DB.ExecContext(b.ctx, "DELETE FROM operations WHERE at<?", time.Now().AddDate(0, 0, -90).Unix())
			cleanup = time.Now()
		}
		select {
		case <-b.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (b *Bot) finishSession(ctx context.Context, id string) (s domain.Session, err error) {
	err = b.Store.Transact(ctx, "", func(t *store.Tx) error {
		var e error
		s, e = t.Session(id)
		if e != nil {
			return e
		}
		if s.State != "active" {
			return domain.ErrDuplicate
		}
		if time.Now().Unix() < s.Expires {
			return errors.New("phiên chưa hết hạn")
		}
		switch s.Kind {
		case "race":
			race, e := store.Decode[Race](s.Payload)
			if e != nil {
				s.State = "cancelled"
				return t.SaveSession(s)
			}
			if race.Bet < 100 || race.Bet > 5000 || len(race.Runners) < 2 {
				s.State = "cancelled"
				return t.SaveSession(s)
			}
			if race.Winner < 0 {
				if !race.Started {
					race.Started = true
					race.Positions = make([]int, len(race.Runners))
					race.Event = "📣 XUẤT PHÁT!"
				} else {
					if len(race.Positions) != len(race.Runners) {
						s.State = "cancelled"
						return t.SaveSession(s)
					}
					for i := range race.Positions {
						roll := rand.Float64()
						step := 1 + rand.IntN(3)
						if roll < .14 {
							step = 4
							race.Event = "🔥 " + race.Runners[i] + " kích hoạt Last Spurt!"
						} else if roll < .24 {
							step = 0
							race.Event = "💦 " + race.Runners[i] + " hụt nhịp ở khúc cua!"
						}
						race.Positions[i] += step
					}
				}
				if slices.Max(race.Positions) < 20 {
					s.Payload = store.Encode(race)
					s.Expires = time.Now().Add(1500 * time.Millisecond).Unix()
					return t.SaveSession(s)
				}
				for i := range race.Runners {
					race.Ranking = append(race.Ranking, i)
				}
				slices.SortStableFunc(race.Ranking, func(i, j int) int { return race.Positions[j] - race.Positions[i] })
				race.Winner = race.Ranking[0]
				s.Payload = store.Encode(race)
			}
			if race.Winner < 0 || race.Winner >= len(race.Runners) || race.Bet < 100 || race.Bet > 5000 {
				s.State = "cancelled"
				return t.SaveSession(s)
			}
			for uid, picked := range race.Bets {
				if picked != race.Winner {
					continue
				}
				p, e := t.User(uid)
				if e != nil {
					slog.Warn("race payout skipped", "session", id, "error", e)
					continue
				}
				if e = t.Change(uid, &p, race.Bet*3, "Thắng cuộc đua "+id); e != nil {
					slog.Warn("race payout skipped", "session", id, "error", e)
					continue
				}
				if e = t.SaveUser(uid, p); e != nil {
					return e
				}
			}
		case "giveaway":
			g, e := store.Decode[Giveaway](s.Payload)
			if e != nil {
				s.State = "cancelled"
				return t.SaveSession(s)
			}
			var pool []string
			for uid := range g.Participants {
				pool = append(pool, uid)
			}
			slices.Sort(pool)
			rand.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
			g.Winners = slices.Clone(pool[:min(max(0, g.Count), len(pool))])
			s.Payload = store.Encode(g)
		case "quiz", "guess", "poll", "announce", "pvp":
		default:
			s.State = "cancelled"
			return t.SaveSession(s)
		}
		s.State = "closed"
		return t.SaveSession(s)
	})
	return
}
func (b *Bot) updateSessionMessage(ctx context.Context, s domain.Session) error {
	lock := b.messageLock(s.Message)
	lock.Lock()
	defer lock.Unlock()
	current, err := b.Store.Session(ctx, s.ID)
	if err != nil {
		return err
	}
	s = current
	if s.Message == "" {
		return errors.New("phiên chưa có tin nhắn")
	}
	var e *discordgo.MessageEmbed
	components := []discordgo.MessageComponent{}
	var files []*discordgo.File
	switch s.Kind {
	case "pvp":
		duel, err := store.Decode[game.Duel](s.Payload)
		if err != nil {
			return err
		}
		e, components = duelMessage(s, duel)
	case "quiz", "guess":
		q, err := store.Decode[Quiz](s.Payload)
		if err != nil || q.Correct < 0 || q.Correct >= len(q.Options) {
			return errors.New("dữ liệu câu hỏi không hợp lệ")
		}
		description := "Đáp án: **" + q.Options[q.Correct] + "**\n" + q.Explanation
		if q.Winner != "" {
			description = "Người trả lời đúng: <@" + q.Winner + ">\n" + description
		}
		e = embed("Vòng chơi đã kết thúc", description)
		if s.Kind == "guess" && len(q.Clear) > 0 {
			e.Image = &discordgo.MessageEmbedImage{URL: "attachment://uma_answer.png"}
			files = append(files, file("uma_answer.png", q.Clear))
		}
	case "race":
		race, err := store.Decode[Race](s.Payload)
		if err != nil {
			return err
		}
		track := raceTrack(race)
		if s.State == "active" {
			e = embed("🏇 GIẢI ĐUA ĐANG DIỄN RA", track+"\n\n"+race.Event)
			break
		}
		if race.Winner < 0 || race.Winner >= len(race.Runners) {
			return errors.New("kết quả cuộc đua không hợp lệ")
		}
		var winners []string
		for uid, n := range race.Bets {
			if n == race.Winner {
				winners = append(winners, "<@"+uid+">")
			}
		}
		slices.Sort(winners)
		count := len(winners)
		if len(winners) > 30 {
			winners = winners[:30]
		}
		podium := ""
		for i, n := range race.Ranking {
			if i == 3 {
				break
			}
			podium += fmt.Sprintf("\n%d. %s", i+1, race.Runners[n])
		}
		e = embed("🏆 "+race.Runners[race.Winner]+" về đích đầu tiên", track+podium+fmt.Sprintf("\n\n%d người đặt cược • %d người thắng, nhận %d 💎/người.\n%s\nToàn bộ khoản thưởng đã ghi trong lịch sử ví.", len(race.Bets), count, race.Bet*3, strings.Join(winners, ", ")))
	case "giveaway":
		g, err := store.Decode[Giveaway](s.Payload)
		if err != nil {
			return err
		}
		if s.State == "active" {
			components = giveawayButtons(s.ID, len(g.Participants))
		} else {
			var winners []string
			for _, uid := range g.Winners {
				winners = append(winners, "<@"+uid+">")
			}
			text := "Không có người tham gia."
			if len(winners) > 0 {
				text = "Người thắng: " + strings.Join(winners, ", ")
			}
			e = embed("🎊 Giveaway kết thúc: "+g.Prize, fmt.Sprintf("%d người tham gia\n%s", len(g.Participants), text))
		}
	case "poll":
		p, err := store.Decode[Poll](s.Payload)
		if err != nil {
			return err
		}
		e = embed(p.Question, pollSummary(p, s))
		if s.State == "active" && time.Now().Unix() < s.Expires {
			components = buttons("poll", s.ID, p.Options)
		}
	default:
		return errors.New("phiên không có giao diện cập nhật")
	}
	edit := &discordgo.MessageEdit{ID: s.Message, Channel: s.Channel, Components: &components, AllowedMentions: noMentions()}
	if e != nil {
		embeds := []*discordgo.MessageEmbed{e}
		edit.Embeds = &embeds
	}
	if len(files) > 0 {
		edit.Files = files
		attachments := []*discordgo.MessageAttachment{}
		edit.Attachments = &attachments
	}
	if _, err := b.Session.ChannelMessageEditComplex(edit, discordgo.WithContext(ctx)); err != nil {
		b.Failures.Add(1)
		slog.Warn("cannot edit completed session message", "kind", s.Kind)
		return err
	}
	return nil
}
func (b *Bot) deliverReminder(ctx context.Context, s domain.Session) {
	var payload Reminder
	err := b.Store.Transact(ctx, "", func(t *store.Tx) error {
		var e error
		s, e = t.Session(s.ID)
		if e != nil {
			return e
		}
		if s.State != "active" {
			return domain.ErrDuplicate
		}
		// The scheduler may have fetched this row before its owner rescheduled it.
		if s.Expires > time.Now().Unix() {
			return domain.ErrDuplicate
		}
		payload, e = store.Decode[Reminder](s.Payload)
		if e != nil {
			return e
		}
		s.State = "delivering"
		return t.SaveSession(s)
	})
	if err != nil {
		return
	}
	ch, deliveryErr := b.Session.UserChannelCreate(s.Owner, discordgo.WithContext(ctx))
	if deliveryErr == nil {
		_, deliveryErr = b.Session.ChannelMessageSendComplex(ch.ID, &discordgo.MessageSend{Content: "⏰ Nhắc việc của bạn:\n" + payload.Text, AllowedMentions: noMentions()}, discordgo.WithContext(ctx))
	}
	// Delivery may exhaust its context; record the result while the bot is still running.
	persistCtx, cancel := context.WithTimeout(b.ctx, 5*time.Second)
	defer cancel()
	err = b.Store.Transact(persistCtx, "", func(t *store.Tx) error {
		current, e := t.Session(s.ID)
		if e != nil {
			return e
		}
		if current.State != "delivering" {
			return nil
		}
		if deliveryErr == nil {
			current.State = "closed"
		} else {
			payload.Attempts++
			current.Payload = store.Encode(payload)
			current.State = "active"
			current.Expires = time.Now().Add(time.Minute).Unix()
			if payload.Attempts >= 3 {
				current.State = "failed"
			}
		}
		return t.SaveSession(current)
	})
	if err != nil {
		slog.Warn("cannot persist reminder delivery state")
	}
}
func (b *Bot) autoPosts(ctx context.Context) {
	b.autoPostsAt(ctx, time.Now().In(domain.VN))
}

func (b *Bot) autoPostsAt(ctx context.Context, now time.Time) {
	if !b.Ready.Load() {
		return
	}
	channel, err := b.stringSetting(ctx, "news_channel_id", b.Config.NewsChannel)
	if err != nil || channel == "" {
		return
	}
	now = now.In(domain.VN)
	date := domain.Date(now)
	digest, err := b.boolSetting(ctx, "auto_digest", false)
	if err != nil {
		b.warn(issueHandler)
		return
	}
	hour := 20
	if err := b.Store.Setting(ctx, "digest_hour", &hour); err != nil {
		b.warn(issueHandler)
		return
	}
	lastDigest, err := b.stringSetting(ctx, "last_digest_date", "")
	if err != nil {
		return
	}
	if digest && now.Hour() == hour && lastDigest != date {
		b.sendDailyDigest(ctx, channel, now)
	}
	birthday, err := b.boolSetting(ctx, "auto_birthday", true)
	if err != nil {
		b.warn(issueHandler)
		return
	}
	if !birthday || now.Hour() < 8 {
		return
	}
	lastBirthday, err := b.stringSetting(ctx, "last_birthday_date", "")
	if err != nil || lastBirthday == date {
		return
	}
	chars, err := b.Uma.Birthdays(ctx, int(now.Month()), now.Day())
	if err != nil {
		b.warn(issueSources)
		return
	}
	sent, uncertain := 0, 0
	for i, c := range chars {
		if i == 5 {
			break
		}
		key := "birthday:" + date + ":" + remoteName(c.Name)
		if err = b.Store.Transact(ctx, key, func(t *store.Tx) error { return t.Set("birthday_result", date+" • Chờ đối soát") }); err != nil {
			if !errors.Is(err, domain.ErrDuplicate) {
				b.warn(issueHandler)
				return
			}
			uncertain++
			continue
		}
		e := embed("🎂 Chúc mừng sinh nhật "+c.Name, "Hôm nay là ngày sinh nhật của **"+c.Name+"**. Cùng gửi lời chúc mừng tại Học viện Tracen!")
		if c.Image != "" {
			e.Image = &discordgo.MessageEmbedImage{URL: c.Image}
		}
		if _, err = b.sendReserved(ctx, channel, &discordgo.MessageSend{Embeds: []*discordgo.MessageEmbed{e}, AllowedMentions: noMentions()}); err != nil {
			slog.Warn("birthday delivery uncertain; reservation retained")
			uncertain++
			b.warn(issueDelivery)
		} else {
			sent++
		}
	}
	if ctx.Err() == nil {
		result := fmt.Sprintf("%s • Đã gửi %d • Chờ đối soát %d", date, sent, uncertain)
		if len(chars) == 0 {
			result = date + " • Không có sinh nhật"
		}
		if err := b.Store.Transact(ctx, "", func(t *store.Tx) error {
			if err := t.Set("birthday_result", result); err != nil {
				return err
			}
			return t.Set("last_birthday_date", date)
		}); err != nil {
			b.warn(issueHandler)
		}
	}
}

func (b *Bot) sendDailyDigest(ctx context.Context, channel string, now time.Time) {
	date := domain.Date(now)
	key := "auto-digest:" + date
	// Limit preparation to one attempt per 10-minute window, including after a
	// restart. A separate per-day reservation protects the actual Discord send.
	attempt := fmt.Sprintf("digest-prepare:%s:%d:%d", date, now.Hour(), now.Minute()/10)
	err := b.Store.Transact(ctx, attempt, func(t *store.Tx) error {
		var reserved bool
		if err := t.Row("SELECT EXISTS(SELECT 1 FROM operations WHERE key=?)", key).Scan(&reserved); err != nil {
			return err
		}
		if reserved {
			return domain.ErrDuplicate
		}
		return t.Set("digest_result", date+" • Đang chuẩn bị")
	})
	if err != nil {
		if !errors.Is(err, domain.ErrDuplicate) {
			b.warn(issueHandler)
		}
		return
	}
	disabled, err := b.disabled(ctx)
	if err != nil {
		b.warn(issueHandler)
		return
	}
	articles, err := b.Crawler.Fetch(ctx, disabled, false, true)
	if err != nil || len(articles) == 0 {
		if err != nil {
			b.warn(issueSources)
		}
		_ = b.Store.Set(ctx, "digest_result", date+" • Chưa lấy được tin")
		return
	}
	summary, err := b.digest(ctx, articles)
	if err != nil {
		_ = b.Store.Set(ctx, "digest_result", date+" • Chưa tạo được bản tổng hợp")
		if now.Minute() >= 50 {
			b.warn(issueDelivery)
		}
		return
	}
	err = b.Store.Transact(ctx, key, func(t *store.Tx) error {
		if err := t.Set("digest_result", date+" • Chờ đối soát"); err != nil {
			return err
		}
		return t.Set("last_digest_date", date)
	})
	if err != nil {
		if !errors.Is(err, domain.ErrDuplicate) {
			b.warn(issueHandler)
		}
		return
	}
	_, err = b.sendReserved(ctx, channel, &discordgo.MessageSend{Embeds: []*discordgo.MessageEmbed{embed("Bản tin cuối ngày • "+date, summary)}, AllowedMentions: noMentions()})
	if err != nil {
		slog.Warn("daily digest delivery uncertain; reservation retained")
		b.warn(issueDelivery)
		return
	}
	if err = b.Store.Set(ctx, "digest_result", date+" • Đã gửi"); err != nil {
		b.warn(issueDelivery)
	}
}
func remoteName(s string) string { return strings.ToLower(strings.ReplaceAll(s, " ", "_")) }
