package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/config"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/game"
	"github.com/wiothemilo-lang/Umagpbot/internal/news"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
	"github.com/wiothemilo-lang/Umagpbot/internal/render"
	"github.com/wiothemilo-lang/Umagpbot/internal/search"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

type Bot struct {
	Config             config.Config
	Store              *store.Store
	Session            *discordgo.Session
	Game               *game.Service
	Remote             *remote.Client
	AI                 *remote.AI
	Search             *search.Service
	Uma                *remote.Uma
	Crawler            *news.Crawler
	Render             *render.Renderer
	Started            time.Time
	Ready              atomic.Bool
	Requests, Failures atomic.Int64
	webCited, webPages atomic.Int64
	webFallbacks       atomic.Int64
	interactionPause   interactionPause
	monitor            healthMonitor
	ctx                context.Context
	cancel             context.CancelFunc
	wg                 sync.WaitGroup
	handlers           sync.WaitGroup
	lifecycle          sync.Mutex
	stopping           bool
	ready              chan struct{}
	readyOnce          sync.Once
	firstReply         sync.Once
	newsMu             sync.Mutex
	uiLocks            [64]sync.Mutex
	work               chan struct{}
	imageJobs          chan struct{}
	cooldownMu         sync.Mutex
	cooldown           map[string]time.Time
	defs               map[string]Definition
}
type Request struct {
	B       *Bot
	I       *discordgo.InteractionCreate
	Ctx     context.Context
	User    *discordgo.User
	Private bool
	options map[string]*discordgo.ApplicationCommandInteractionDataOption
}

func New(cfg config.Config, s *store.Store) (*Bot, error) {
	r, err := render.New(cfg.ImageWorkers)
	if err != nil {
		return nil, err
	}
	session, err := discordgo.New("Bot " + cfg.Token)
	if err != nil {
		return nil, err
	}
	client := remote.New()
	ctx, cancel := context.WithCancel(context.Background())
	b := &Bot{Config: cfg, Store: s, Session: session, Game: game.New(s), Remote: client, AI: remote.NewAI(client, cfg.GeminiKey, cfg.GeminiModel, cfg.AIWorkers), Uma: remote.NewUma(client), Crawler: news.New(client, cfg), Render: r, Started: time.Now(), ctx: ctx, cancel: cancel, ready: make(chan struct{}), work: make(chan struct{}, 32), cooldown: map[string]time.Time{}, defs: map[string]Definition{}}
	b.imageJobs = make(chan struct{}, cfg.ImageWorkers)
	b.AI.UserHourlyLimit = cfg.AIUserHourlyLimit
	b.Search = search.New(client)
	for _, d := range Definitions() {
		b.defs[d.Command.Name] = d
	}
	session.Identify.Intents = discordgo.IntentsGuilds
	session.AddHandler(b.handle)
	session.AddHandler(func(_ *discordgo.Session, _ *discordgo.Ready) {
		b.Ready.Store(true)
		b.readyOnce.Do(func() { close(b.ready) })
	})
	session.AddHandler(func(_ *discordgo.Session, _ *discordgo.Resumed) { b.Ready.Store(true) })
	session.AddHandler(func(_ *discordgo.Session, _ *discordgo.Disconnect) { b.Ready.Store(false) })
	return b, nil
}
func (b *Bot) Open(ctx context.Context) error {
	if b.Config.Token == "" {
		return errors.New("thiếu DISCORD_TOKEN trong .env")
	}
	if err := b.Session.Open(); err != nil {
		return errors.New("không kết nối được Discord; kiểm tra token, mạng và intents")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(30 * time.Second):
		return errors.New("Discord chưa gửi Ready")
	case <-b.ready:
	}
	commands := []*discordgo.ApplicationCommand{}
	for _, d := range Definitions() {
		commands = append(commands, d.Command)
	}
	if _, err := b.Session.ApplicationCommandBulkOverwrite(b.Session.State.User.ID, b.Config.GuildID, commands, discordgo.WithContext(ctx)); err != nil {
		return fmt.Errorf("đăng ký lệnh Discord thất bại: %w", err)
	}
	b.logStartupState(ctx, slog.Default())
	b.wg.Add(1)
	go func() { defer b.wg.Done(); b.background() }()
	return nil
}
func (b *Bot) Close() error {
	b.lifecycle.Lock()
	b.stopping = true
	b.lifecycle.Unlock()
	b.cancel()
	err := b.Session.Close()
	b.handlers.Wait()
	b.wg.Wait()
	b.Remote.HTTP.CloseIdleConnections()
	return err
}
func (r *Request) String(key, defaultValue string) string {
	if v := r.options[key]; v != nil && v.Type != discordgo.ApplicationCommandOptionInteger {
		return fmt.Sprint(v.Value)
	}
	return defaultValue
}
func (r *Request) Int(key string, d int64) int64 {
	if v := r.options[key]; v != nil {
		switch n := v.Value.(type) {
		case float64:
			return int64(n)
		case int64:
			return n
		case json.Number:
			i, _ := n.Int64()
			return i
		}
	}
	return d
}
func (r *Request) Key() string    { return "interaction:" + r.I.ID }
func (r *Request) Target() string { return r.String("thanh_vien", r.User.ID) }
func (r *Request) ResolvedUser(id string) *discordgo.User {
	data := r.I.ApplicationCommandData()
	if data.Resolved == nil {
		return nil
	}
	return data.Resolved.Users[id]
}
func noMentions() *discordgo.MessageAllowedMentions {
	return &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}}
}
func embed(title, description string) *discordgo.MessageEmbed {
	return &discordgo.MessageEmbed{Title: domain.ClipUTF16(title, 200), Description: domain.ClipUTF16(description, 4000), Color: 0x60cc3e}
}
func (r *Request) Reply(content string, e *discordgo.MessageEmbed, components []discordgo.MessageComponent, files ...*discordgo.File) (*discordgo.Message, error) {
	content = domain.ClipUTF16(content, 1900)
	embeds := []*discordgo.MessageEmbed{}
	if e != nil {
		embeds = append(embeds, e)
	}
	if components == nil {
		components = []discordgo.MessageComponent{}
	}
	return r.B.editResponse(r.Ctx, r.I.Interaction, &discordgo.WebhookEdit{Content: &content, Embeds: &embeds, Components: &components, Files: files, AllowedMentions: noMentions()})
}
func (r *Request) Text(content string) error { _, err := r.Reply(content, nil, nil); return err }
func (r *Request) Embed(title, description string) error {
	var files []*discordgo.File
	note := ""
	if domain.ClipUTF16(description, 4000) != description {
		files = append(files, file("umagp-details.txt", []byte(description)))
		note = "Nội dung dài; bản đầy đủ nằm trong file đính kèm."
	}
	_, err := r.Reply(note, embed(title, description), nil, files...)
	return err
}
func file(name string, data []byte) *discordgo.File {
	return &discordgo.File{Name: name, Reader: bytes.NewReader(data)}
}
func (b *Bot) immediate(i *discordgo.InteractionCreate, text string) {
	_ = b.respond(i.Interaction, &discordgo.InteractionResponse{Type: discordgo.InteractionResponseChannelMessageWithSource, Data: &discordgo.InteractionResponseData{Content: domain.ClipUTF16(text, 1800), Flags: discordgo.MessageFlagsEphemeral, AllowedMentions: noMentions()}})
}
func isAdmin(i *discordgo.InteractionCreate) bool {
	return i.GuildID != "" && i.Member != nil && i.Member.Permissions&discordgo.PermissionAdministrator != 0
}
func (b *Bot) handle(_ *discordgo.Session, i *discordgo.InteractionCreate) {
	b.lifecycle.Lock()
	if b.stopping {
		b.lifecycle.Unlock()
		return
	}
	b.handlers.Add(1)
	b.lifecycle.Unlock()
	defer b.handlers.Done()
	b.Requests.Add(1)
	defer func() {
		if v := recover(); v != nil {
			b.Failures.Add(1)
			b.warn(issueHandler)
			slog.Error("interaction panic", "type", i.Type)
			b.immediate(i, "Có lỗi xử lý yêu cầu. Vui lòng thử lại.")
		}
	}()
	if b.Config.GuildID != "" && i.GuildID != "" && i.GuildID != b.Config.GuildID {
		b.immediate(i, "Bot đang được cấu hình cho một server khác.")
		return
	}
	user := i.User
	if i.Member != nil {
		user = i.Member.User
	}
	if user == nil {
		return
	}
	if i.Type == discordgo.InteractionModalSubmit {
		b.announceSubmit(i, user)
		return
	}
	name := ""
	private := true
	options := map[string]*discordgo.ApplicationCommandInteractionDataOption{}
	if i.Type == discordgo.InteractionApplicationCommand {
		data := i.ApplicationCommandData()
		name = data.Name
		def, ok := b.defs[name]
		if !ok {
			b.immediate(i, "Lệnh chưa được hỗ trợ.")
			return
		}
		if def.Admin && !isAdmin(i) {
			b.immediate(i, "Lệnh này chỉ dành cho quản trị viên server.")
			return
		}
		private = def.Private
		for _, o := range data.Options {
			options[o.Name] = o
		}
		if name == "admin-announce" {
			b.announceOpen(i, user, options)
			return
		}
	} else if i.Type != discordgo.InteractionMessageComponent {
		return
	}
	select {
	case b.work <- struct{}{}:
		defer func() { <-b.work }()
	default:
		b.immediate(i, "Bot đang bận, vui lòng thử lại sau.")
		return
	}
	flags := discordgo.MessageFlags(0)
	if private {
		flags = discordgo.MessageFlagsEphemeral
	}
	responseType := discordgo.InteractionResponseDeferredChannelMessageWithSource
	if i.Type == discordgo.InteractionMessageComponent && strings.HasPrefix(i.MessageComponentData().CustomID, "panel:") {
		if err := b.validatePanel(i, user.ID); err != nil {
			b.immediate(i, err.Error())
			return
		}
		responseType = discordgo.InteractionResponseDeferredMessageUpdate
	}
	responseData := &discordgo.InteractionResponseData{Flags: flags}
	if responseType == discordgo.InteractionResponseDeferredMessageUpdate {
		responseData = nil
	}
	if err := b.respond(i.Interaction, &discordgo.InteractionResponse{Type: responseType, Data: responseData}); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, 90*time.Second)
	defer cancel()
	r := &Request{b, i, remote.WithAIUser(ctx, user.ID), user, private, options}
	var err error
	if i.Type == discordgo.InteractionMessageComponent {
		err = b.component(r)
	} else {
		err = b.command(r, name)
	}
	if err != nil {
		b.Failures.Add(1)
		message := safeMessage(err)
		slog.Warn("interaction failed", "command", name, "error", message)
		if errors.Is(err, errResponseUnavailable) {
			// The webhook itself failed. A fallback would send another PATCH to it.
			return
		}
		errorCtx, errorCancel := context.WithTimeout(b.ctx, 5*time.Second)
		defer errorCancel()
		r.Ctx = errorCtx
		if responseType == discordgo.InteractionResponseDeferredMessageUpdate {
			if homeErr := b.home(r, "Chưa hoàn tất: "+domain.Clip(message, 400)); homeErr != nil && !errors.Is(homeErr, errResponseUnavailable) {
				fallbackCtx, fallbackCancel := context.WithTimeout(b.ctx, 5*time.Second)
				defer fallbackCancel()
				r.Ctx = fallbackCtx
				_ = r.Text("⚠️ Chưa hoàn tất: " + domain.ClipUTF16(message, 1500) + "\nMở lại /uma-home để tiếp tục.")
			}
		} else {
			_ = r.Text("⚠️ " + domain.Clip(message, 1700))
		}
	}
}
func safeMessage(err error) string {
	if errors.Is(err, context.Canceled) {
		return "Yêu cầu đã bị hủy."
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Yêu cầu hết thời gian chờ. Kiểm tra /uma-history nếu vừa có giao dịch."
	}
	var rateLimit *discordgo.RateLimitError
	if errors.As(err, &rateLimit) {
		return "Discord đang giới hạn tốc độ. Chờ một lúc rồi kiểm tra kết quả trước khi thử lại."
	}
	var rest *discordgo.RESTError
	if errors.As(err, &rest) {
		if rest.Response != nil && (rest.Response.StatusCode == 401 || rest.Response.StatusCode == 403) {
			return "Discord từ chối thao tác. Kiểm tra quyền và vị trí role của bot."
		}
		return "Discord chưa hoàn tất thao tác. Hãy kiểm tra kết quả trước khi thử lại."
	}
	var u *url.Error
	if errors.As(err, &u) {
		return "Không kết nối được dịch vụ; vui lòng thử lại sau."
	}
	return err.Error()
}
func (b *Bot) command(r *Request, name string) error {
	switch name {
	case "ask-web", "web-search":
		return b.webCommand(r, name)
	case "ask", "uma-profile", "uma-build", "uma-skill", "uma-translate", "uma-banner", "uma-event", "uma-birthday", "uma-pool":
		return b.lookup(r, name)
	case "daily", "uma-gacha", "uma-collection", "uma-race", "uma-guess", "uma-quiz", "uma-rank", "my-bookmarks", "admin-giveaway":
		return b.games(r, name)
	case "news-digest", "news-search", "news-test", "news-check", "news-toggle", "news-channel", "news-ping", "news-settings", "news-sources", "news-status", "news-help":
		return b.newsCommand(r, name)
	default:
		if d := b.defs[name]; d.Feature > 0 {
			return b.feature(r, name)
		}
		return b.admin(r, name)
	}
}
func (b *Bot) beginImage() error {
	select {
	case b.imageJobs <- struct{}{}:
		return nil
	default:
		return errors.New("Tác vụ ảnh đang bận, vui lòng thử lại sau.")
	}
}
func (b *Bot) limited(id, action string, period time.Duration) error {
	b.cooldownMu.Lock()
	defer b.cooldownMu.Unlock()
	key := id + ":" + action
	now := time.Now()
	if until := b.cooldown[key]; now.Before(until) {
		return fmt.Errorf("thử lại sau %d giây", int(time.Until(until).Seconds())+1)
	}
	if len(b.cooldown) >= 4096 {
		for k, v := range b.cooldown {
			if now.After(v) {
				delete(b.cooldown, k)
			}
		}
		if len(b.cooldown) >= 4096 {
			return errors.New("bot đang bận")
		}
	}
	b.cooldown[key] = now.Add(period)
	return nil
}
func (b *Bot) pruneCooldowns(now time.Time) {
	b.cooldownMu.Lock()
	defer b.cooldownMu.Unlock()
	for key, until := range b.cooldown {
		if !until.After(now) {
			delete(b.cooldown, key)
		}
	}
	// Reallocate empty maps so peak bucket storage can be reclaimed after a burst.
	if len(b.cooldown) == 0 {
		b.cooldown = make(map[string]time.Time)
	}
}
func (b *Bot) stringSetting(ctx context.Context, key, fallback string) (string, error) {
	var raw json.RawMessage
	if err := b.Store.Setting(ctx, key, &raw); err != nil {
		return "", err
	}
	if raw == nil {
		return fallback, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil
	}
	s = string(raw)
	if _, err := strconv.ParseUint(s, 10, 64); err == nil {
		if s == "0" {
			return "", nil
		}
		return s, nil
	}
	return "", fmt.Errorf("cài đặt %s không hợp lệ", key)
}
func (b *Bot) boolSetting(ctx context.Context, key string, fallback bool) (bool, error) {
	v := fallback
	err := b.Store.Setting(ctx, key, &v)
	return v, err
}
func (b *Bot) disabled(ctx context.Context) ([]string, error) {
	var list []string
	err := b.Store.Setting(ctx, "disabled_sources", &list)
	return list, err
}
func (b *Bot) logAdmin(r *Request, action, detail string) {
	id, err := b.stringSetting(r.Ctx, "admin_log_channel_id", "")
	if err != nil || id == "" {
		return
	}
	e := embed("🛡️ "+action, domain.Clip(detail, 3000))
	e.Footer = &discordgo.MessageEmbedFooter{Text: "Admin ID: " + r.User.ID}
	if _, err = b.Session.ChannelMessageSendComplex(id, &discordgo.MessageSend{Embeds: []*discordgo.MessageEmbed{e}, AllowedMentions: noMentions()}, discordgo.WithContext(r.Ctx)); err != nil {
		slog.Warn("admin log delivery failed")
	}
}
func buttons(kind, id string, labels []string) []discordgo.MessageComponent {
	rows := []discordgo.MessageComponent{}
	var row []discordgo.MessageComponent
	for i, label := range labels {
		row = append(row, discordgo.Button{Label: domain.ClipUTF16(label, 70), Style: discordgo.SecondaryButton, CustomID: fmt.Sprintf("%s:%s:%d", kind, id, i)})
		if len(row) == 3 || i == len(labels)-1 {
			rows = append(rows, discordgo.ActionsRow{Components: row})
			row = nil
		}
	}
	return rows
}
func newsButtons(link string, count int) []discordgo.MessageComponent {
	row := []discordgo.MessageComponent{discordgo.Button{Label: fmt.Sprintf("Thích (%d)", count), Style: discordgo.SecondaryButton, CustomID: "umagp:like"}, discordgo.Button{Label: "Lưu tin", Style: discordgo.SecondaryButton, CustomID: "umagp:save"}, discordgo.Button{Label: "AI Giải thích", Style: discordgo.PrimaryButton, CustomID: "umagp:explain"}}
	if strings.HasPrefix(link, "http") {
		row = append(row, discordgo.Button{Label: "Mở bài gốc", Style: discordgo.LinkButton, URL: link})
	}
	return []discordgo.MessageComponent{discordgo.ActionsRow{Components: row}}
}
