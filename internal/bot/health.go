package bot

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

type healthIssue int

const (
	issueBackup healthIssue = iota
	issueGemini
	issueAIConfig
	issueDiscord
	issueSources
	issueDelivery
	issueHandler
	issueCount
)

// Never include user content, credentials, filesystem paths or raw API errors
// in a warning. One batch per maintenance tick, at most once/hour per cause.
var issueMessages = [issueCount]string{
	issueBackup:   "Sao lưu tự động gặp lỗi. Kiểm tra dung lượng và quyền ghi của thư mục dữ liệu.",
	issueGemini:   "Gemini trả HTTP 429. Xem thời gian tạm nghỉ trong /bot-health. Tin có dịch dự phòng.",
	issueAIConfig: "Gemini từ chối yêu cầu. Kiểm tra quyền dự án và tên model.",
	issueDiscord:  "Discord đang giới hạn phản hồi. Kiểm tra Console trước khi thử lại.",
	issueSources:  "Quét tin tự động gặp lỗi. Kiểm tra /news-sources.",
	issueDelivery: "Chưa xác nhận được bài đăng. Kiểm tra kênh nhận tin và /news-status trước khi đăng lại.",
	issueHandler:  "Bot gặp lỗi xử lý. Kiểm tra Console và /bot-health.",
}

type healthMonitor struct {
	mu                   sync.Mutex
	backup               store.DailySnapshot
	backupRetry          time.Time
	pending              [issueCount]bool
	notifyAfter          [issueCount]time.Time
	limits, configErrors int64
	previousCPU          time.Duration
	previousAt           time.Time
	cpu                  string
}

// Log only counts and effective switches. This lets the operator spot a new
// empty database or lost scheduling settings after updating a hosted bot.
func (b *Bot) logStartupState(ctx context.Context, logger *slog.Logger) {
	users, usersErr := b.Store.Count(ctx)
	channel, channelErr := b.stringSetting(ctx, "news_channel_id", b.Config.NewsChannel)
	ping, pingErr := b.stringSetting(ctx, "ping_role_id", b.Config.PingRole)
	thread, threadErr := b.boolSetting(ctx, "auto_thread", false)
	digest, digestErr := b.boolSetting(ctx, "auto_digest", false)
	birthday, birthdayErr := b.boolSetting(ctx, "auto_birthday", true)
	hour := 20
	hourErr := b.Store.Setting(ctx, "digest_hour", &hour)
	if usersErr != nil || channelErr != nil || pingErr != nil || threadErr != nil || digestErr != nil || birthdayErr != nil || hourErr != nil {
		logger.Warn("UmaGP startup settings unavailable; check /news-settings and /bot-health")
		return
	}
	logger.Info("UmaGP SQLite state", "profiles", users, "news_channel_set", channel != "", "ping", ping != "", "thread", thread, "digest", digest, "hour_vn", hour, "birthday", birthday)
}

func (b *Bot) warn(issue healthIssue) {
	m := &b.monitor
	m.mu.Lock()
	m.pending[issue] = true
	m.mu.Unlock()
}

func (b *Bot) dailyBackup(ctx context.Context, now time.Time) {
	if b.Config.BackupKeep == 0 {
		return
	}
	m := &b.monitor
	m.mu.Lock()
	due := m.backup.Date != domain.Date(now) && !now.Before(m.backupRetry)
	m.mu.Unlock()
	if !due {
		return
	}
	v, err := b.Store.DailyBackup(ctx, now, b.Config.BackupKeep)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		if b.ctx.Err() == nil {
			m.backupRetry = now.Add(15 * time.Minute)
			m.pending[issueBackup] = true
			slog.Error("daily SQLite snapshot failed", "retry_vn", m.backupRetry.In(domain.VN).Format(time.RFC3339), "kind", fmt.Sprintf("%T", err))
		}
		return
	}
	m.backup = v
	m.backupRetry = time.Time{}
	slog.Info("UmaGP SQLite snapshot verified", "date_vn", v.Date, "created", v.Created, "kept", v.Kept)
}

func (b *Bot) maintenance(ctx context.Context, now time.Time) {
	m := &b.monitor
	b.AI.Prune()
	b.Search.Prune()
	status := b.AI.Status("")
	cpu, ok := processCPU()
	m.mu.Lock()
	if ok {
		if !m.previousAt.IsZero() && now.After(m.previousAt) && cpu >= m.previousCPU {
			m.cpu = fmt.Sprintf("%.1f%% (100%% = 1 lõi)", 100*float64(cpu-m.previousCPU)/float64(now.Sub(m.previousAt)))
		}
		m.previousAt, m.previousCPU = now, cpu
	}
	if status.Limits > m.limits {
		m.pending[issueGemini] = true
		m.limits = status.Limits
	}
	if status.ConfigErrors > m.configErrors {
		m.pending[issueAIConfig] = true
		m.configErrors = status.ConfigErrors
	}
	var lines []string
	for i, pending := range m.pending {
		if !pending {
			continue
		}
		m.pending[i] = false
		if now.Before(m.notifyAfter[i]) {
			continue
		}
		m.notifyAfter[i] = now.Add(time.Hour)
		lines = append(lines, "• "+issueMessages[i])
	}
	m.mu.Unlock()
	if len(lines) == 0 {
		return
	}
	text := strings.Join(lines, "\n")
	slog.Warn("UmaGP service alert", "summary", text)
	channel, err := b.stringSetting(ctx, "admin_log_channel_id", "")
	if err != nil || channel == "" || !b.Ready.Load() {
		return
	}
	_, err = b.Session.ChannelMessageSendComplex(channel, &discordgo.MessageSend{
		Embeds: []*discordgo.MessageEmbed{embed("Cảnh báo UmaGP", text)}, AllowedMentions: noMentions(),
	}, discordgo.WithContext(ctx), discordgo.WithRestRetries(0), discordgo.WithRetryOnRatelimit(false))
	if err != nil {
		slog.Warn("service alert delivery failed")
	}
}

func (b *Bot) health(r *Request) error {
	users, err := b.Store.Count(r.Ctx)
	if err != nil {
		return err
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	m := &b.monitor
	m.mu.Lock()
	backup, retry, cpu := m.backup, m.backupRetry, m.cpu
	m.mu.Unlock()
	lines := []string{
		fmt.Sprintf("Uptime: %s • Gateway: %s", time.Since(b.Started).Round(time.Second), b.Session.HeartbeatLatency().Round(time.Millisecond)),
		fmt.Sprintf("Hồ sơ: %d • Đang xử lý: %d/%d", users, len(b.work), cap(b.work)),
		fmt.Sprintf("Interaction: %d • lỗi: %d", b.Requests.Load(), b.Failures.Load()),
		fmt.Sprintf("Heap Go: %.1f MiB", float64(mem.HeapAlloc)/(1<<20)),
	}
	if rss, ok := processRSS(); ok {
		lines = append(lines, fmt.Sprintf("RAM tiến trình Go: %.1f MiB", float64(rss)/(1<<20)))
	}
	if cpu != "" {
		lines = append(lines, "CPU tiến trình Go: "+cpu)
	}
	a := b.AI.Status(r.User.ID)
	lines = append(lines, fmt.Sprintf("Yêu cầu Gemini: %d • Dùng lại kết quả: %d • HTTP 429: %d", b.AI.Requests.Load(), a.Hits, a.Limits))
	lines = append(lines, fmt.Sprintf("Tra cứu web và tin game: %d • Dùng lại nguồn: %d • Chưa có kết quả: %d", b.Search.Requests.Load(), b.Search.Hits.Load(), b.Search.Empty.Load()))
	lines = append(lines, fmt.Sprintf("Đã trả lời có trích dẫn: %d • Đọc link: %d • Trả nguồn dự phòng: %d", b.webCited.Load(), b.webPages.Load(), b.webFallbacks.Load()))
	if b.AI.Key == "" {
		lines = append(lines, "Gemini: chưa cấu hình")
	} else if a.Limit > 0 {
		lines = append(lines, fmt.Sprintf("Gemini của bạn: %d/%d lượt trong 1 giờ", a.Used, a.Limit))
	}
	if time.Now().Before(a.PausedUntil) {
		lines = append(lines, fmt.Sprintf("Gemini tạm nghỉ đến <t:%d:T> (<t:%d:R>)", a.PausedUntil.Unix(), a.PausedUntil.Unix()))
	}
	switch {
	case b.Config.BackupKeep == 0:
		lines = append(lines, "Sao lưu tự động: tắt")
	case !retry.IsZero():
		lines = append(lines, fmt.Sprintf("Sao lưu tự động: lỗi, thử lại <t:%d:R>", retry.Unix()))
	case backup.Date == "":
		lines = append(lines, "Sao lưu tự động: chờ kiểm tra")
	default:
		lines = append(lines, fmt.Sprintf("Sao lưu SQLite: %s (UTC+7) • Đã kiểm tra • Giữ %d/%d bản", backup.Date, backup.Kept, b.Config.BackupKeep))
	}
	return r.Embed("Sức khỏe UmaGP", strings.Join(lines, "\n"))
}
