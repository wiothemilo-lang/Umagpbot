package remote

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"golang.org/x/sync/singleflight"
)

type aiUserKey struct{}

// WithAIUser covers every Gemini path reached by one Discord interaction,
// including component clicks. Scheduled jobs do not consume a user's allowance.
func WithAIUser(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, aiUserKey{}, id)
}

type usageWindow struct {
	used  int
	until time.Time
}

type aiAnswer struct {
	text    string
	expires time.Time
}

const maxAnswers = 128

type aiUsage struct {
	mu                       sync.Mutex
	windows                  map[string]usageWindow
	answers                  map[[32]byte]aiAnswer
	group                    singleflight.Group
	hits, rejections, limits int64
	pause                    time.Time
	consecutive              int
	configErrors             int64
}

type AIStatus struct {
	Used, Limit              int
	Reset, PausedUntil       time.Time
	Hits, Rejections, Limits int64
	ConfigErrors             int64
}

func (a *AI) Status(user string) AIStatus {
	u := &a.usage
	u.mu.Lock()
	defer u.mu.Unlock()
	w := u.windows[user]
	if !a.now().Before(w.until) {
		w = usageWindow{}
	}
	return AIStatus{Used: w.used, Limit: a.UserHourlyLimit, Reset: w.until,
		Hits: u.hits, Rejections: u.rejections, Limits: u.limits, PausedUntil: u.pause, ConfigErrors: u.configErrors}
}

// Prune releases expired replies and Discord IDs even when nobody asks again.
func (a *AI) Prune() {
	u := &a.usage
	u.mu.Lock()
	defer u.mu.Unlock()
	now := a.now()
	for key, v := range u.answers {
		if !now.Before(v.expires) {
			delete(u.answers, key)
		}
	}
	u.pruneWindows(now)
}

func (u *aiUsage) pruneWindows(now time.Time) {
	for key, v := range u.windows {
		if !now.Before(v.until) {
			delete(u.windows, key)
		}
	}
}

func quotaPause(until time.Time) error {
	return fmt.Errorf("Gemini đang giới hạn yêu cầu (HTTP 429). Thử lại từ %s giờ Việt Nam", until.In(domain.VN).Format("15:04:05 02/01"))
}

// Reserve only after obtaining a worker and checking the cache. The window is
// local to this process, bounded and shared by all commands for a user.
func (a *AI) reserve(ctx context.Context, retry bool) error {
	u := &a.usage
	u.mu.Lock()
	defer u.mu.Unlock()
	now := a.now()
	if now.Before(u.pause) {
		return quotaPause(u.pause)
	}
	id, _ := ctx.Value(aiUserKey{}).(string)
	if id == "" || a.UserHourlyLimit <= 0 || retry {
		return nil
	}
	w := u.windows[id]
	if !now.Before(w.until) {
		w = usageWindow{until: now.Add(time.Hour)}
		if len(u.windows) >= 4096 {
			u.pruneWindows(now)
			if len(u.windows) >= 4096 {
				return errors.New("AI đang bận, vui lòng thử lại sau")
			}
		}
	}
	if w.used >= a.UserHourlyLimit {
		u.rejections++
		return fmt.Errorf("bạn đã dùng %d lượt Gemini trong giờ này. Thử lại từ %s giờ Việt Nam", w.used, w.until.In(domain.VN).Format("15:04:05"))
	}
	w.used++
	u.windows[id] = w
	return nil
}

// RetryDelay handles both Retry-After formats and fractional seconds.
func RetryDelay(header string, now time.Time) time.Duration {
	if d, err := http.ParseTime(header); err == nil {
		return max(0, d.Sub(now))
	}
	if n, err := strconv.ParseFloat(header, 64); err == nil && n > 0 && n < float64(math.MaxInt64)/float64(time.Second) {
		return time.Duration(math.Ceil(n * float64(time.Second)))
	}
	return 0
}

func (a *AI) recordHTTP(status int, retryAfter string) error {
	u := &a.usage
	u.mu.Lock()
	defer u.mu.Unlock()
	now := a.now()
	if status == http.StatusTooManyRequests {
		u.limits++
		delay := RetryDelay(retryAfter, now)
		if delay == 0 {
			delay = min(15*time.Minute, time.Minute<<min(4, u.consecutive))
		}
		u.consecutive++
		if next := now.Add(delay); next.After(u.pause) {
			u.pause = next
		}
		return quotaPause(u.pause)
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound {
		u.configErrors++
	}
	// An older in-flight response cannot cancel a newer quota pause.
	if status == http.StatusOK && !now.Before(u.pause) {
		u.consecutive = 0
	}
	return nil
}

// SharedText is for public information only (profiles, public news and digest).
// Calls with personal text use UserText and are scoped to a single Discord ID.
// Neither path stores a prompt or writes an answer to disk.
func (a *AI) SharedText(ctx context.Context, prompt string) (string, error) {
	return a.cached(ctx, "public", prompt)
}

func (a *AI) UserText(ctx context.Context, prompt string) (string, error) {
	id, _ := ctx.Value(aiUserKey{}).(string)
	if id == "" {
		return a.Text(ctx, prompt, false)
	}
	return a.cached(ctx, "user:"+id, prompt)
}

func (a *AI) cached(ctx context.Context, scope, prompt string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if a.Key == "" {
		return "", errNoKey
	}
	key := sha256.Sum256([]byte(a.Model + "\x00" + scope + "\x00" + prompt))
	u := &a.usage
	results := u.group.DoChan(string(key[:]), func() (any, error) {
		u.mu.Lock()
		if item, ok := u.answers[key]; ok && a.now().Before(item.expires) {
			u.hits++
			u.mu.Unlock()
			return item.text, nil
		}
		u.mu.Unlock()
		text, err := a.Text(ctx, prompt, false)
		if err != nil || len(text) > 8192 {
			return text, err
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		if len(u.answers) >= maxAnswers {
			var oldest [32]byte
			var when time.Time
			for k, v := range u.answers {
				if when.IsZero() || v.expires.Before(when) {
					oldest, when = k, v.expires
				}
			}
			delete(u.answers, oldest)
		}
		u.answers[key] = aiAnswer{text: text, expires: a.now().Add(15 * time.Minute)}
		return text, nil
	})
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-results:
		if r.Err != nil {
			return "", r.Err
		}
		return r.Val.(string), nil
	}
}
