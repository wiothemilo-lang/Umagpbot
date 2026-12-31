package bot

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/game"
	"github.com/wiothemilo-lang/Umagpbot/internal/news"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

type editedNews struct {
	Category string `json:"category"`
	VITitle  string `json:"vi_title"`
	VIBody   string `json:"vi_body"`
	ENTitle  string `json:"en_title"`
	ENBody   string `json:"en_body"`
}

// Never replay a reserved post on an ambiguous 502, or keep the scheduler
// asleep in the Discord client after a 429. The durable reservation remains
// visible in /news-status if the server did not acknowledge a message ID.
func (b *Bot) sendReserved(ctx context.Context, channel string, payload *discordgo.MessageSend) (*discordgo.Message, error) {
	msg, err := b.Session.ChannelMessageSendComplex(channel, payload, discordgo.WithContext(ctx), discordgo.WithRestRetries(0), discordgo.WithRetryOnRatelimit(false))
	if err != nil {
		return nil, err
	}
	if msg == nil || msg.ID == "" {
		return nil, errResponseUnavailable
	}
	return msg, nil
}

func (b *Bot) newsPayload(ctx context.Context, a domain.Article) (domain.Article, *discordgo.MessageEmbed, []*discordgo.File, string, error) {
	a = b.Crawler.Enrich(ctx, a)
	category, color := news.Category(a.Title, a.Body, a.Type)
	edited := editedNews{}
	badge := "Auto Translate"
	if b.Config.GeminiKey != "" {
		text, err := b.AI.Text(ctx, "Biên tập bản tin song ngữ Việt–Anh về Umamusume, giữ chính xác ý nguồn. Trả JSON với category, vi_title (<150 ký tự), vi_body (<650 ký tự), en_title (<150 ký tự), en_body (<650 ký tự). Không thêm dữ kiện. Nguồn: "+a.Source+"\nTiêu đề: "+a.Title+"\nNội dung: "+domain.Clip(a.Body, 1800), true)
		if err == nil && json.Unmarshal([]byte(remote.JSONText(text)), &edited) == nil && edited.VITitle != "" && edited.VIBody != "" && edited.ENTitle != "" && edited.ENBody != "" {
			badge = "Gemini • " + b.Config.GeminiModel
		} else {
			edited = editedNews{}
		}
	}
	if edited.VITitle == "" {
		viTitle, e1 := b.AI.TranslateFallback(ctx, a.Title, a.Lang, "vi")
		viBody, e2 := b.AI.TranslateFallback(ctx, a.Body, a.Lang, "vi")
		if e1 != nil || e2 != nil {
			badge = "Văn bản gốc / Dịch dự phòng"
		}
		enTitle, enBody := a.Title, a.Body
		if a.Lang != "en" {
			enTitle, _ = b.AI.TranslateFallback(ctx, a.Title, a.Lang, "en")
			enBody, _ = b.AI.TranslateFallback(ctx, a.Body, a.Lang, "en")
		}
		edited = editedNews{VITitle: viTitle, VIBody: viBody, ENTitle: enTitle, ENBody: enBody}
	}
	if edited.Category != "" {
		category = edited.Category
	}
	if edited.VIBody == "" {
		edited.VIBody = "Thông tin mới từ " + a.Source
	}
	if edited.ENBody == "" {
		edited.ENBody = "Latest update from " + a.Source
	}
	e := embed("["+domain.Clip(category, 45)+"] "+domain.Clip(edited.VITitle, 150), "🇻🇳 **Tiếng Việt**\n"+domain.Clip(edited.VIBody, 850)+"\n\n🇬🇧 **English**\n**"+domain.Clip(edited.ENTitle, 160)+"**\n"+domain.Clip(edited.ENBody, 850))
	e.URL = a.URL
	e.Color = color
	e.Author = &discordgo.MessageEmbedAuthor{Name: "UMAGP NEWS • " + a.Source}
	e.Footer = &discordgo.MessageEmbedFooter{Text: domain.Clip("UmaGP Newsroom • "+badge, 200)}
	if !a.Published.IsZero() {
		e.Timestamp = a.Published.UTC().Format(time.RFC3339)
	}
	image := a.Image
	if image == "" {
		image = b.Config.FallbackBanner
	}
	var files []*discordgo.File
	if image != "" && !remote.BadImage(image) {
		imageCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		raw, ct, err := b.Remote.Get(imageCtx, image, 8<<20)
		cancel()
		if err == nil && remote.IsImage(ct) {
			ext := "jpg"
			if strings.Contains(ct, "png") {
				ext = "png"
			} else if strings.Contains(ct, "webp") {
				ext = "webp"
			}
			name := "umagp_news." + ext
			files = append(files, file(name, raw))
			e.Image = &discordgo.MessageEmbedImage{URL: "attachment://" + name}
		} else {
			e.Image = &discordgo.MessageEmbedImage{URL: image}
		}
	}
	fingerprint := edited.ENTitle + " " + edited.ENBody
	a.Title = domain.Clip(edited.VITitle, 160)
	a.ENTitle = domain.Clip(edited.ENTitle, 160)
	a.Snippet = domain.Clip(edited.VIBody, 220)
	a.Category = category
	a.Date = time.Now().In(domain.VN).Format("02/01/2006 15:04")
	return a, e, files, fingerprint, nil
}
func (b *Bot) checkNews(ctx context.Context, force bool) (int, error) {
	if !b.newsMu.TryLock() {
		return 0, errors.New("đang có một lần quét tin chạy")
	}
	defer b.newsMu.Unlock()
	channel, err := b.stringSetting(ctx, "news_channel_id", b.Config.NewsChannel)
	if err != nil {
		return 0, err
	}
	if channel == "" {
		return 0, nil
	}
	disabled, err := b.disabled(ctx)
	if err != nil {
		return 0, err
	}
	articles, err := b.Crawler.Fetch(ctx, disabled, true, false)
	if err != nil {
		return 0, err
	}
	initialized, err := b.boolSetting(ctx, "initialized", false)
	if err != nil {
		return 0, err
	}
	recent, err := b.Store.Recent(ctx)
	if err != nil {
		return 0, err
	}
	deduper := news.NewDeduper(recent)
	if !initialized && !force {
		for _, a := range articles {
			if err = b.Store.RecordNews(ctx, a, a.Title+" "+a.Body, "seen", ""); err != nil {
				return 0, err
			}
		}
		return 0, b.markNewsChecked(ctx)
	}
	ping, err := b.stringSetting(ctx, "ping_role_id", b.Config.PingRole)
	if err != nil {
		return 0, err
	}
	threads, err := b.boolSetting(ctx, "auto_thread", false)
	if err != nil {
		return 0, err
	}
	posted := 0
	for _, a := range articles {
		if posted >= b.Config.MaxPosts {
			break
		}
		seen, err := b.Store.Seen(ctx, a.ID)
		if err != nil {
			return posted, err
		}
		if seen {
			continue
		}
		if deduper.Duplicate(a.Title + " " + a.Body) {
			if err = b.Store.RecordNews(ctx, a, "", "seen", ""); err != nil {
				return posted, err
			}
			continue
		}
		meta, e, files, fingerprint, err := b.newsPayload(ctx, a)
		if err != nil {
			slog.Warn("news preparation failed")
			continue
		}
		if deduper.Duplicate(fingerprint) {
			if err = b.Store.RecordNews(ctx, a, "", "seen", ""); err != nil {
				return posted, err
			}
			continue
		}
		content := ""
		mentions := noMentions()
		if ping != "" {
			content = "<@&" + ping + ">"
			mentions.Roles = []string{ping}
		}
		if a.Video != "" {
			content += "\n▶️ " + a.Video
		}
		// A durable reservation avoids re-sending an uncertain Discord request after a crash.
		// An interrupted reservation is left visible in SQLite as 'sending' for inspection.
		if err = b.Store.RecordNews(ctx, meta, "", "sending", ""); err != nil {
			return posted, err
		}
		message, err := b.sendReserved(ctx, channel, &discordgo.MessageSend{Content: content, Embeds: []*discordgo.MessageEmbed{e}, Files: files, Components: newsButtons(a.URL, 0), AllowedMentions: mentions})
		if err != nil {
			slog.Error("news send failed; reservation retained", "article_id", a.ID)
			b.warn(issueDelivery)
			// Leave the remaining articles available for the next scan.
			break
		}
		if err = b.Store.RecordNews(ctx, meta, fingerprint, "posted", message.ID); err != nil {
			b.warn(issueDelivery)
			return posted, err
		}
		deduper.Add(fingerprint)
		posted++
		if threads {
			_, _ = b.Session.MessageThreadStart(channel, message.ID, domain.Clip("💬 "+meta.Title, 85), 1440, discordgo.WithContext(ctx))
		}
		if err = remote.Wait(ctx, 2*time.Second); err != nil {
			return posted, err
		}
	}
	return posted, b.markNewsChecked(ctx)
}

func (b *Bot) markNewsChecked(ctx context.Context) error {
	return b.Store.Transact(ctx, "", func(t *store.Tx) error {
		if err := t.Set("initialized", true); err != nil {
			return err
		}
		return t.Set("last_check", time.Now().In(domain.VN).Format(time.RFC3339))
	})
}
func (b *Bot) newsCommand(r *Request, name string) error {
	switch name {
	case "news-help":
		var lines []string
		for _, d := range Definitions() {
			if d.Admin && !isAdmin(r.I) {
				continue
			}
			tag := ""
			if d.Feature > 0 {
				tag = " • mới"
			}
			lines = append(lines, "`/"+d.Command.Name+"` "+d.Command.Description+tag)
		}
		raw := []byte(strings.Join(lines, "\n"))
		_, err := r.Reply(fmt.Sprintf("%d lệnh phù hợp với quyền hiện tại trong file đính kèm.\nMở /uma-home để thao tác nhanh hoặc /uma-help để xem theo nhóm.\nTin tức: /news-search, /news-digest · Game: /daily, /uma-gacha, /uma-quiz", len(lines)), nil, nil, file("umagp-commands.txt", raw))
		return err
	case "news-channel":
		id := r.String("kenh", "")
		if err := b.validateChannel(r.Ctx, id, r.I.GuildID); err != nil {
			return err
		}
		if err := b.Store.Set(r.Ctx, "news_channel_id", id); err != nil {
			return err
		}
		b.logAdmin(r, name, id)
		return r.Text("Đã cập nhật kênh đăng tin.")
	case "news-ping":
		if err := b.Store.Set(r.Ctx, "ping_role_id", r.String("role", "")); err != nil {
			return err
		}
		b.logAdmin(r, name, r.String("role", "Tắt ping"))
		return r.Text("Đã cập nhật role ping.")
	case "news-toggle":
		id := r.String("nguon", "")
		valid := false
		for _, src := range b.Crawler.Sources {
			valid = valid || src.ID == id
		}
		state := r.String("trang_thai", "")
		if !valid || (state != "on" && state != "off") {
			return errors.New("nguồn hoặc trạng thái không hợp lệ")
		}
		err := b.Store.Transact(r.Ctx, r.Key(), func(t *store.Tx) error {
			var raw string
			var disabled []string
			err := t.Row("SELECT value FROM settings WHERE key='disabled_sources'").Scan(&raw)
			if err == nil {
				if err = json.Unmarshal([]byte(raw), &disabled); err != nil {
					return err
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			disabled = slices.DeleteFunc(disabled, func(v string) bool { return v == id })
			if state == "off" {
				disabled = append(disabled, id)
			}
			return t.Set("disabled_sources", disabled)
		})
		if err != nil {
			return err
		}
		b.logAdmin(r, name, id+" → "+state)
		return r.Text("Đã cập nhật nguồn tin.")
	case "news-settings":
		if _, ok := r.options["gio_digest"]; ok {
			if n := r.Int("gio_digest", -1); n < 0 || n > 23 {
				return errors.New("giờ digest phải trong 0..23")
			}
		}
		err := b.Store.Transact(r.Ctx, r.Key(), func(t *store.Tx) error {
			for _, key := range []string{"auto_thread", "auto_digest", "auto_birthday"} {
				if v, ok := r.options[key]; ok {
					value := fmt.Sprint(v.Value)
					if value != "on" && value != "off" {
						return errors.New("trạng thái không hợp lệ")
					}
					if err := t.Set(key, value == "on"); err != nil {
						return err
					}
				}
			}
			if _, ok := r.options["gio_digest"]; ok {
				return t.Set("digest_hour", r.Int("gio_digest", 20))
			}
			return nil
		})
		if err != nil {
			return err
		}
		b.logAdmin(r, name, "Cập nhật lịch tự động UTC+7")
		return b.showNewsSettings(r)
	case "news-sources":
		disabled, err := b.disabled(r.Ctx)
		if err != nil {
			return err
		}
		status := b.Crawler.Status()
		var lines []string
		for _, s := range b.Crawler.Sources {
			state := "bật"
			if slices.Contains(disabled, s.ID) {
				state = "tắt"
			}
			v := status[s.ID]
			lines = append(lines, fmt.Sprintf("**%s** (`%s`) • %s • %d tin\n%s", s.Name, s.ID, state, v.Count, v.Error))
		}
		return r.Embed("7 nguồn tin", strings.Join(lines, "\n"))
	case "news-status":
		channel, err := b.stringSetting(r.Ctx, "news_channel_id", b.Config.NewsChannel)
		if err != nil {
			return err
		}
		last, _ := b.stringSetting(r.Ctx, "last_check", "Chưa có")
		var sending int
		if err = b.Store.DB.QueryRowContext(r.Ctx, "SELECT COUNT(*) FROM news WHERE state='sending'").Scan(&sending); err != nil {
			return err
		}
		digest, err := b.stringSetting(r.Ctx, "digest_result", "Chưa ghi nhận")
		if err != nil {
			return err
		}
		birthday, err := b.stringSetting(r.Ctx, "birthday_result", "Chưa ghi nhận")
		if err != nil {
			return err
		}
		return r.Embed("UmaGP News • Go + SQLite", fmt.Sprintf("Kênh: %s\nQuét mỗi %s\nLần quét: %s\nTin chờ đối soát sau lỗi gửi: %d\nTổng hợp: %s\nSinh nhật: %s\nGemini model: %s\nPool: %d Uma", channel, b.Config.Poll, last, sending, digest, birthday, b.Config.GeminiModel, len(b.Uma.All())))
	case "news-check":
		n, err := b.checkNews(r.Ctx, true)
		if err != nil {
			return err
		}
		b.logAdmin(r, name, strconv.Itoa(n)+" tin")
		return r.Text(fmt.Sprintf("Đã quét và đăng %d tin mới.", n))
	case "news-search":
		q := strings.ToLower(strings.TrimSpace(r.String("tu_khoa", "")))
		if q == "" {
			return errors.New("từ khóa không được trống")
		}
		archive, err := b.Store.Archive(r.Ctx)
		if err != nil {
			return err
		}
		var lines []string
		seen := map[string]bool{}
		appendHit := func(a domain.Article) {
			if len(lines) < 6 && !seen[a.URL] && strings.Contains(strings.ToLower(a.Title+" "+a.ENTitle+" "+a.Snippet+" "+a.Body), q) {
				seen[a.URL] = true
				lines = append(lines, fmt.Sprintf("[%s](%s) • %s", domain.Clip(a.Title, 180), a.URL, a.Source))
			}
		}
		for _, a := range archive {
			appendHit(a)
		}
		if len(lines) < 6 {
			disabled, err := b.disabled(r.Ctx)
			if err != nil {
				return err
			}
			items, _ := b.Crawler.Fetch(r.Ctx, disabled, false, true)
			for _, a := range items {
				appendHit(a)
			}
		}
		return r.Embed("Kết quả tìm kiếm", game.List(lines))
	case "news-digest", "news-test":
		if err := b.limited(r.User.ID, "news", 15*time.Second); err != nil {
			return err
		}
		disabled, err := b.disabled(r.Ctx)
		if err != nil {
			return err
		}
		articles, err := b.Crawler.Fetch(r.Ctx, disabled, false, true)
		if err != nil {
			return err
		}
		if len(articles) == 0 {
			return errors.New("chưa có tin")
		}
		if name == "news-test" {
			a, e, files, _, err := b.newsPayload(r.Ctx, articles[0])
			if err != nil {
				return err
			}
			_, err = r.Reply("", e, newsButtons(a.URL, 0), files...)
			return err
		}
		summary, err := b.digest(r.Ctx, articles)
		if err != nil {
			return err
		}
		return r.Embed("Bản tin tổng hợp", summary)
	}
	return errors.New("lệnh tin tức không hợp lệ")
}
func (b *Bot) digest(ctx context.Context, articles []domain.Article) (string, error) {
	var lines []string
	for i, a := range articles {
		if i == 10 {
			break
		}
		lines = append(lines, "["+a.Source+"] "+a.Title+": "+domain.Clip(a.Body, 200))
	}
	return b.AI.SharedText(ctx, "Tóm tắt tin Umamusume bằng tiếng Việt, nhóm theo sự kiện/banner/video, tối đa 1.800 ký tự. Chỉ dùng thông tin nguồn:\n"+strings.Join(lines, "\n"))
}

func (b *Bot) showNewsSettings(r *Request) error {
	channel, err := b.stringSetting(r.Ctx, "news_channel_id", b.Config.NewsChannel)
	if err != nil {
		return err
	}
	ping, err := b.stringSetting(r.Ctx, "ping_role_id", b.Config.PingRole)
	if err != nil {
		return err
	}
	logChannel, err := b.stringSetting(r.Ctx, "admin_log_channel_id", "")
	if err != nil {
		return err
	}
	var lines []string
	for _, item := range []struct {
		key, label string
		fallback   bool
	}{{"auto_thread", "Auto-Thread", false}, {"auto_digest", "Auto-Digest", false}, {"auto_birthday", "Auto-Birthday", true}} {
		value, err := b.boolSetting(r.Ctx, item.key, item.fallback)
		if err != nil {
			return err
		}
		status := "Tắt"
		if value {
			status = "Bật"
		}
		lines = append(lines, item.label+": **"+status+"**")
	}
	hour := 20
	if err = b.Store.Setting(r.Ctx, "digest_hour", &hour); err != nil {
		return err
	}
	return r.Embed("Cài đặt UmaGP Newsroom", fmt.Sprintf("Kênh tin: %s\nRole ping: %s\nAudit Log: %s\n%s\nGiờ Digest: %02d:00 UTC+7\nSinh nhật: từ 08:00 UTC+7", channel, ping, logChannel, strings.Join(lines, "\n"), hour))
}
