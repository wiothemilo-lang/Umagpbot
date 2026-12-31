package bot

import (
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/game"
)

const panelLifetime = 15 * time.Minute
const pageSize = 8

// Fixed locks serialize updates to the same message without retaining message IDs.
func (b *Bot) messageLock(id string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return &b.uiLocks[h.Sum32()%uint32(len(b.uiLocks))]
}

type panelState struct {
	owner, view, filter string
	expires             int64
	page                int
}

func parsePanel(custom string) (panelState, error) {
	p := strings.Split(custom, ":")
	if len(p) != 6 || p[0] != "panel" {
		return panelState{}, errors.New("bảng không hợp lệ; mở lại /uma-home")
	}
	expires, e1 := strconv.ParseInt(p[2], 10, 64)
	page, e2 := strconv.Atoi(p[4])
	if e1 != nil || e2 != nil || page < 0 || page > 10000 {
		return panelState{}, errors.New("trang không hợp lệ; mở lại /uma-home")
	}
	return panelState{p[1], p[3], p[5], expires, page}, nil
}

func (b *Bot) validatePanel(i *discordgo.InteractionCreate, owner string) error {
	if i.Message == nil || i.Message.Author == nil || b.Session.State.User == nil || i.Message.Author.ID != b.Session.State.User.ID {
		return errors.New("bảng không thuộc bot này")
	}
	p, err := parsePanel(i.MessageComponentData().CustomID)
	if err != nil {
		return err
	}
	if p.owner != owner {
		return errors.New("bảng này của thành viên khác; mở bảng riêng bằng /uma-home")
	}
	now := time.Now().Unix()
	if p.expires <= now || p.expires > now+int64(panelLifetime.Seconds())+5 {
		return errors.New("bảng đã hết hạn; mở lại /uma-home")
	}
	return nil
}

func panelID(owner, view string, page int, filter string, expires int64) string {
	return fmt.Sprintf("panel:%s:%d:%s:%d:%s", owner, expires, view, page, filter)
}

func panelButton(owner, view, label string, page int, filter string, expires int64, disabled bool) discordgo.Button {
	return discordgo.Button{Label: label, Style: discordgo.SecondaryButton, CustomID: panelID(owner, view, page, filter, expires), Disabled: disabled}
}

func (b *Bot) panelComponent(r *Request) error {
	if err := b.validatePanel(r.I, r.User.ID); err != nil {
		return err
	}
	p, err := parsePanel(r.I.MessageComponentData().CustomID)
	if err != nil {
		return err
	}
	lock := b.messageLock(r.I.Message.ID)
	lock.Lock()
	defer lock.Unlock()
	if time.Now().Unix() >= p.expires {
		return errors.New("bảng đã hết hạn; mở lại /uma-home")
	}
	switch p.view {
	case "team", "pick", "save":
		return b.teamAction(r, p)
	case "league":
		return b.leaguePanel(r, p.filter == "previous", p.expires)
	case "webhelp":
		return b.help(r, "web", 0, p.expires)
	case "home":
		return b.home(r, "")
	case "pity":
		return b.pityPanel(r, p.expires)
	case "runner", "raise", "focus", "practice":
		return b.characterAction(r, p)
	case "cooldowns":
		return b.cooldowns(r)
	case "collection", "collection-filter":
		values := r.I.MessageComponentData().Values
		if len(values) == 1 {
			p.filter, p.page = values[0], 0
		}
		return b.collectionList(r, p.filter, p.page, p.expires)
	case "help", "help-group":
		values := r.I.MessageComponentData().Values
		if len(values) == 1 {
			p.filter, p.page = values[0], 0
		}
		return b.help(r, p.filter, p.page, p.expires)
	case "daily":
		_, err = b.Game.Daily(r.Ctx, r.Key(), r.User.ID)
		if err == nil {
			return b.home(r, "Đã điểm danh: +3.000 Carats.")
		}
	case "work":
		var reward int64
		_, reward, err = b.Game.Work(r.Ctx, r.Key(), r.User.ID)
		if err == nil {
			return b.home(r, fmt.Sprintf("Đã làm việc: +%d Carats.", reward))
		}
	case "claim":
		var reward int64
		var count int
		reward, count, err = b.Game.ClaimAll(r.Ctx, r.Key(), r.User.ID)
		if err == nil {
			return b.home(r, fmt.Sprintf("Đã nhận %d thưởng nhiệm vụ: +%d Carats.", count, reward))
		}
	default:
		return errors.New("thao tác không hợp lệ; mở lại /uma-home")
	}
	if err != nil {
		return b.home(r, "Chưa hoàn tất: "+safeMessage(err))
	}
	return nil
}

func nextDay(now time.Time) time.Time {
	n := now.In(domain.VN)
	return time.Date(n.Year(), n.Month(), n.Day()+1, 0, 0, 0, 0, domain.VN)
}

func readyAt(ready bool, when int64) string {
	if ready {
		return "Sẵn sàng"
	}
	return fmt.Sprintf("<t:%d:R>", when)
}

func claimable(p domain.Profile) (int, int64) {
	var count int
	var reward int64
	for _, q := range domain.Quests {
		if !p.Claimed[q.ID] && p.Quest[q.Counter] >= q.Goal {
			count++
			reward += q.Reward
		}
	}
	return count, reward
}

func goalText(p domain.Profile) string {
	if p.SavingsGoal == 0 {
		return "Chưa đặt mục tiêu. Dùng /uma-goal carats:<số lượng>."
	}
	percent := min(100.0, float64(p.Carats)*100/float64(p.SavingsGoal))
	return fmt.Sprintf("%s / %s Carats · %.0f%%\nCòn thiếu %s Carats. Mục tiêu chỉ để theo dõi, số dư vẫn dùng được.", amountText(p.Carats), amountText(p.SavingsGoal), percent, amountText(max(int64(0), p.SavingsGoal-p.Carats)))
}

func amountText(value int64) string {
	s := strconv.FormatInt(value, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}

func (b *Bot) home(r *Request, notice string) error {
	p, err := b.Store.User(r.Ctx, r.User.ID)
	if err != nil {
		return err
	}
	now := b.Game.Now()
	p.Progress(now, "", 0)
	count, reward := claimable(p)
	dailyReady := p.LastDaily != domain.Date(now)
	workReady := now.Unix() >= p.LastWork+4*3600
	upgrades := 0
	for _, n := range p.Owned {
		if p.CanUpgrade(n) {
			upgrades++
		}
	}
	e := embed("Trạm huấn luyện của bạn", "Điểm danh, làm việc và nhận thưởng ngay tại đây.")
	if notice != "" {
		e.Description = domain.ClipUTF16(notice, 1000)
	}
	e.Fields = []*discordgo.MessageEmbedField{
		{Name: "Ví Carats", Value: fmt.Sprintf("**%s** Carats\n%s lượt Scout có thể dùng", amountText(p.Carats), amountText(p.Carats/150)), Inline: true},
		{Name: "Bộ sưu tập", Value: fmt.Sprintf("**%d** nhân vật · %d có thể nâng sao\n%s", len(p.Owned), upgrades, game.Title(p)), Inline: true},
		{Name: "Bảo đảm 3★", Value: pityText(p)},
		{Name: "Hôm nay", Value: fmt.Sprintf("Điểm danh: %s\nCông việc: %s\nHuấn luyện: %s\nThưởng chờ nhận: %d nhiệm vụ · %d Carats", readyAt(dailyReady, nextDay(now).Unix()), readyAt(workReady, p.LastWork+4*3600), readyAt(p.LastTrain != domain.Date(now), nextDay(now).Unix()), count, reward)},
		{Name: "Mục tiêu tiết kiệm", Value: goalText(p)},
	}
	e.Footer = &discordgo.MessageEmbedFooter{Text: "Chỉ bạn thấy bảng này · Lịch ngày theo UTC+7 · Nút dùng trong 15 phút"}
	expires := time.Now().Add(panelLifetime).Unix()
	daily := panelButton(r.User.ID, "daily", "Điểm danh +3.000", 0, "all", expires, !dailyReady)
	daily.Style = discordgo.SuccessButton
	claim := panelButton(r.User.ID, "claim", "Nhận mọi thưởng", 0, "all", expires, count == 0)
	claim.Style = discordgo.PrimaryButton
	components := []discordgo.MessageComponent{
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{daily, panelButton(r.User.ID, "work", "Làm việc", 0, "all", expires, !workReady), claim}},
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{panelButton(r.User.ID, "collection", "Bộ sưu tập", 0, "all", expires, false), panelButton(r.User.ID, "collection", "Mảnh nhân vật", 0, "shards", expires, false), panelButton(r.User.ID, "pity", "Bảo đảm 3★", 0, "all", expires, false)}},
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{panelButton(r.User.ID, "team", "Đội hình", 0, "start", expires, false), panelButton(r.User.ID, "league", "Giải tuần", 0, "current", expires, r.I.GuildID == ""), panelButton(r.User.ID, "webhelp", "Cách tìm trên web", 0, "web", expires, false)}},
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{panelButton(r.User.ID, "cooldowns", "Lịch hồi lượt", 0, "all", expires, false), panelButton(r.User.ID, "help", "Trợ giúp", 0, "start", expires, false), panelButton(r.User.ID, "home", "Làm mới", 0, "all", expires, false)}},
	}
	_, err = r.Reply("", e, components)
	return err
}

func (b *Bot) cooldowns(r *Request) error {
	p, err := b.Store.User(r.Ctx, r.User.ID)
	if err != nil {
		return err
	}
	now := b.Game.Now()
	e := embed("Lịch hồi lượt", fmt.Sprintf("**Điểm danh** · %s\nNhận 3.000 Carats mỗi ngày.\n\n**Công việc** · %s\nNhận 400–800 Carats mỗi 4 giờ.\n\n**Huấn luyện** · %s\nMột lượt/ngày, chi phí 100 Carats; cần sở hữu nhân vật.", readyAt(p.LastDaily != domain.Date(now), nextDay(now).Unix()), readyAt(now.Unix() >= p.LastWork+4*3600, p.LastWork+4*3600), readyAt(p.LastTrain != domain.Date(now), nextDay(now).Unix())))
	e.Footer = &discordgo.MessageEmbedFooter{Text: "Ngày mới bắt đầu lúc 00:00 UTC+7 · Làm mới để cập nhật trạng thái"}
	expires := time.Now().Add(panelLifetime).Unix()
	_, err = r.Reply("", e, []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{panelButton(r.User.ID, "home", "Về bảng cá nhân", 0, "all", expires, false), panelButton(r.User.ID, "cooldowns", "Làm mới", 0, "all", expires, false)}}})
	return err
}

var collectionFilters = []struct{ value, label string }{
	{"all", "Tất cả nhân vật"}, {"1", "Nhân vật 1★"}, {"2", "Nhân vật 2★"}, {"3", "Nhân vật 3★"},
	{"4", "Nhân vật 4★"}, {"5", "Nhân vật 5★"}, {"favorite", "Nhân vật yêu thích"},
	{"shards", "Có mảnh nhân vật"}, {"upgrade", "Đủ mảnh nâng sao"},
}

func validCollectionFilter(filter string) bool {
	for _, f := range collectionFilters {
		if f.value == filter {
			return true
		}
	}
	return false
}

func collectionNames(p domain.Profile, filter string) ([]string, error) {
	if !validCollectionFilter(filter) {
		return nil, errors.New("bộ lọc không hợp lệ")
	}
	names := make([]string, 0, len(p.Owned))
	for _, name := range p.Owned {
		if filter == "all" || filter == strconv.Itoa(p.Stars(name)) ||
			filter == "favorite" && slices.Contains(p.Favorites, name) ||
			filter == "shards" && p.Shards[name] > 0 ||
			filter == "upgrade" && p.CanUpgrade(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

func pageRange(length, page int) (int, int, int, int) {
	pages := max(1, (length+pageSize-1)/pageSize)
	page = min(max(0, page), pages-1)
	start := page * pageSize
	return start, min(length, start+pageSize), page, pages
}

func pager(owner, view, filter string, page, pages int, expires int64) discordgo.ActionsRow {
	return discordgo.ActionsRow{Components: []discordgo.MessageComponent{
		panelButton(owner, view, "Trang trước", max(0, page-1), filter, expires, page == 0),
		panelButton(owner, view, "Trang sau", page+1, filter, expires, page+1 >= pages),
		panelButton(owner, "home", "Về bảng cá nhân", 0, "all", expires, false),
	}}
}

func (b *Bot) collectionList(r *Request, filter string, page int, expires int64) error {
	p, err := b.Store.User(r.Ctx, r.User.ID)
	if err != nil {
		return err
	}
	names, err := collectionNames(p, filter)
	if err != nil {
		return err
	}
	start, end, page, pages := pageRange(len(names), page)
	lines := []string{}
	characters := []discordgo.SelectMenuOption{}
	for _, name := range names[start:end] {
		progress := shardText(p, name)
		lines = append(lines, fmt.Sprintf("**%d★ %s** · %d điểm · %s", p.Stars(name), plain(name), p.Training[name], progress))
		characters = append(characters, discordgo.SelectMenuOption{Label: domain.ClipUTF16(fmt.Sprintf("%d★ %s", p.Stars(name), name), 100), Value: characterID(name), Description: domain.ClipUTF16(progress, 100)})
	}
	if len(lines) == 0 {
		switch filter {
		case "shards", "upgrade":
			lines = append(lines, "Chưa có nhân vật phù hợp. Mỗi lần Scout trùng 1★, 2★ hoặc 3★, bạn nhận lần lượt 1, 3 hoặc 10 mảnh của nhân vật đó. Chọn **Tất cả nhân vật** để xem tiến độ.")
		default:
			lines = append(lines, "Chưa có nhân vật trong nhóm này. Đổi bộ lọc hoặc dùng /uma-gacha để Scout.")
		}
	}
	e := embed("Bộ sưu tập của bạn", strings.Join(lines, "\n"))
	if filter == "shards" {
		e.Title = "Mảnh nhân vật của bạn"
	}
	if filter == "upgrade" {
		e.Title = "Nhân vật đủ mảnh nâng sao"
	}
	e.Footer = &discordgo.MessageEmbedFooter{Text: fmt.Sprintf("%d nhân vật phù hợp · %d nhân vật sở hữu · Trang %d/%d", len(names), len(p.Owned), page+1, pages)}
	opts := []discordgo.SelectMenuOption{}
	for _, item := range collectionFilters {
		opts = append(opts, discordgo.SelectMenuOption{Label: item.label, Value: item.value, Default: filter == item.value})
	}
	rows := []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.SelectMenu{CustomID: panelID(r.User.ID, "collection-filter", 0, filter, expires), Placeholder: "Lọc bộ sưu tập", Options: opts}}}}
	if len(characters) > 0 {
		rows = append(rows, discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.SelectMenu{CustomID: panelID(r.User.ID, "runner", page, filter, expires), Placeholder: "Chọn nhân vật để tập luyện hoặc nâng sao", Options: characters}}})
	}
	rows = append(rows, pager(r.User.ID, "collection", filter, page, pages, expires))
	_, err = r.Reply("", e, rows)
	return err
}

func plain(s string) string {
	return strings.NewReplacer("\\", "\\\\", "*", "\\*", "_", "\\_", "`", "\\`", "~", "\\~", "[", "\\[", "]", "\\]", "<", "‹", ">", "›", "@", "＠").Replace(domain.Clip(s, 100))
}

func helpGroup(d Definition) string {
	n := d.Command.Name
	if d.Admin {
		return "admin"
	}
	if strings.HasPrefix(n, "news-") {
		return "news"
	}
	if slices.Contains([]string{"ask", "ask-web", "web-search", "uma-event", "uma-banner"}, n) {
		return "web"
	}
	if slices.Contains([]string{"uma-team", "uma-pvp", "uma-league"}, n) {
		return "league"
	}
	if slices.Contains([]string{"uma-profile", "uma-birthday", "uma-pool", "uma-build", "uma-skill", "uma-translate", "uma-search"}, n) {
		return "lookup"
	}
	if strings.HasPrefix(n, "poll") || strings.HasPrefix(n, "remind") || slices.Contains([]string{"feedback", "my-data", "bot-health", "my-bookmarks", "bookmark-remove"}, n) {
		return "community"
	}
	return "play"
}

func (b *Bot) help(r *Request, group string, page int, expires int64) error {
	groups := []struct{ value, label string }{{"start", "Bắt đầu"}, {"web", "Gemini và Internet"}, {"league", "Đội hình, PvP và giải tuần"}, {"play", "Hồ sơ và trò chơi"}, {"lookup", "Tra cứu nhân vật"}, {"community", "Tiện ích cộng đồng"}, {"news", "Tin tức"}}
	if isAdmin(r.I) {
		groups = append(groups, struct{ value, label string }{"admin", "Quản trị server"})
	}
	valid := false
	opts := []discordgo.SelectMenuOption{}
	for _, g := range groups {
		valid = valid || group == g.value
		opts = append(opts, discordgo.SelectMenuOption{Label: g.label, Value: g.value, Default: group == g.value})
	}
	if !valid {
		return errors.New("nhóm trợ giúp không khả dụng với quyền hiện tại")
	}
	lines := []string{}
	page, pages := max(0, page), 1
	if group == "start" {
		lines = []string{"**/uma-home** · Điểm danh, làm việc và nhận thưởng.", "**/uma-gacha** · Scout 1 hoặc 10 lượt, giá 150 Carats/lượt. Xem bảo đảm 3★ bằng /uma-pity.", "**/uma-collection-list** · Chọn nhân vật để xem 5 chỉ số. Tập một chỉ số bằng /uma-train, 100 Carats/ngày.", "**/uma-shards** · Xem mảnh từ các lượt trùng. Dùng /uma-upgrade để nâng sao.", "**/uma-goal** · Theo dõi mục tiêu tiết kiệm.", "Chọn nhóm bên dưới để xem các lệnh khác."}
		page = 0
	} else {
		for _, d := range Definitions() {
			if helpGroup(d) == group {
				lines = append(lines, "**/"+d.Command.Name+"** · "+d.Command.Description)
			}
		}
		var start, end int
		start, end, page, pages = pageRange(len(lines), page)
		lines = lines[start:end]
		if group == "web" {
			lines = append(lines, "**Thử ngay** · Gõ `/ask-web`, chọn `cau_hoi`, nhập **Banner JP nào đang mở?** rồi nhấn Enter. Để đọc một bài, chỉ điền câu hỏi và `link`.", "Chỉ gửi nội dung công khai. Khi tìm web, từ khóa hoặc một phần câu hỏi được gửi tới Mwmbl và Wikipedia. Thời điểm tra cứu khác với ngày đăng bài.")
		}
		if group == "league" {
			lines = append(lines, "Mỗi người chọn 3 nhân vật khác nhau rồi lưu đội hình. Gõ `/uma-pvp` trong server và chọn đối thủ. Họ có 2 phút để nhận lời.", "Mỗi cặp đấu một lần mỗi ngày trong server. Thắng +3, hòa +1, thua 0 điểm. Giải mới bắt đầu lúc 00:00 thứ Hai giờ Việt Nam. Không tốn Carats.")
		}
	}
	e := embed("Trợ giúp UmaGP", strings.Join(lines, "\n\n"))
	e.Footer = &discordgo.MessageEmbedFooter{Text: fmt.Sprintf("Trang %d/%d · Lệnh quản trị chỉ hiện với quản trị viên", page+1, pages)}
	_, err := r.Reply("", e, []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.SelectMenu{CustomID: panelID(r.User.ID, "help-group", 0, group, expires), Placeholder: "Chọn nhóm lệnh", Options: opts}}}, pager(r.User.ID, "help", group, page, pages, expires)})
	return err
}
