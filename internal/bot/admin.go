package bot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func (b *Bot) admin(r *Request, name string) error {
	if !isAdmin(r.I) {
		return errors.New("lệnh này chỉ dành cho quản trị viên")
	}
	switch name {
	case "admin-sync-pool":
		if err := b.Uma.Sync(r.Ctx, true); err != nil {
			return err
		}
		b.logAdmin(r, "Đồng bộ pool", "Đồng bộ Umapyoi hoàn tất")
		return r.Text(fmt.Sprintf("Đã đồng bộ. Tổng %d nhân vật trong pool.", len(b.Uma.All())))
	case "admin-clear":
		n := r.Int("so_luong", 0)
		if n < 1 || n > 100 {
			return errors.New("số tin phải trong 1..100")
		}
		messages, err := b.Session.ChannelMessages(r.I.ChannelID, int(n), "", "", "", discordgo.WithContext(r.Ctx))
		if err != nil {
			return err
		}
		var ids []string
		old := 0
		for _, m := range messages {
			if target := r.String("thanh_vien", ""); target != "" && (m.Author == nil || m.Author.ID != target) {
				continue
			}
			at, err := discordgo.SnowflakeTimestamp(m.ID)
			if err != nil || time.Since(at) >= 14*24*time.Hour {
				old++
				continue
			}
			ids = append(ids, m.ID)
		}
		if len(ids) == 1 {
			err = b.Session.ChannelMessageDelete(r.I.ChannelID, ids[0], discordgo.WithContext(r.Ctx))
		} else if len(ids) > 1 {
			err = b.Session.ChannelMessagesBulkDelete(r.I.ChannelID, ids, discordgo.WithContext(r.Ctx))
		}
		if err != nil {
			return err
		}
		b.logAdmin(r, "Xóa tin", fmt.Sprintf("Kênh %s: %d tin", r.I.ChannelID, len(ids)))
		return r.Text(fmt.Sprintf("Đã xóa %d tin. Bỏ qua %d tin từ 14 ngày trở lên để tuân thủ bulk delete của Discord.", len(ids), old))
	case "admin-lock", "admin-unlock":
		ch, err := b.Session.Channel(r.I.ChannelID, discordgo.WithContext(r.Ctx))
		if err != nil {
			return err
		}
		if ch.GuildID != r.I.GuildID || ch.Type != discordgo.ChannelTypeGuildText {
			return errors.New("chỉ áp dụng cho kênh văn bản trong server")
		}
		allow, deny := int64(0), int64(0)
		for _, p := range ch.PermissionOverwrites {
			if p.ID == r.I.GuildID && p.Type == discordgo.PermissionOverwriteTypeRole {
				allow, deny = p.Allow, p.Deny
			}
		}
		allow &^= discordgo.PermissionSendMessages
		deny &^= discordgo.PermissionSendMessages
		if name == "admin-lock" {
			deny |= discordgo.PermissionSendMessages
		}
		if err = b.Session.ChannelPermissionSet(ch.ID, r.I.GuildID, discordgo.PermissionOverwriteTypeRole, allow, deny, discordgo.WithContext(r.Ctx), discordgo.WithAuditLogReason(domain.Clip(r.String("ly_do", "UmaGP admin"), 200))); err != nil {
			return err
		}
		b.logAdmin(r, name, ch.ID)
		return r.Text("Đã cập nhật quyền chat của role everyone.")
	case "admin-slowmode":
		n := r.Int("giay", -1)
		if n < 0 || n > 21600 {
			return errors.New("slowmode phải trong 0..21.600 giây")
		}
		value := int(n)
		_, err := b.Session.ChannelEditComplex(r.I.ChannelID, &discordgo.ChannelEdit{RateLimitPerUser: &value}, discordgo.WithContext(r.Ctx))
		if err != nil {
			return err
		}
		b.logAdmin(r, name, fmt.Sprintf("%s: %d giây", r.I.ChannelID, n))
		return r.Text("Đã cập nhật slowmode.")
	case "admin-timeout":
		minutes := r.Int("phut", 0)
		target := r.Target()
		if target == r.User.ID || target == b.Session.State.User.ID {
			return errors.New("không timeout chính mình hoặc bot")
		}
		if minutes < 1 || minutes > 40320 {
			return errors.New("thời gian phải trong 1..40.320 phút")
		}
		until := time.Now().Add(time.Duration(minutes) * time.Minute)
		err := b.Session.GuildMemberTimeout(r.I.GuildID, target, &until, discordgo.WithContext(r.Ctx), discordgo.WithAuditLogReason(domain.Clip(r.String("ly_do", "Vi phạm nội quy server"), 200)))
		if err != nil {
			return err
		}
		b.logAdmin(r, name, target)
		return r.Text("Đã tạm cấm chat thành viên.")
	case "admin-log":
		id := r.String("kenh", "")
		if err := b.validateChannel(r.Ctx, id, r.I.GuildID); err != nil {
			return err
		}
		if err := b.Store.Set(r.Ctx, "admin_log_channel_id", id); err != nil {
			return err
		}
		return r.Text("Đã cập nhật kênh nhật ký quản trị.")
	case "admin-carats":
		amount := r.Int("so_luong", -1)
		action := r.String("hanh_dong", "")
		if amount < 0 || amount > domain.MaxBalance {
			return errors.New("số Carats ngoài giới hạn")
		}
		err := b.Store.Transact(r.Ctx, r.Key(), func(t *store.Tx) error {
			p, e := t.User(r.Target())
			if e != nil {
				return e
			}
			delta := amount
			switch action {
			case "add":
			case "remove":
				delta = -min(amount, p.Carats)
			case "set":
				delta = amount - p.Carats
			default:
				return errors.New("thao tác không hợp lệ")
			}
			if e = t.Change(r.Target(), &p, delta, "Admin "+action+" bởi "+r.User.ID); e != nil {
				return e
			}
			return t.SaveUser(r.Target(), p)
		})
		if err != nil {
			return err
		}
		b.logAdmin(r, name, fmt.Sprintf("%s %s %d", r.Target(), action, amount))
		return r.Text("Đã cập nhật số dư và ghi lịch sử giao dịch.")
	case "admin-gift-all":
		amount := r.Int("so_luong", 0)
		if amount < 1 || amount > 1_000_000_000 {
			return errors.New("quà mỗi người phải trong 1..1.000.000.000 Carats")
		}
		count := 0
		err := b.Store.Transact(r.Ctx, r.Key(), func(t *store.Tx) error {
			rows, e := t.Query("SELECT id FROM users ORDER BY id")
			if e != nil {
				return e
			}
			var ids []string
			for rows.Next() {
				var id string
				if e = rows.Scan(&id); e != nil {
					rows.Close()
					return e
				}
				ids = append(ids, id)
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				return e
			}
			for _, id := range ids {
				p, e := t.User(id)
				if e != nil {
					return e
				}
				if e = t.Change(id, &p, amount, "Quà Admin: "+domain.Clip(r.String("ly_do", "Quà UmaGP"), 200)); e != nil {
					return e
				}
				if e = t.SaveUser(id, p); e != nil {
					return e
				}
				count++
			}
			return nil
		})
		if err != nil {
			return err
		}
		b.logAdmin(r, name, fmt.Sprintf("%d người × %d Carats", count, amount))
		return r.Text(fmt.Sprintf("Đã tặng %d 💎 cho %d hồ sơ.", amount, count))
	case "admin-backup":
		dir, err := os.MkdirTemp(filepath.Dir(b.Config.DBPath), "backup-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "umagp.db")
		if err = b.Store.Backup(r.Ctx, path); err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if info.Size() > 8<<20 {
			return errors.New("backup vượt 8 MiB; dùng CLI --backup để lưu bản sao trên máy chủ")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		ch, err := b.Session.UserChannelCreate(r.User.ID, discordgo.WithContext(r.Ctx))
		if err == nil {
			_, err = b.Session.ChannelMessageSendComplex(ch.ID, &discordgo.MessageSend{Content: "Bản sao SQLite chứa dữ liệu riêng tư của bot. Bảo quản an toàn.", Files: []*discordgo.File{file("umagp-backup.db", raw)}, AllowedMentions: noMentions()}, discordgo.WithContext(r.Ctx))
		}
		if err != nil {
			_, err = r.Reply("Không gửi được DM; bản sao riêng tư đính kèm.", nil, nil, file("umagp-backup.db", raw))
		} else {
			err = r.Text("Đã gửi bản sao SQLite nhất quán qua DM.")
		}
		b.logAdmin(r, name, "Đã tạo SQLite snapshot")
		return err
	}
	return errors.New("lệnh quản trị không hợp lệ")
}
func (b *Bot) validateChannel(ctx context.Context, id, guild string) error {
	if id == "" {
		return nil
	}
	ch, err := b.Session.Channel(id, discordgo.WithContext(ctx))
	if err != nil {
		return err
	}
	if ch.GuildID != guild || ch.Type != discordgo.ChannelTypeGuildText {
		return errors.New("hãy chọn kênh văn bản trong server này")
	}
	return nil
}

type Announcement struct {
	Role string `json:"role"`
}

func (b *Bot) announceOpen(i *discordgo.InteractionCreate, user *discordgo.User, options map[string]*discordgo.ApplicationCommandInteractionDataOption) {
	if !isAdmin(i) {
		b.immediate(i, "Chỉ quản trị viên được soạn thông báo.")
		return
	}
	channel := i.ChannelID
	role := ""
	if v := options["kenh"]; v != nil {
		channel = fmt.Sprint(v.Value)
	}
	if v := options["ping_role"]; v != nil {
		role = fmt.Sprint(v.Value)
	}
	ctx, cancel := context.WithTimeout(b.ctx, 2*time.Second)
	defer cancel()
	s := domain.Session{ID: i.ID, Kind: "announce", Owner: user.ID, Guild: i.GuildID, Channel: channel, State: "active", Expires: time.Now().Add(10 * time.Minute).Unix(), Payload: store.Encode(Announcement{Role: role})}
	if err := b.Store.SaveSession(ctx, s); err != nil {
		b.immediate(i, "Không mở được form.")
		return
	}
	components := []discordgo.MessageComponent{}
	for _, field := range []struct {
		id, label           string
		paragraph, required bool
		max                 int
	}{{"title", "Tiêu đề", false, true, 200}, {"body", "Nội dung", true, true, 3500}, {"color", "Màu HEX, ví dụ #D71920", false, false, 7}, {"banner", "URL ảnh banner", false, false, 500}} {
		style := discordgo.TextInputShort
		if field.paragraph {
			style = discordgo.TextInputParagraph
		}
		components = append(components, discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.TextInput{CustomID: field.id, Label: field.label, Style: style, Required: field.required, MaxLength: field.max}}})
	}
	_ = b.Session.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{Type: discordgo.InteractionResponseModal, Data: &discordgo.InteractionResponseData{CustomID: "announce:" + s.ID, Title: "Soạn thông báo UmaGP", Components: components}})
}
func modalValues(components []discordgo.MessageComponent) map[string]string {
	out := map[string]string{}
	var walk func([]discordgo.MessageComponent)
	walk = func(items []discordgo.MessageComponent) {
		for _, c := range items {
			switch v := c.(type) {
			case *discordgo.ActionsRow:
				walk(v.Components)
			case discordgo.ActionsRow:
				walk(v.Components)
			case *discordgo.TextInput:
				out[v.CustomID] = v.Value
			case discordgo.TextInput:
				out[v.CustomID] = v.Value
			}
		}
	}
	walk(components)
	return out
}
func (b *Bot) announceSubmit(i *discordgo.InteractionCreate, user *discordgo.User) {
	if !isAdmin(i) {
		b.immediate(i, "Bạn không còn quyền quản trị để gửi thông báo.")
		return
	}
	data := i.ModalSubmitData()
	if !strings.HasPrefix(data.CustomID, "announce:") {
		b.immediate(i, "Form không hợp lệ.")
		return
	}
	if err := b.Session.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{Type: discordgo.InteractionResponseDeferredChannelMessageWithSource, Data: &discordgo.InteractionResponseData{Flags: discordgo.MessageFlagsEphemeral}}); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, 20*time.Second)
	defer cancel()
	r := &Request{B: b, I: i, Ctx: ctx, User: user, Private: true}
	s, err := b.Store.Session(ctx, strings.TrimPrefix(data.CustomID, "announce:"))
	if err != nil || s.Owner != user.ID || s.Guild != i.GuildID || s.State != "active" || s.Expires < time.Now().Unix() {
		_ = r.Text("Form đã hết hạn hoặc không thuộc bạn.")
		return
	}
	fields := modalValues(data.Components)
	title, body := strings.TrimSpace(fields["title"]), strings.TrimSpace(fields["body"])
	if title == "" || body == "" || len([]rune(title)) > 200 || len([]rune(body)) > 3500 {
		_ = r.Text("Tiêu đề hoặc nội dung không hợp lệ.")
		return
	}
	if err = b.validateChannel(ctx, s.Channel, i.GuildID); err != nil {
		_ = r.Text(err.Error())
		return
	}
	payload, err := store.Decode[Announcement](s.Payload)
	if err != nil {
		_ = r.Text("Dữ liệu form lỗi.")
		return
	}
	e := embed(title, body)
	e.Color = 0xD71920
	if value, err := strconv.ParseUint(strings.TrimPrefix(fields["color"], "#"), 16, 24); err == nil {
		e.Color = int(value)
	}
	if banner := strings.TrimSpace(fields["banner"]); banner != "" {
		if err = remote.ValidateURL(banner); err != nil {
			_ = r.Text("URL banner không hợp lệ.")
			return
		}
		e.Image = &discordgo.MessageEmbedImage{URL: banner}
	}
	err = b.Store.Transact(ctx, r.Key(), func(t *store.Tx) error {
		current, err := t.Session(s.ID)
		if err != nil {
			return err
		}
		if current.State != "active" {
			return domain.ErrDuplicate
		}
		current.State = "closed"
		return t.SaveSession(current)
	})
	if err != nil {
		_ = r.Text(err.Error())
		return
	}
	mentions := noMentions()
	content := ""
	if payload.Role != "" {
		content = "<@&" + payload.Role + ">"
		mentions.Roles = []string{payload.Role}
	}
	_, err = b.Session.ChannelMessageSendComplex(s.Channel, &discordgo.MessageSend{Content: content, Embeds: []*discordgo.MessageEmbed{e}, AllowedMentions: mentions}, discordgo.WithContext(ctx))
	if err != nil {
		_ = r.Text("Gửi thông báo thất bại; hãy mở form mới.")
		return
	}
	b.logAdmin(r, "Đăng thông báo", title)
	_ = r.Text("Đã gửi thông báo.")
}
