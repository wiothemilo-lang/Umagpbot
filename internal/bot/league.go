package bot

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/game"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func (b *Bot) challenge(r *Request) error {
	target := r.Target()
	user := r.ResolvedUser(target)
	resolved := r.I.ApplicationCommandData().Resolved
	if r.I.GuildID == "" || user == nil || user.ID != target || user.Bot || target == r.User.ID || resolved.Members[target] == nil {
		return errors.New("hãy chọn một thành viên khác trong server. Không thể mời bot thi đấu")
	}
	if err := b.limited(r.User.ID, "pvp", 15*time.Second); err != nil {
		return err
	}
	d, err := b.Game.Challenge(r.Ctx, r.I.GuildID, r.User.ID, target)
	if err != nil {
		return err
	}
	s := newSession(r, "pvp", 2*time.Minute, store.Encode(d))
	e, buttons := duelMessage(s, d)
	return b.publishSession(r, s, e, buttons, nil)
}

func duelMessage(s domain.Session, d game.Duel) (*discordgo.MessageEmbed, []discordgo.MessageComponent) {
	pair := fmt.Sprintf("<@%s> gặp <@%s>", s.Owner, d.Opponent)
	if s.State == "active" {
		e := embed("Lời mời đua 3 chặng", fmt.Sprintf("<@%s> mời <@%s> thi đấu. Chỉ người được mời có thể nhận lời hoặc từ chối. Hết hạn <t:%d:R>.", s.Owner, d.Opponent, s.Expires))
		e.Fields = []*discordgo.MessageEmbedField{
			{Name: "Đội của người mời", Value: lineup(d.Teams[0])},
			{Name: "Cách tính điểm", Value: "Mỗi chặng cộng ngẫu nhiên 0–20 vào sức mạnh. Đội thắng nhiều chặng hơn nhận 3 điểm. Nếu hòa, mỗi đội nhận 1 điểm."},
		}
		e.Footer = &discordgo.MessageEmbedFooter{Text: "Một trận mỗi cặp mỗi ngày · Không tốn Carats · Nhận lời để công khai kết quả hai đội"}
		row := discordgo.ActionsRow{}
		for i, v := range []struct {
			label string
			style discordgo.ButtonStyle
		}{{"Nhận lời", discordgo.SuccessButton}, {"Từ chối", discordgo.SecondaryButton}, {"Hủy lời mời", discordgo.DangerButton}} {
			row.Components = append(row.Components, discordgo.Button{Label: v.label, Style: v.style, CustomID: fmt.Sprintf("pvp:%s:%d", s.ID, i)})
		}
		return e, []discordgo.MessageComponent{row}
	}
	if s.State != "completed" {
		reason := map[string]string{"closed": "Lời mời đã hết hạn.", "cancelled": "Người mời đã hủy trận.", "declined": "Đối thủ đã từ chối.", "changed": "Đội hình hoặc sức mạnh đã thay đổi. Hãy mời lại bằng /uma-pvp.", "played": "Cặp đấu này đã có kết quả hôm nay."}[s.State]
		return embed("Đã đóng lời mời", pair+"\n"+reason+" Điểm giải giữ nguyên."), []discordgo.MessageComponent{}
	}
	result := "Hòa · Mỗi đội nhận 1 điểm."
	if d.Wins[0] != d.Wins[1] {
		winner := s.Owner
		if d.Wins[1] > d.Wins[0] {
			winner = d.Opponent
		}
		result = fmt.Sprintf("<@%s> thắng và nhận 3 điểm giải tuần.", winner)
	}
	e := embed(fmt.Sprintf("Kết quả PvP · %d – %d", d.Wins[0], d.Wins[1]), pair+"\n"+result)
	for i, stage := range game.Stages {
		var lines []string
		for side, team := range d.Teams {
			v := team[i]
			lines = append(lines, fmt.Sprintf("%s %d★ · %d + %d = **%d**", webPlain(v.Name, 90), v.Stars, v.Power, d.Scores[side][i]-v.Power, d.Scores[side][i]))
		}
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: fmt.Sprintf("%d. %s", i+1, stage.Name), Value: strings.Join(lines, "\n")})
	}
	e.Footer = &discordgo.MessageEmbedFooter{Text: "Dòng đầu mỗi chặng là đội người mời · Xem bảng điểm bằng /uma-league"}
	return e, []discordgo.MessageComponent{}
}

func (b *Bot) leaguePanel(r *Request, previous bool, expires int64) error {
	l, err := b.Game.League(r.Ctx, r.I.GuildID, r.User.ID, previous)
	if err != nil {
		return err
	}
	week := l.Start.Format("02/01") + " – " + l.Start.AddDate(0, 0, 6).Format("02/01/2006")
	e := embed("Giải tuần · "+week, "Thắng **+3** · Hòa **+1** · Thua **0**. Mỗi cặp đua một lần mỗi ngày trong server.")
	var lines []string
	for _, v := range l.Top {
		lines = append(lines, fmt.Sprintf("**#%d** <@%s> · **%d điểm** · %d thắng, %d hòa, %d thua", v.Rank, v.User, v.Points, v.Won, v.Drawn, v.Lost))
	}
	if len(lines) == 0 {
		text := "Tuần này chưa có trận nào. Lưu đội hình bằng `/uma-team`, sau đó gõ `/uma-pvp` và chọn đối thủ."
		if previous {
			text = "Tuần trước chưa ghi nhận trận nào."
		}
		lines = append(lines, text)
	}
	e.Fields = []*discordgo.MessageEmbedField{{Name: "Bảng xếp hạng server", Value: domain.ClipUTF16(strings.Join(lines, "\n"), 1024)}}
	if p := l.Personal; p.User != "" {
		var recent []string
		for _, m := range l.Recent {
			recent = append(recent, fmt.Sprintf("%s · **%d – %d** gặp <@%s>", time.Unix(m.At, 0).In(domain.VN).Format("02/01 15:04"), m.Won, m.Lost, m.Opponent))
		}
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: fmt.Sprintf("Bạn đứng #%d · %d điểm · Hiệu số chặng %+d", p.Rank, p.Points, p.Difference), Value: strings.Join(recent, "\n")})
	}
	e.Footer = &discordgo.MessageEmbedFooter{Text: "Tuần mới từ 00:00 thứ Hai UTC+7 · Xếp theo điểm, số trận thắng rồi hiệu số chặng"}
	buttons := []discordgo.MessageComponent{
		panelButton(r.User.ID, "league", "Tuần trước", 0, "previous", expires, previous), panelButton(r.User.ID, "league", "Tuần này", 0, "current", expires, !previous),
		panelButton(r.User.ID, "team", "Đội hình", 0, "start", expires, false), panelButton(r.User.ID, "home", "Về bảng cá nhân", 0, "all", expires, false),
	}
	_, err = r.Reply("", e, []discordgo.MessageComponent{discordgo.ActionsRow{Components: buttons}})
	return err
}
