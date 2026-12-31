package bot

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/game"
)

func (b *Bot) teamCommand(r *Request) error {
	names := [3]string{r.String("nuoc_rut", ""), r.String("trung_binh", ""), r.String("duong_dai", "")}
	expires := time.Now().Add(panelLifetime).Unix()
	if names == [3]string{} {
		return b.teamPanel(r, 0, expires, nil, "")
	}
	return b.saveTeam(r, names, expires)
}

func (b *Bot) saveTeam(r *Request, names [3]string, expires int64) error {
	if _, err := b.Game.SaveTeam(r.Ctx, r.Key(), r.User.ID, names); err != nil {
		return err
	}
	return b.teamPanel(r, 0, expires, nil, "**Đã lưu đội hình.** Dùng `/uma-pvp` trong server và chọn người bạn muốn mời đua.")
}

func sameRunner(names []string, query string) bool {
	for _, n := range names {
		if strings.EqualFold(strings.TrimSpace(n), strings.TrimSpace(query)) {
			return true
		}
	}
	return false
}

// Only the private panel carries the draft. Resolve its short IDs against
// current ownership on every click, including the final save.
func (b *Bot) teamAction(r *Request, p panelState) error {
	invalid := errors.New("lựa chọn đội hình không hợp lệ. Mở lại /uma-team để chọn từ đầu")
	var ids []string
	if p.filter != "start" {
		ids = strings.Split(p.filter, ".")
	}
	values := r.I.MessageComponentData().Values
	if p.view == "pick" {
		if len(values) != 1 {
			return invalid
		}
		ids = append(ids, values[0])
		p.page = 0
	} else if len(values) != 0 {
		return invalid
	}
	if len(ids) > 3 || p.view == "save" && len(ids) != 3 {
		return invalid
	}
	profile, err := b.Store.User(r.Ctx, r.User.ID)
	if err != nil {
		return err
	}
	var names []string
	for _, id := range ids {
		var name string
		for _, n := range profile.Owned {
			if characterID(n) == id {
				if name != "" && name != n {
					return invalid
				}
				name = n
			}
		}
		if name == "" || sameRunner(names, name) {
			return invalid
		}
		names = append(names, name)
	}
	if p.view == "save" {
		return b.saveTeam(r, [3]string(names), p.expires)
	}
	return b.teamPanel(r, p.page, p.expires, names, "")
}

func draftID(names []string) string {
	if len(names) == 0 {
		return "start"
	}
	ids := make([]string, len(names))
	for i, n := range names {
		ids[i] = characterID(n)
	}
	return strings.Join(ids, ".")
}

func lineup(team game.Team) string {
	lines := make([]string, 0, len(team))
	for i, v := range team {
		if v.Name == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("%d. %s · **%s** %d★ · %d sức mạnh", i+1, game.Stages[i].Name, webPlain(v.Name, 90), v.Stars, v.Power))
	}
	return strings.Join(lines, "\n")
}

func teamChoices(p domain.Profile, selected []string) []string {
	names := make([]string, 0, len(p.Owned))
	for _, n := range p.Owned {
		if strings.TrimSpace(n) != "" && !sameRunner(selected, n) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if stage := len(selected); stage < len(game.Stages) {
		slices.SortStableFunc(names, func(a, b string) int {
			return game.StageRunner(p, b, stage).Power - game.StageRunner(p, a, stage).Power
		})
	}
	return names
}

func (b *Bot) teamPanel(r *Request, page int, expires int64, selected []string, notice string) error {
	owner := r.User.ID
	p, err := b.Store.User(r.Ctx, owner)
	if err != nil {
		return err
	}
	current, err := b.Game.Team(r.Ctx, owner)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	e := embed("Đội hình 3 chặng", notice)
	if current[0].Name != "" {
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: "Đội hình đang dùng", Value: lineup(current)})
	}
	var rows []discordgo.MessageComponent
	stage := len(selected)
	if stage > 0 {
		var preview game.Team
		for i, n := range selected {
			preview[i] = game.StageRunner(p, n, i)
		}
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: "Đang chọn · chưa lưu", Value: lineup(preview)})
	}
	control := func(view, label string, n int, filter string, disabled bool) discordgo.Button {
		return panelButton(owner, view, label, n, filter, expires, disabled)
	}
	var actions []discordgo.MessageComponent
	draft := draftID(selected)
	if stage == 3 {
		e.Description = "Kiểm tra thứ tự 3 chặng rồi bấm **Lưu đội hình**. Đội cũ vẫn được giữ cho đến khi bạn lưu."
		save := control("save", "Lưu đội hình", 0, draft, false)
		save.Style = discordgo.SuccessButton
		actions = append(actions, save)
	} else if names := teamChoices(p, selected); len(names) < 3-stage {
		e.Description = "Bạn cần 3 nhân vật khác nhau. Dùng `/uma-gacha` để Scout, sau đó mở lại `/uma-team`."
		actions = append(actions, control("collection", "Bộ sưu tập", 0, "all", false))
	} else {
		start, end, pg, pages := pageRange(len(names), page)
		spec := game.Stages[stage]
		step := fmt.Sprintf("Chặng %d/3 · %s", stage+1, spec.Name)
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: step, Value: fmt.Sprintf("Ưu tiên **%s** và **%s**. Chọn một nhân vật bên dưới, xếp theo sức mạnh ở chặng này.", spec.Main, spec.Secondary)})
		menu := discordgo.SelectMenu{CustomID: panelID(owner, "pick", pg, draft, expires), Placeholder: "Chọn nhân vật · " + spec.Name}
		for _, n := range names[start:end] {
			v := game.StageRunner(p, n, stage)
			menu.Options = append(menu.Options, discordgo.SelectMenuOption{Label: domain.ClipUTF16(fmt.Sprintf("%d★ %s", v.Stars, v.Name), 100), Value: characterID(n), Description: fmt.Sprintf("%d sức mạnh · %s %d · %s %d", v.Power, spec.Main, p.Attributes[n][spec.Main], spec.Secondary, p.Attributes[n][spec.Secondary])})
		}
		rows = append(rows, discordgo.ActionsRow{Components: []discordgo.MessageComponent{menu}})
		if pages > 1 {
			rows = append(rows, discordgo.ActionsRow{Components: []discordgo.MessageComponent{control("team", "Trang trước", max(0, pg-1), draft, pg == 0), control("team", "Trang sau", pg+1, draft, pg+1 >= pages)}})
		}
		e.Footer = &discordgo.MessageEmbedFooter{Text: fmt.Sprintf("Trang %d/%d · Lưu đội hình miễn phí · Mỗi nhân vật chỉ chạy một chặng", pg+1, pages)}
	}
	if stage > 0 {
		actions = append(actions, control("team", "Chọn lại chặng trước", 0, draftID(selected[:stage-1]), false))
	}
	if stage == 0 && r.I.GuildID != "" {
		actions = append(actions, control("league", "Giải tuần", 0, "current", false))
	}
	actions = append(actions, control("home", "Về bảng cá nhân", 0, "all", false))
	rows = append(rows, discordgo.ActionsRow{Components: actions})
	_, err = r.Reply("", e, rows)
	return err
}
