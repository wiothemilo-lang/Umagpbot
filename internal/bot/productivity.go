package bot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func (b *Bot) productivity(r *Request, name string) error {
	expires := time.Now().Add(panelLifetime).Unix()
	switch name {
	case "uma-home":
		return b.home(r, "")
	case "uma-help":
		return b.help(r, "start", 0, expires)
	case "uma-cooldowns":
		return b.cooldowns(r)
	case "uma-collection-list":
		return b.collectionList(r, r.String("bo_loc", "all"), 0, expires)
	case "uma-claim-all":
		reward, count, err := b.Game.ClaimAll(r.Ctx, r.Key(), r.User.ID)
		if err != nil {
			return err
		}
		return b.home(r, fmt.Sprintf("Đã nhận %d thưởng nhiệm vụ: +%d Carats.", count, reward))
	case "uma-goal":
		if r.options["carats"] != nil {
			if err := b.Game.SetGoal(r.Ctx, r.Key(), r.User.ID, r.Int("carats", -1)); err != nil {
				return err
			}
		}
		p, err := b.Store.User(r.Ctx, r.User.ID)
		if err != nil {
			return err
		}
		return r.Embed("Mục tiêu tiết kiệm", goalText(p))
	case "uma-search":
		query := strings.TrimSpace(r.String("tu_khoa", ""))
		if query == "" || len([]rune(query)) > 60 {
			return errors.New("nhập một phần tên dài 1–60 ký tự, ví dụ /uma-search tu_khoa:Gold")
		}
		p, err := b.Store.User(r.Ctx, r.User.ID)
		if err != nil {
			return err
		}
		owned := make(map[string]bool, len(p.Owned))
		for _, n := range p.Owned {
			owned[n] = true
		}
		var lines []string
		for _, n := range b.Uma.All() {
			if !strings.Contains(strings.ToLower(n), strings.ToLower(query)) {
				continue
			}
			status := "chưa sở hữu"
			if owned[n] {
				status = fmt.Sprintf("đã sở hữu · hiện %d★ · %d mảnh", p.Stars(n), p.Shards[n])
			}
			lines = append(lines, fmt.Sprintf("%d★ **%s** · %s", domain.BaseStars(n), plain(n), status))
		}
		if len(lines) == 0 {
			return r.Embed("Chưa tìm thấy nhân vật", "Thử một phần tên tiếng Anh ngắn hơn. Danh sách tìm kiếm dùng pool hiện tại của bot.")
		}
		return r.Embed(fmt.Sprintf("Tìm thấy %d nhân vật", len(lines)), strings.Join(lines, "\n")+"\n\nDùng /uma-profile ten_nhan_vat:<tên> để xem hồ sơ.")
	case "remind-edit":
		minutes, body := r.Int("phut", 0), strings.TrimSpace(r.String("noi_dung", ""))
		var newMinutes *int64
		var newBody *string
		if r.options["phut"] != nil {
			newMinutes = &minutes
		}
		if r.options["noi_dung"] != nil {
			newBody = &body
		}
		s, err := b.editReminder(r.Ctx, r.Key(), r.User.ID, r.String("ma", ""), newMinutes, newBody)
		if err != nil {
			return err
		}
		return r.Embed("Đã cập nhật nhắc việc", fmt.Sprintf("Mã `%s` · Nhắc <t:%d:R>.\nXem nội dung trong /reminders. Bot sẽ gửi qua DM.", s.ID, s.Expires))
	case "poll-close", "poll-retract":
		s, err := b.managePoll(r.Ctx, r.Key(), r.User.ID, r.I.GuildID, r.I.ChannelID, r.String("ma", ""), name == "poll-close", isAdmin(r.I))
		if err != nil {
			return err
		}
		if err := b.updateSessionMessage(r.Ctx, s); err != nil {
			status := "Đã rút phiếu của bạn"
			if name == "poll-close" {
				status = "Đã đóng bình chọn"
			}
			return r.Text(status + " trong dữ liệu. Chưa cập nhật được tin gốc; dùng /poll-results để kiểm tra.")
		}
		if name == "poll-close" {
			return r.Text("Đã đóng bình chọn. Kết quả được giữ ở tin gốc.")
		}
		return r.Text("Đã rút phiếu của bạn. Bạn có thể bình chọn lại khi poll còn mở.")
	}
	return errors.New("lệnh chưa có bộ xử lý")
}

func (b *Bot) editReminder(ctx context.Context, key, owner, id string, minutes *int64, body *string) (s domain.Session, err error) {
	if minutes == nil && body == nil {
		return s, errors.New("cần thời gian hoặc nội dung mới để sửa nhắc việc")
	}
	if minutes != nil && (*minutes < 1 || *minutes > 43200) {
		return s, errors.New("thời gian phải từ 1 đến 43.200 phút")
	}
	if body != nil && (strings.TrimSpace(*body) == "" || len([]rune(*body)) > 500) {
		return s, errors.New("nội dung phải dài 1–500 ký tự")
	}
	err = b.Store.Transact(ctx, key, func(t *store.Tx) error {
		var e error
		s, e = t.Session(id)
		if e != nil {
			return e
		}
		if s.Kind != "reminder" || s.Owner != owner {
			return errors.New("chỉ sửa được nhắc việc của bạn")
		}
		if s.State != "active" || s.Expires <= time.Now().Unix() {
			return errors.New("nhắc việc đã đến hạn hoặc đang gửi; hãy tạo nhắc mới bằng /remind")
		}
		p, e := store.Decode[Reminder](s.Payload)
		if e != nil {
			return e
		}
		if minutes != nil {
			s.Expires = time.Now().Add(time.Duration(*minutes) * time.Minute).Unix()
		}
		if body != nil {
			p.Text = strings.TrimSpace(*body)
		}
		p.Attempts = 0
		s.Payload = store.Encode(p)
		return t.SaveSession(s)
	})
	return
}

func (b *Bot) managePoll(ctx context.Context, key, user, guild, channel, id string, closePoll, admin bool) (s domain.Session, err error) {
	err = b.Store.Transact(ctx, key, func(t *store.Tx) error {
		var e error
		s, e = t.Session(id)
		if e != nil {
			return e
		}
		if s.Kind != "poll" || guild == "" || s.Guild != guild || s.Channel != channel {
			return errors.New("thao tác trong đúng kênh đã tạo bình chọn")
		}
		if s.State != "active" || time.Now().Unix() >= s.Expires {
			return errors.New("bình chọn đã kết thúc")
		}
		if closePoll {
			if s.Owner != user && !admin {
				return errors.New("chỉ người tạo hoặc quản trị viên được đóng bình chọn")
			}
			s.State, s.Expires = "closed", time.Now().Unix()
		} else {
			p, e := store.Decode[Poll](s.Payload)
			if e != nil {
				return e
			}
			if _, ok := p.Votes[user]; !ok {
				return errors.New("bạn chưa bỏ phiếu trong bình chọn này")
			}
			delete(p.Votes, user)
			s.Payload = store.Encode(p)
		}
		return t.SaveSession(s)
	})
	return
}
