package bot

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/game"
)

func pullNote(p domain.Pull) string {
	var note string
	if p.New {
		note = " • Mới"
	} else if p.Shards > 0 {
		note = fmt.Sprintf(" • +%d mảnh", p.Shards)
	}
	if p.Guaranteed {
		note += " • Bảo đảm 3★"
	}
	return note
}

func pityText(p domain.Profile) string {
	if p.Pity >= domain.PityLimit-1 {
		return "**Lượt tiếp theo chắc chắn nhận 3★.**"
	}
	return fmt.Sprintf("Đã quay %d lượt liên tiếp chưa có 3★. Còn tối đa **%d lượt** để nhận 3★.", p.Pity, domain.PityLimit-p.Pity)
}

func (b *Bot) pityPanel(r *Request, expires int64) error {
	p, err := b.Store.User(r.Ctx, r.User.ID)
	if err != nil {
		return err
	}
	e := embed("Bảo đảm 3★ trong Scout", pityText(p))
	e.Fields = []*discordgo.MessageEmbedField{
		{Name: "Cách tính", Value: fmt.Sprintf("Mỗi lượt thường có 3%% cơ hội nhận 3★. Nếu %d lượt liên tiếp chưa có 3★, lượt thứ %d sẽ cho 3★. Mỗi lần trúng 3★, bộ đếm trở về 0, kể cả khi trùng nhân vật.", domain.PityLimit-1, domain.PityLimit)},
		{Name: "Scout 1 hoặc 10 lượt", Value: "Cả hai dùng chung bộ đếm. Trong gói 10, bot tính từng lượt theo thứ tự. Lượt cuối luôn từ 2★ trở lên."},
		{Name: "Nhân vật trùng", Value: "1★ → 1 mảnh · 2★ → 3 mảnh · 3★ → 10 mảnh. Mảnh tính theo sao gốc và chỉ dùng để nâng đúng nhân vật đó."},
	}
	e.Footer = &discordgo.MessageEmbedFooter{Text: "Mở /uma-gacha để Scout · 150 Carats mỗi lượt"}
	_, err = r.Reply("", e, []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
		panelButton(r.User.ID, "collection", "Xem mảnh", 0, "shards", expires, false),
		panelButton(r.User.ID, "home", "Về bảng cá nhân", 0, "all", expires, false),
	}}})
	return err
}

func shardText(p domain.Profile, name string) string {
	stars, shards := p.Stars(name), p.Shards[name]
	if stars == domain.MaxStars {
		return fmt.Sprintf("%d mảnh · Sao tối đa", shards)
	}
	if p.CanUpgrade(name) {
		return fmt.Sprintf("%d mảnh · Đủ nâng %d★", shards, stars+1)
	}
	return fmt.Sprintf("%d/%d mảnh", shards, domain.UpgradeCost(stars))
}

func trainingNotice(t game.TrainingResult) string {
	return fmt.Sprintf("**%s +%d** · Đã dùng %d Carats. Số dư: %s Carats.", t.Focus, t.Points, domain.TrainingCost, amountText(t.Profile.Carats))
}

func upgradeNotice(level int) string {
	return fmt.Sprintf("**Đã nâng %d★ → %d★** · Đã dùng %d mảnh. Số dư Carats giữ nguyên.", level, level+1, domain.UpgradeCost(level))
}

// A stable, short lookup key avoids selecting another character when a new
// pull shifts the list. The Discord owner, expiry and ownership are checked
// separately. Raw names may contain colons or exceed the custom ID limit.
func characterID(name string) string {
	digest := sha256.Sum256([]byte(name))
	return base64.RawURLEncoding.EncodeToString(digest[:12])
}

type characterView struct {
	filter, focus, notice string
	page                  int
	expires               int64
}

func (b *Bot) ownedCharacter(r *Request, query string) error {
	p, err := b.Store.User(r.Ctx, r.User.ID)
	if err != nil {
		return err
	}
	name, ok := domain.FindName(p.Owned, query)
	if !ok {
		return errors.New("không tìm thấy nhân vật này trong bộ sưu tập. Dùng /uma-collection-list để chọn tên")
	}
	return b.characterCard(r, p, name, characterView{filter: "all", expires: time.Now().Add(panelLifetime).Unix()})
}

func (b *Bot) characterAction(r *Request, panel panelState) error {
	invalid := errors.New("lựa chọn không hợp lệ; mở lại /uma-collection-list")
	values := r.I.MessageComponentData().Values
	data := strings.Split(panel.filter, ".")
	var id, arg string
	switch panel.view {
	case "runner":
		if len(data) != 1 || len(values) != 1 {
			return invalid
		}
		id = values[0]
	case "focus":
		if len(data) != 2 || len(values) != 1 || !slices.Contains(domain.TrainingFocus[:], values[0]) {
			return invalid
		}
		id, arg = data[1], values[0]
	case "raise":
		if len(data) != 3 || len(values) != 0 {
			return invalid
		}
		id, arg = data[1], data[2]
	case "practice":
		if len(data) != 4 || len(values) != 0 || !slices.Contains(domain.TrainingFocus[:], data[2]) {
			return invalid
		}
		if data[3] == "" {
			return invalid
		}
		id, arg = data[1], data[2]
	default:
		return invalid
	}
	if !validCollectionFilter(data[0]) {
		return invalid
	}
	p, err := b.Store.User(r.Ctx, r.User.ID)
	if err != nil {
		return err
	}
	name := ""
	for _, n := range p.Owned {
		if characterID(n) == id {
			if name != "" && name != n {
				return invalid
			}
			name = n
		}
	}
	if name == "" {
		return invalid
	}
	v := characterView{filter: data[0], page: panel.page, expires: panel.expires}
	switch panel.view {
	case "focus":
		v.focus = arg
	case "raise":
		level, err := strconv.Atoi(arg)
		if err != nil || level < 1 || level >= domain.MaxStars {
			return invalid
		}
		updated, err := b.Game.Upgrade(r.Ctx, r.Key(), r.User.ID, name, level)
		if err != nil {
			return err
		}
		p = updated
		v.notice = upgradeNotice(level)
	case "practice":
		result, err := b.Game.TrainOnDay(r.Ctx, r.Key(), r.User.ID, name, arg, data[3])
		if err != nil {
			return err
		}
		p, v.notice = result.Profile, trainingNotice(result)
	}
	return b.characterCard(r, p, name, v)
}

func (b *Bot) characterCard(r *Request, p domain.Profile, name string, v characterView) error {
	stars, shards, stats := p.Stars(name), p.Shards[name], p.Attributes[name]
	e := embed(fmt.Sprintf("%d★ %s", stars, plain(name)), v.notice)
	progress := fmt.Sprintf("%d mảnh · Đã đạt tối đa %d★.", shards, domain.MaxStars)
	key := v.filter + "." + characterID(name)
	var buttons, rows []discordgo.MessageComponent
	if cost := domain.UpgradeCost(stars); cost > 0 {
		progress = fmt.Sprintf("Có **%d** mảnh · Cần **%d** mảnh để nâng lên %d★.", shards, cost, stars+1)
		if shards < cost {
			progress += fmt.Sprintf(" Còn thiếu %d.", cost-shards)
		}
		upgrade := panelButton(r.User.ID, "raise", fmt.Sprintf("Nâng %d★ · %d mảnh", stars+1, cost), v.page, key+"."+strconv.Itoa(stars), v.expires, !p.CanUpgrade(name))
		upgrade.Style = discordgo.SuccessButton
		buttons = append(buttons, upgrade)
	}
	var lines []string
	for _, focus := range domain.TrainingFocus {
		lines = append(lines, fmt.Sprintf("%s **%d**", focus, stats[focus]))
	}
	e.Fields = []*discordgo.MessageEmbedField{
		{Name: fmt.Sprintf("Mảnh nhân vật · Sao gốc %d★", domain.BaseStars(name)), Value: progress},
		{Name: fmt.Sprintf("Huấn luyện · %d điểm", p.Training[name]), Value: strings.Join(lines, " · ")},
	}
	now := b.Game.Now()
	status := "Chọn một chỉ số rồi xác nhận tập. Mỗi buổi tăng 1–10 điểm."
	switch {
	case p.LastTrain == domain.Date(now):
		status = fmt.Sprintf("Đã tập hôm nay. Lượt mới <t:%d:R>.", nextDay(now).Unix())
	case p.Carats < domain.TrainingCost:
		status = "Cần 100 Carats để tập. Dùng /daily hoặc /uma-work để kiếm thêm."
	default:
		var opts []discordgo.SelectMenuOption
		for _, focus := range domain.TrainingFocus {
			opts = append(opts, discordgo.SelectMenuOption{Label: fmt.Sprintf("%s · %d điểm", focus, stats[focus]), Value: focus, Default: focus == v.focus})
		}
		rows = append(rows, discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.SelectMenu{CustomID: panelID(r.User.ID, "focus", v.page, key, v.expires), Placeholder: "Chọn chỉ số để tập · 100 Carats", Options: opts}}})
		if v.focus != "" {
			status = fmt.Sprintf("Tập **%s** tăng 1–10 điểm. Sau buổi tập bạn còn %s Carats.", v.focus, amountText(p.Carats-domain.TrainingCost))
			train := panelButton(r.User.ID, "practice", fmt.Sprintf("Tập %s · %d Carats", v.focus, domain.TrainingCost), v.page, key+"."+v.focus+"."+domain.Date(now), v.expires, false)
			train.Style = discordgo.PrimaryButton
			buttons = append([]discordgo.MessageComponent{train}, buttons...)
		}
	}
	e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: "Một buổi mỗi ngày · 100 Carats", Value: status})
	e.Footer = &discordgo.MessageEmbedFooter{Text: "Mảnh dùng riêng cho từng nhân vật · Ngày mới lúc 00:00 giờ Việt Nam"}
	if len(buttons) > 0 {
		rows = append(rows, discordgo.ActionsRow{Components: buttons})
	}
	rows = append(rows, discordgo.ActionsRow{Components: []discordgo.MessageComponent{
		panelButton(r.User.ID, "collection", "Về danh sách", v.page, v.filter, v.expires, false),
		panelButton(r.User.ID, "home", "Về bảng cá nhân", 0, "all", v.expires, false),
	}})
	_, err := r.Reply("", e, rows)
	return err
}
