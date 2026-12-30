package bot

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/game"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func (b *Bot) feature(r *Request, name string) error {
	if b.defs[name].Feature > 30 {
		return b.productivity(r, name)
	}
	id := r.User.ID
	key := r.Key()
	switch name {
	case "bot-health":
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		users, err := b.Store.Count(r.Ctx)
		if err != nil {
			return err
		}
		return r.Embed("Sức khỏe UmaGP", fmt.Sprintf("Uptime: %s\nGateway: %s\nHeap Go: %.1f MiB (không phải RSS)\nHồ sơ: %d\nInteraction: %d • lỗi: %d\nĐang xử lý: %d/32\nYêu cầu Gemini: %d", time.Since(b.Started).Round(time.Second), b.Session.HeartbeatLatency().Round(time.Millisecond), float64(mem.HeapAlloc)/(1<<20), users, b.Requests.Load(), b.Failures.Load(), len(b.work), b.AI.Requests.Load()))
	case "uma-gift":
		if user := r.ResolvedUser(r.Target()); user != nil && user.Bot {
			return errors.New("không tặng Carats cho tài khoản bot")
		}
		if err := b.Game.Transfer(r.Ctx, key, id, r.Target(), r.Int("so_luong", 0)); err != nil {
			return err
		}
		return r.Text(fmt.Sprintf("Đã tặng %d 💎 Carats cho <@%s>.", r.Int("so_luong", 0), r.Target()))
	case "uma-work":
		p, reward, err := b.Game.Work(r.Ctx, key, id)
		if err != nil {
			return err
		}
		return r.Text(fmt.Sprintf("Hoàn thành công việc: +%d 💎. Số dư: %d. Làm việc lại <t:%d:R>.", reward, p.Carats, p.LastWork+4*3600))
	case "uma-buy":
		if err := b.Game.Buy(r.Ctx, key, id, r.String("vat_pham", "")); err != nil {
			return err
		}
		return r.Text("Đã mua danh hiệu. Dùng /uma-title để trang bị.")
	case "uma-title":
		if err := b.Game.Equip(r.Ctx, key, id, r.String("vat_pham", "")); err != nil {
			return err
		}
		return r.Text("Đã cập nhật danh hiệu trên hồ sơ.")
	case "uma-claim":
		reward, err := b.Game.Claim(r.Ctx, key, id, r.String("nhiem_vu", ""))
		if err != nil {
			return err
		}
		return r.Text(fmt.Sprintf("Đã nhận +%d 💎 Carats.", reward))
	case "uma-train":
		points, err := b.Game.Train(r.Ctx, key, id, r.String("ten_nhan_vat", ""))
		if err != nil {
			return err
		}
		return r.Text(fmt.Sprintf("Huấn luyện hoàn tất: +%d điểm, chi phí 100 💎. Điểm chỉ dùng cho bảng xếp hạng huấn luyện.", points))
	case "uma-train-rank":
		return b.rank(r, "training_points", "Bảng xếp hạng huấn luyện")
	case "bookmark-remove":
		if err := b.Game.RemoveBookmark(r.Ctx, key, id, int(r.Int("so_thu_tu", 0))); err != nil {
			return err
		}
		return r.Text("Đã xóa bookmark.")
	case "remind":
		return b.createReminder(r)
	case "reminders":
		items, err := b.Store.Sessions(r.Ctx, id, "reminder", false)
		if err != nil {
			return err
		}
		lines := []string{}
		for _, s := range items {
			payload, err := store.Decode[Reminder](s.Payload)
			if err != nil {
				return err
			}
			lines = append(lines, fmt.Sprintf("`%s` • <t:%d:R> • %s", s.ID, s.Expires, domain.Clip(payload.Text, 100)))
		}
		return r.Embed("Nhắc việc đang chờ", game.List(lines))
	case "remind-cancel":
		err := b.Store.Transact(r.Ctx, key, func(t *store.Tx) error {
			s, e := t.Session(r.String("ma", ""))
			if e != nil {
				return e
			}
			if s.Kind != "reminder" || s.Owner != id {
				return errors.New("chỉ hủy được nhắc việc của bạn")
			}
			if s.State != "active" {
				return errors.New("nhắc việc đã kết thúc")
			}
			s.State = "cancelled"
			return t.SaveSession(s)
		})
		if err != nil {
			return err
		}
		return r.Text("Đã hủy nhắc việc.")
	case "poll":
		return b.createPoll(r)
	case "poll-results":
		s, err := b.Store.Session(r.Ctx, r.String("ma", ""))
		if err != nil {
			return err
		}
		if s.Kind != "poll" || s.Guild != r.I.GuildID || s.Channel != r.I.ChannelID {
			return errors.New("xem kết quả trong đúng kênh đã tạo bình chọn")
		}
		p, err := store.Decode[Poll](s.Payload)
		if err != nil {
			return err
		}
		return r.Embed(p.Question, pollSummary(p, s))
	case "feedback":
		if r.I.GuildID == "" {
			return errors.New("gửi góp ý trong server")
		}
		body := strings.TrimSpace(r.String("noi_dung", ""))
		if body == "" || len([]rune(body)) > 1000 {
			return errors.New("góp ý phải dài 1–1.000 ký tự")
		}
		if err := b.limited(id, "feedback", time.Minute); err != nil {
			return err
		}
		err := b.Store.Transact(r.Ctx, key, func(t *store.Tx) error {
			_, e := t.Exec("INSERT INTO feedback(user_id,guild,body,at) VALUES(?,?,?,?)", id, r.I.GuildID, body, time.Now().Unix())
			return e
		})
		if err != nil {
			return err
		}
		return r.Text("Đã lưu góp ý riêng. Quản trị server có thể xem bằng /admin-feedback.")
	case "admin-feedback":
		rows, err := b.Store.DB.QueryContext(r.Ctx, "SELECT id,user_id,body,at FROM feedback WHERE guild=? ORDER BY id DESC LIMIT 20", r.I.GuildID)
		if err != nil {
			return err
		}
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var n, at int64
			var uid, body string
			if err = rows.Scan(&n, &uid, &body, &at); err != nil {
				return err
			}
			lines = append(lines, fmt.Sprintf("**#%d** <@%s> • <t:%d:f>\n%s", n, uid, at, domain.Clip(body, 400)))
		}
		if err = rows.Err(); err != nil {
			return err
		}
		return r.Embed("Góp ý trong server", game.List(lines))
	case "uma-history":
		entries, err := b.Store.Ledger(r.Ctx, id)
		if err != nil {
			return err
		}
		var lines []string
		for _, e := range entries {
			lines = append(lines, fmt.Sprintf("<t:%d:f> • %+d 💎 → %d • %s", e.At, e.Delta, e.Balance, e.Reason))
		}
		return r.Embed("20 giao dịch gần nhất", game.List(lines))
	case "uma-pulls":
		entries, err := b.Store.PullHistory(r.Ctx, id)
		if err != nil {
			return err
		}
		var lines []string
		for i, raw := range entries {
			var pulls []domain.Pull
			if err = json.Unmarshal(raw, &pulls); err != nil {
				return err
			}
			var names []string
			for _, p := range pulls {
				names = append(names, fmt.Sprintf("%d★ %s", p.Stars, p.Name))
			}
			lines = append(lines, fmt.Sprintf("**Đợt %d:** %s", i+1, strings.Join(names, ", ")))
		}
		return r.Embed("Lịch sử Scout", game.List(lines))
	case "my-data":
		p, err := b.Store.User(r.Ctx, id)
		if err != nil {
			return err
		}
		ledger, err := b.Store.Ledger(r.Ctx, id)
		if err != nil {
			return err
		}
		pulls, err := b.Store.PullHistory(r.Ctx, id)
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(map[string]any{"user_id": id, "profile": p, "recent_ledger": ledger, "recent_pulls": pulls, "exported_at": time.Now().UTC()}, "", "  ")
		if err != nil {
			return err
		}
		_, err = r.Reply("Hồ sơ, 20 giao dịch và 10 đợt Scout gần nhất của bạn.", nil, nil, file("my-umagp-data.json", raw))
		return err
	case "uma-favorite", "uma-wishlist":
		if query := r.String("ten_nhan_vat", ""); query != "" {
			added, err := b.Game.Favorite(r.Ctx, key, id, query, name == "uma-wishlist", b.Uma.All())
			if err != nil {
				return err
			}
			verb := "bỏ"
			if added {
				verb = "thêm"
			}
			return r.Text("Đã " + verb + " nhân vật trong danh sách.")
		}
	}
	p, err := b.Store.User(r.Ctx, id)
	if err != nil {
		return err
	}
	switch name {
	case "uma-wallet", "uma-achievements":
		p, err = b.Store.User(r.Ctx, r.Target())
		if err != nil {
			return err
		}
		if name == "uma-wallet" {
			return r.Embed("Ví Carats", fmt.Sprintf("<@%s> • **%d 💎 Carats**\nDanh hiệu: %s\nCarats chỉ dùng trong bot, không quy đổi tiền thật.", r.Target(), p.Carats, game.Title(p)))
		}
		return r.Embed("Thành tựu", game.List(p.Achievements()))
	case "uma-streak":
		streak := p.Streak
		today := domain.Date(time.Now())
		yesterday := domain.Date(time.Now().AddDate(0, 0, -1))
		if p.LastDaily != today && p.LastDaily != yesterday {
			streak = 0
		}
		return r.Embed("Chuỗi điểm danh", fmt.Sprintf("Hiện tại: %d ngày\nKỷ lục: %d ngày\nLần cuối: %s\nNgày được tính theo UTC+7.", streak, p.BestStreak, p.LastDaily))
	case "uma-favorite":
		return r.Embed("Nhân vật yêu thích", game.List(p.Favorites))
	case "uma-wishlist":
		return r.Embed("Danh sách mong muốn", game.List(p.Wishlist))
	case "uma-missing":
		var missing []string
		for _, n := range b.Uma.All() {
			if !slices.Contains(p.Owned, n) {
				missing = append(missing, n)
			}
		}
		return r.Embed(fmt.Sprintf("Còn thiếu %d nhân vật", len(missing)), game.List(missing))
	case "uma-stats":
		counts := map[int]int{}
		for _, n := range p.Owned {
			stars := 3
			if slices.Contains(domain.Pool1, n) {
				stars = 1
			} else if slices.Contains(domain.Pool2, n) {
				stars = 2
			}
			counts[stars]++
		}
		rate := 0.0
		if p.Pulls > 0 {
			rate = float64(p.SSRCount) * 100 / float64(p.Pulls)
		}
		return r.Embed("Thống kê của bạn", fmt.Sprintf("Sở hữu: %d / %d\n1★: %d • 2★: %d • 3★: %d\nScout: %d • tổng trúng 3★: %d (%.2f%%)\nQuiz đúng: %d / %d lượt quiz (điểm gồm đoán ảnh)\nHuấn luyện: %d điểm\nDanh hiệu: %s", len(p.Owned), len(b.Uma.All()), counts[1], counts[2], counts[3], p.Pulls, p.SSRCount, rate, p.QuizScore, p.QuizPlayed, p.TrainingPoints(), game.Title(p)))
	case "uma-compare":
		other, err := b.Store.User(r.Ctx, r.Target())
		if err != nil {
			return err
		}
		var shared, onlyMe, onlyThem []string
		for _, n := range p.Owned {
			if slices.Contains(other.Owned, n) {
				shared = append(shared, n)
			} else {
				onlyMe = append(onlyMe, n)
			}
		}
		for _, n := range other.Owned {
			if !slices.Contains(p.Owned, n) {
				onlyThem = append(onlyThem, n)
			}
		}
		return r.Embed("So sánh bộ sưu tập", fmt.Sprintf("Chung: %d\n%s\n\nChỉ bạn có: %d\n%s\n\nChỉ thành viên kia có: %d\n%s", len(shared), domain.Clip(game.List(shared), 900), len(onlyMe), domain.Clip(game.List(onlyMe), 900), len(onlyThem), domain.Clip(game.List(onlyThem), 900)))
	case "uma-shop":
		var lines []string
		for _, item := range domain.Shop {
			lines = append(lines, fmt.Sprintf("`%s` • %s • %d 💎", item.ID, item.Name, item.Price))
		}
		return r.Embed("Cửa hàng danh hiệu", strings.Join(lines, "\n")+"\n\nDùng /uma-buy. Danh hiệu chỉ trang trí hồ sơ.")
	case "uma-inventory":
		return r.Embed("Danh hiệu đã mua", game.List(p.Inventory)+"\nĐang trang bị: "+game.Title(p))
	case "uma-quests":
		p.Progress(time.Now(), "", 0)
		var lines []string
		for _, q := range domain.Quests {
			status := "chưa nhận"
			if p.Claimed[q.ID] {
				status = "đã nhận"
			}
			lines = append(lines, fmt.Sprintf("`%s` • %s: %d/%d • %d 💎 • %s", q.ID, q.Label, min(p.Quest[q.Counter], q.Goal), q.Goal, q.Reward, status))
		}
		return r.Embed("Nhiệm vụ hôm nay (UTC+7)", strings.Join(lines, "\n")+"\nDùng /uma-claim để nhận thưởng.")
	}
	return errors.New("lệnh chưa có bộ xử lý")
}
func (b *Bot) rank(r *Request, field, title string) error {
	rows, err := b.Store.Ranking(r.Ctx, field)
	if err != nil {
		return err
	}
	var lines []string
	for i, row := range rows {
		lines = append(lines, fmt.Sprintf("**#%d** <@%s> • %d", i+1, row.ID, row.Value))
	}
	return r.Embed(title, game.List(lines))
}
