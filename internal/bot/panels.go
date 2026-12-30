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
	switch p.view {
	case "home":
		return b.home(r, "")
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
	e := embed("Trạm huấn luyện của bạn", "Điểm danh, làm việc và nhận thưởng ngay tại đây.")
	if notice != "" {
		e.Description = domain.ClipUTF16(notice, 1000)
	}
	e.Fields = []*discordgo.MessageEmbedField{
		{Name: "Ví Carats", Value: fmt.Sprintf("**%s** Carats\n%s lượt Scout có thể dùng", amountText(p.Carats), amountText(p.Carats/150)), Inline: true},
		{Name: "Bộ sưu tập", Value: fmt.Sprintf("**%d** nhân vật\n%s", len(p.Owned), game.Title(p)), Inline: true},
		{Name: "Hôm nay", Value: fmt.Sprintf("Điểm danh: %s\nCông việc: %s\nThưởng chờ nhận: %d nhiệm vụ · %d Carats", readyAt(dailyReady, nextDay(now).Unix()), readyAt(workReady, p.LastWork+4*3600), count, reward)},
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
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{panelButton(r.User.ID, "collection", "Bộ sưu tập", 0, "all", expires, false), panelButton(r.User.ID, "cooldowns", "Lịch hồi lượt", 0, "all", expires, false), panelButton(r.User.ID, "help", "Trợ giúp", 0, "start", expires, false), panelButton(r.User.ID, "home", "Làm mới", 0, "all", expires, false)}},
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

func characterStars(name string) int {
	if slices.Contains(domain.Pool1, name) {
		return 1
	}
	if slices.Contains(domain.Pool2, name) {
		return 2
	}
	return 3
}

func collectionNames(p domain.Profile, filter string) ([]string, error) {
	if !slices.Contains([]string{"all", "1", "2", "3", "favorite"}, filter) {
		return nil, errors.New("bộ lọc không hợp lệ")
	}
	names := make([]string, 0, len(p.Owned))
	for _, name := range p.Owned {
		if filter == "all" || filter == strconv.Itoa(characterStars(name)) || filter == "favorite" && slices.Contains(p.Favorites, name) {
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
	for _, name := range names[start:end] {
		lines = append(lines, fmt.Sprintf("**%d★ %s** · %d điểm huấn luyện", characterStars(name), plain(name), p.Training[name]))
	}
	if len(lines) == 0 {
		lines = append(lines, "Chưa có nhân vật trong nhóm này. Đổi bộ lọc hoặc dùng /uma-gacha để Scout.")
	}
	e := embed("Bộ sưu tập của bạn", strings.Join(lines, "\n"))
	e.Footer = &discordgo.MessageEmbedFooter{Text: fmt.Sprintf("%d nhân vật phù hợp · %d nhân vật sở hữu · Trang %d/%d", len(names), len(p.Owned), page+1, pages)}
	opts := []discordgo.SelectMenuOption{}
	for _, item := range []struct{ value, label string }{{"all", "Tất cả nhân vật"}, {"1", "Nhân vật 1★"}, {"2", "Nhân vật 2★"}, {"3", "Nhân vật 3★"}, {"favorite", "Nhân vật yêu thích"}} {
		opts = append(opts, discordgo.SelectMenuOption{Label: item.label, Value: item.value, Default: filter == item.value})
	}
	_, err = r.Reply("", e, []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.SelectMenu{CustomID: panelID(r.User.ID, "collection-filter", 0, filter, expires), Placeholder: "Lọc bộ sưu tập", Options: opts}}}, pager(r.User.ID, "collection", filter, page, pages, expires)})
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
	if slices.Contains([]string{"ask", "uma-profile", "uma-banner", "uma-event", "uma-birthday", "uma-pool", "uma-build", "uma-skill", "uma-translate", "uma-search"}, n) {
		return "lookup"
	}
	if strings.HasPrefix(n, "poll") || strings.HasPrefix(n, "remind") || slices.Contains([]string{"feedback", "my-data", "bot-health", "my-bookmarks", "bookmark-remove"}, n) {
		return "community"
	}
	return "play"
}

func (b *Bot) help(r *Request, group string, page int, expires int64) error {
	groups := []struct{ value, label string }{{"start", "Bắt đầu"}, {"play", "Hồ sơ và trò chơi"}, {"lookup", "Tra cứu nhân vật"}, {"community", "Tiện ích cộng đồng"}, {"news", "Tin tức"}}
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
		lines = []string{"**/uma-home** · Điểm danh, làm việc và nhận thưởng trong một bảng.", "**/uma-gacha** · Scout 1 hoặc 10 lượt, giá 150 Carats/lượt.", "**/uma-collection-list** · Duyệt nhân vật theo độ hiếm.", "**/uma-goal** · Theo dõi mục tiêu tiết kiệm.", "\nChọn nhóm bên dưới để xem lệnh và mô tả. Các thao tác chi Carats luôn hiển thị giá."}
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
	}
	e := embed("Trợ giúp UmaGP", strings.Join(lines, "\n\n"))
	e.Footer = &discordgo.MessageEmbedFooter{Text: fmt.Sprintf("Trang %d/%d · Lệnh quản trị chỉ hiện với quản trị viên", page+1, pages)}
	_, err := r.Reply("", e, []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.SelectMenu{CustomID: panelID(r.User.ID, "help-group", 0, group, expires), Placeholder: "Chọn nhóm lệnh", Options: opts}}}, pager(r.User.ID, "help", group, page, pages, expires)})
	return err
}
