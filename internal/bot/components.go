package bot

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func (b *Bot) component(r *Request) error {
	i := r.I
	if i.Message == nil || i.Message.Author == nil || b.Session.State.User == nil || i.Message.Author.ID != b.Session.State.User.ID {
		return errors.New("nút không thuộc bot này")
	}
	data := i.MessageComponentData().CustomID
	if strings.HasPrefix(data, "panel:") {
		return b.panelComponent(r)
	}
	if strings.HasPrefix(data, "umagp:") {
		return b.newsComponent(r, data)
	}
	parts := strings.Split(data, ":")
	if len(parts) < 2 {
		return errors.New("nút không hợp lệ")
	}
	if parts[0] == "gacha" {
		if len(parts) != 4 || parts[1] != r.User.ID {
			return errors.New("bảng Scout này của người khác")
		}
		expires, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil || time.Now().Unix() > expires {
			return errors.New("bảng Scout hết hạn; dùng /uma-gacha")
		}
		n, err := strconv.Atoi(parts[3])
		if err != nil {
			return err
		}
		return b.scout(r, n)
	}
	index := -1
	if len(parts) == 3 {
		var err error
		index, err = strconv.Atoi(parts[2])
		if err != nil {
			return errors.New("lựa chọn không hợp lệ")
		}
	}
	var session domain.Session
	verdict := "Đã ghi nhận."
	changed := false
	err := b.Store.Transact(r.Ctx, r.Key(), func(t *store.Tx) error {
		var err error
		session, err = t.Session(parts[1])
		if err != nil {
			return err
		}
		if session.Kind != parts[0] || session.Channel != i.ChannelID || session.Guild != i.GuildID || session.Message != i.Message.ID {
			return errors.New("phiên tương tác không hợp lệ")
		}
		if session.State != "active" || time.Now().Unix() >= session.Expires {
			return errors.New("phiên này đã kết thúc")
		}
		switch session.Kind {
		case "pvp":
			verdict, err = b.Game.RespondDuel(t, &session, r.User.ID, index)
			if err != nil {
				return err
			}
			changed = true
		case "quiz", "guess":
			q, err := store.Decode[Quiz](session.Payload)
			if err != nil {
				return err
			}
			if index < 0 || index >= len(q.Options) {
				return errors.New("đáp án không hợp lệ")
			}
			if session.Kind == "quiz" && session.Owner != r.User.ID {
				return errors.New("câu hỏi này của người khác")
			}
			if q.Tried == nil {
				q.Tried = map[string]bool{}
			}
			if q.Tried[r.User.ID] {
				return errors.New("bạn đã dùng lượt trả lời")
			}
			if len(q.Tried) >= 10000 {
				return errors.New("vòng đoán đã đủ 10.000 lượt tham gia")
			}
			if q.Correct < 0 || q.Correct >= len(q.Options) {
				return errors.New("đáp án của vòng chơi không hợp lệ")
			}
			q.Tried[r.User.ID] = true
			if session.Kind == "guess" && index != q.Correct {
				session.Payload = store.Encode(q)
				verdict = "Chưa đúng. Mỗi người có một lượt đoán."
				return t.SaveSession(session)
			}
			p, err := t.User(r.User.ID)
			if err != nil {
				return err
			}
			reward := int64(100)
			if session.Kind == "quiz" {
				p.QuizPlayed++
			} else {
				reward = 200
			}
			if index == q.Correct {
				p.QuizScore++
				p.Progress(time.Now(), "quiz", 1)
				if err = t.Change(r.User.ID, &p, reward, "Trả lời đúng "+session.Kind); err != nil {
					return err
				}
				q.Winner = r.User.ID
				verdict = fmt.Sprintf("Chính xác! +%d 💎 Carats.", reward)
			} else {
				verdict = fmt.Sprintf("Chưa đúng. Đáp án: %s", q.Options[q.Correct])
			}
			if err = t.SaveUser(r.User.ID, p); err != nil {
				return err
			}
			session.State = "closed"
			session.Payload = store.Encode(q)
			changed = true
		case "race":
			race, err := store.Decode[Race](session.Payload)
			if err != nil {
				return err
			}
			if race.Started {
				return errors.New("cuộc đua đã xuất phát")
			}
			if index < 0 || index >= len(race.Runners) {
				return errors.New("tay đua không hợp lệ")
			}
			if _, ok := race.Bets[r.User.ID]; ok {
				return errors.New("bạn đã đặt cược")
			}
			if len(race.Bets) >= 500 {
				return errors.New("cuộc đua đã đủ 500 người cược")
			}
			p, err := t.User(r.User.ID)
			if err != nil {
				return err
			}
			if err = t.Change(r.User.ID, &p, -race.Bet, "Cược đua "+session.ID); err != nil {
				return err
			}
			if err = t.SaveUser(r.User.ID, p); err != nil {
				return err
			}
			race.Bets[r.User.ID] = index
			session.Payload = store.Encode(race)
			verdict = "Đã đặt cược cho **" + race.Runners[index] + "**."
		case "giveaway":
			g, err := store.Decode[Giveaway](session.Payload)
			if err != nil {
				return err
			}
			if g.Participants == nil {
				g.Participants = map[string]bool{}
			}
			if g.Participants[r.User.ID] {
				delete(g.Participants, r.User.ID)
				verdict = "Đã rút khỏi Giveaway."
			} else {
				if len(g.Participants) >= 10000 {
					return errors.New("Giveaway đủ 10.000 người")
				}
				g.Participants[r.User.ID] = true
				verdict = "Đã tham gia Giveaway."
			}
			session.Payload = store.Encode(g)
			changed = true
		case "poll":
			p, err := store.Decode[Poll](session.Payload)
			if err != nil {
				return err
			}
			if index < 0 || index >= len(p.Options) {
				return errors.New("lựa chọn không hợp lệ")
			}
			if p.Votes == nil {
				p.Votes = map[string]int{}
			}
			if _, exists := p.Votes[r.User.ID]; !exists && len(p.Votes) >= 10000 {
				return errors.New("bình chọn đủ 10.000 phiếu")
			}
			p.Votes[r.User.ID] = index
			session.Payload = store.Encode(p)
			verdict = "Đã bình chọn: **" + p.Options[index] + "**."
			changed = true
		default:
			return errors.New("loại phiên không hợp lệ")
		}
		return t.SaveSession(session)
	})
	if err != nil {
		return err
	}
	if changed {
		if err := b.updateSessionMessage(r.Ctx, session); err != nil {
			return r.Text(verdict + "\nDữ liệu đã lưu; chưa cập nhật được tin gốc. Hãy kiểm tra kết quả trước khi thử lại.")
		}
	}
	return r.Text(verdict)
}
func (b *Bot) newsComponent(r *Request, action string) error {
	message := r.I.Message
	if len(message.Embeds) == 0 {
		return errors.New("tin này không có nội dung")
	}
	e := message.Embeds[0]
	switch action {
	case "umagp:like":
		lock := b.messageLock(message.ID)
		lock.Lock()
		defer lock.Unlock()
		count, err := b.Store.Like(r.Ctx, r.Key(), message.ID, r.User.ID)
		if err != nil {
			return err
		}
		components := newsButtons(e.URL, count)
		_, err = b.Session.ChannelMessageEditComplex(&discordgo.MessageEdit{ID: message.ID, Channel: r.I.ChannelID, Components: &components, AllowedMentions: noMentions()}, discordgo.WithContext(r.Ctx))
		if err != nil {
			return err
		}
		return r.Text(fmt.Sprintf("Bản tin hiện có %d lượt thích.", count))
	case "umagp:save":
		if err := b.Game.Bookmark(r.Ctx, r.Key(), r.User.ID, domain.Bookmark{Title: domain.Clip(e.Title, 180), URL: e.URL, SavedAt: time.Now().In(domain.VN).Format("02/01/2006 15:04")}); err != nil {
			return err
		}
		channel, err := b.Session.UserChannelCreate(r.User.ID, discordgo.WithContext(r.Ctx))
		if err == nil {
			_, err = b.Session.ChannelMessageSendComplex(channel.ID, &discordgo.MessageSend{Content: "Bản tin bạn đã lưu", Embeds: []*discordgo.MessageEmbed{e}, AllowedMentions: noMentions()}, discordgo.WithContext(r.Ctx))
		}
		if err != nil {
			return r.Text("Đã lưu vào /my-bookmarks. Không gửi được DM.")
		}
		return r.Text("Đã lưu bookmark và gửi bản sao qua DM.")
	case "umagp:explain":
		if err := b.limited(r.User.ID, "ai", 10*time.Second); err != nil {
			return err
		}
		text, err := b.AI.SharedText(r.Ctx, "Giải thích bản tin sau bằng tiếng Việt, tối đa 1.800 ký tự: ý chính, thuật ngữ đáng chú ý và người chơi nên làm gì.\n"+e.Title+"\n"+domain.Clip(e.Description, 2200))
		if err != nil {
			return err
		}
		return r.Embed("Giải thích bản tin", text)
	}
	return errors.New("nút bản tin không hợp lệ")
}
