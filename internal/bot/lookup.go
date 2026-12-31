package bot

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/game"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
)

func (b *Bot) lookup(r *Request, name string) error {
	switch name {
	case "uma-pool":
		_ = b.Uma.Sync(r.Ctx, false)
		count, at, problem := b.Uma.Status()
		return r.Embed("Bể nhân vật Uma", fmt.Sprintf("Tổng %d • 3★: %d • 2★: %d • 1★: %d\nTỷ lệ thường: 3★ 3%% · 2★ 18%% · 1★ 79%%. Lượt cuối gói 10 luôn từ 2★ trở lên.\nNhận 3★ sau tối đa %d lượt. Xem tiến độ bằng /uma-pity.\nAPI có %d nhân vật • cập nhật: %s\n%s", len(b.Uma.All()), len(b.Uma.Pool()), len(domain.Pool2), len(domain.Pool1), domain.PityLimit, count, at.In(domain.VN).Format(time.RFC3339), problem))
	case "uma-birthday":
		now := time.Now().In(domain.VN)
		month, day := int(r.Int("thang", int64(now.Month()))), int(r.Int("ngay", int64(now.Day())))
		date := time.Date(2024, time.Month(month), day, 0, 0, 0, 0, domain.VN)
		if int(date.Month()) != month || date.Day() != day {
			return errors.New("ngày/tháng không hợp lệ")
		}
		chars, err := b.Uma.Birthdays(r.Ctx, month, day)
		if err != nil {
			return err
		}
		var lines []string
		for _, c := range chars {
			lines = append(lines, c.Name+" "+c.JP)
		}
		e := embed(fmt.Sprintf("Sinh nhật ngày %02d/%02d", day, month), game.List(lines))
		if len(chars) > 0 && chars[0].Image != "" {
			e.Thumbnail = &discordgo.MessageEmbedThumbnail{URL: chars[0].Image}
		}
		_, err = r.Reply("", e, nil)
		return err
	case "uma-banner":
		var lines []string
		image := ""
		success := false
		for _, path := range []string{"gacha/current", "support/current"} {
			items, err := b.Uma.Get(r.Ctx, path)
			if err != nil {
				continue
			}
			success = true
			for i, item := range items {
				if i >= 6 {
					break
				}
				lines = append(lines, fmt.Sprintf("**%s**\n%s • kết thúc: %s", remote.Pick(item, "name", "title_en", "name_en", "title", "name_jp"), path, remote.Pick(item, "end_date", "end_time", "end")))
				if image == "" {
					image = remote.ImageURL(item)
				}
			}
		}
		if !success {
			return errors.New("chưa lấy được banner từ API")
		}
		e := embed("Banner đang mở", game.List(lines))
		if image != "" {
			e.Image = &discordgo.MessageEmbedImage{URL: image}
		}
		_, err := r.Reply("", e, nil)
		return err
	case "uma-event":
		items, err := b.Uma.Get(r.Ctx, "news/en/latest/32/")
		var lines []string
		for _, item := range items {
			title := remote.Pick(item, "title", "headline", "name_en", "name")
			body := remote.Pick(item, "message", "body", "content", "summary", "text")
			if eventText(title + " " + body) {
				lines = append(lines, "**"+domain.Clip(title, 180)+"**\n"+domain.Clip(body, 350))
				if len(lines) == 6 {
					break
				}
			}
		}
		if len(lines) == 0 {
			disabled, e := b.disabled(r.Ctx)
			if e != nil {
				return e
			}
			articles, e := b.Crawler.Fetch(r.Ctx, disabled, false, true)
			if e != nil && err != nil {
				return e
			}
			for _, a := range articles {
				if eventText(a.Title + " " + a.Body) {
					lines = append(lines, fmt.Sprintf("[%s](%s)", domain.Clip(a.Title, 180), a.URL))
					if len(lines) == 6 {
						break
					}
				}
			}
		}
		return r.Embed("Sự kiện và thông báo", game.List(lines))
	}
	if err := b.limited(r.User.ID, "ai", 10*time.Second); err != nil {
		return err
	}
	if name == "uma-translate" {
		text := r.String("van_ban", "")
		translated, err := b.AI.Translate(r.Ctx, text, "auto", "vi")
		if err != nil {
			translated += "\n\n⚠️ " + err.Error()
		}
		return r.Embed("Bản dịch JP/EN → VI", domain.Clip(translated, 3800))
	}
	if name == "uma-profile" {
		query := r.String("ten_nhan_vat", "")
		c, err := b.Uma.Find(r.Ctx, query)
		if err != nil {
			return err
		}
		description := fmt.Sprintf("**%s** %s\n", c.Name, c.JP)
		answer, e := b.AI.SharedText(r.Ctx, "Hồ sơ ngắn gọn nhân vật "+c.Name+" trong Umamusume: sở trường, tính cách, một fun fact. Dưới 1.500 ký tự. Không bịa dữ liệu.")
		if e == nil {
			description += answer
		} else {
			for _, key := range []string{"birthday", "height", "weight", "voice", "slogan"} {
				if v := remote.Pick(c.Raw, key); v != "" {
					description += "\n" + key + ": " + v
				}
			}
			description += "\nAI: " + e.Error()
		}
		e2 := embed("Hồ sơ Uma: "+c.Name, description)
		if c.Image != "" {
			e2.Thumbnail = &discordgo.MessageEmbedThumbnail{URL: c.Image}
		}
		_, err = r.Reply("", e2, nil)
		return err
	}
	prompt, title := "", "UmaGP AI"
	switch name {
	case "ask":
		prompt = r.String("cau_hoi", "")
		title = prompt
	case "uma-build":
		title = "Hướng dẫn build " + r.String("ten_nhan_vat", "")
		prompt = title + " trong Umamusume, cự ly " + r.String("cu_ly", "phù hợp nhất") + ". Nêu chiến thuật, ưu tiên chỉ số tham khảo, khung support deck và mẹo. Ghi rõ nội dung cần kiểm chứng theo phiên bản."
	case "uma-skill":
		title = "Kỹ năng " + r.String("ten_skill", "")
		prompt = "Giải thích " + title + " trong Umamusume: loại, hiệu ứng, điều kiện kích hoạt, chiến thuật phù hợp; không bịa thông số."
	default:
		return errors.New("lệnh tra cứu không hợp lệ")
	}
	answer, err := b.AI.UserText(r.Ctx, domain.Clip(prompt, 3000)+"\nTrả lời dưới 1.800 ký tự.")
	if err != nil {
		return err
	}
	return r.Embed(title, answer)
}
func eventText(s string) bool {
	low := strings.ToLower(s)
	for _, key := range []string{"event", "champions meeting", "story event", "campaign", "login bonus", "legend race", "cup", "anniversary", "festival", "challenge", "mission", "showcase", "limited", "release", "update", "maintenance"} {
		if strings.Contains(low, key) {
			return true
		}
	}
	return false
}
