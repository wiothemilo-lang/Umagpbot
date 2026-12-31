package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
)

// A global or edge rejection can affect even the next interaction, which will
// have a different token. Ordinary route limits stay on their existing shard.
type interactionPause struct {
	mu    sync.Mutex
	until time.Time
}

func canWaitForRetry(ctx context.Context, d time.Duration) bool {
	deadline, ok := ctx.Deadline()
	return d > 0 && d <= 2*time.Second && (!ok || time.Until(deadline) > d+250*time.Millisecond)
}

func interactionRateError(delay time.Duration) error {
	return &discordgo.RateLimitError{RateLimit: &discordgo.RateLimit{
		URL: "interaction", TooManyRequests: &discordgo.TooManyRequests{RetryAfter: delay},
	}}
}

// Caller holds the bucket lock. Recheck after a wait: another shard might
// have observed a longer global pause while this request was queued.
func (b *Bot) waitInteraction(ctx context.Context, bucket *discordgo.Bucket) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		local, _ := bucket.Userdata.(time.Time)
		b.interactionPause.mu.Lock()
		delay := max(time.Until(b.interactionPause.until), time.Until(local))
		b.interactionPause.mu.Unlock()
		if delay > 0 && !canWaitForRetry(ctx, delay) {
			return interactionRateError(delay)
		}
		delay = max(delay, b.Session.Ratelimiter.GetWaitTime(bucket, 1))
		if delay <= 0 {
			return nil
		}
		if err := remote.Wait(ctx, delay); err != nil {
			return err
		}
	}
}

func retrySeconds(v string) time.Duration {
	seconds, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(seconds) || seconds <= 0 || seconds >= float64(math.MaxInt64)/float64(time.Second) {
		return 0
	}
	return time.Duration(math.Ceil(seconds * float64(time.Second)))
}

// Discord sends seconds in JSON; an upstream 429 may provide only a standard
// Retry-After header and a text/HTML body. Never print the body or raw headers.
func parseInteractionLimit(h http.Header, body []byte) (source string, delay time.Duration, allInteractions bool) {
	var data struct {
		RetryAfter json.Number `json:"retry_after"`
		Global     bool        `json:"global"`
	}
	if json.Unmarshal(body, &data) == nil {
		source = "json"
		delay = retrySeconds(data.RetryAfter.String())
		allInteractions = data.Global || h.Get("X-RateLimit-Global") == "true" || h.Get("X-RateLimit-Scope") == "global"
	} else {
		source, allInteractions = "non_json", true
		if bytes.Equal(bytes.TrimSpace(body), []byte("error code: 1015")) {
			source = "cloudflare_1015"
		}
	}
	retry := h.Get("Retry-After")
	if t, err := http.ParseTime(retry); err == nil {
		delay = max(delay, time.Until(t))
		if serverTime, err := http.ParseTime(h.Get("Date")); err == nil {
			delay = max(delay, t.Sub(serverTime))
		}
	} else {
		delay = max(delay, retrySeconds(retry))
	}
	return source, max(delay, retrySeconds(h.Get("X-RateLimit-Reset-After"))), allInteractions
}

func (b *Bot) interactionLimited(bucket *discordgo.Bucket, method string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	source, delay, allInteractions := parseInteractionLimit(resp.Header, body)
	phase := "callback"
	if method == http.MethodPatch {
		phase = "edit"
	}
	pause := delay
	retry := delay.String()
	if delay == 0 {
		// No server guidance: do not replay this request; suppress bursts locally.
		pause, retry = time.Minute, "unknown"
	}
	until := time.Now().Add(pause)
	if allInteractions {
		b.warn(issueDiscord)
		b.interactionPause.mu.Lock()
		if until.After(b.interactionPause.until) {
			b.interactionPause.until = until
		}
		until = b.interactionPause.until
		b.interactionPause.mu.Unlock()
	} else {
		bucket.Userdata = until
	}
	slog.Warn("Discord interaction rate limited", "phase", phase, "status", 429, "source", source,
		"retry_after", retry, "all_interactions", allInteractions, "paused_until_vn", until.In(domain.VN).Format(time.RFC3339Nano))
	return interactionRateError(delay)
}
