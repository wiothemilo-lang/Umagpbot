package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/news"
)

func TestMaintenanceHealthAndAlertSuppression(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	now := time.Now()
	b.Config.BackupKeep = 7
	b.AI.UserHourlyLimit = 20
	b.AI.Key = "private-value"
	b.Ready.Store(true)
	var sent []string
	b.Session.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "private-") || strings.Contains(string(body), "@everyone") {
			t.Error("private information in health message")
		}
		if r.Method == "POST" && !strings.Contains(r.URL.Path, "/channels/audit/messages") {
			t.Error("alert sent outside admin log")
		}
		sent = append(sent, string(body))
		return interactionHTTP(200, `{"id":"message"}`), nil
	})
	b.dailyBackup(ctx, now)
	b.maintenance(ctx, now)
	b.dailyBackup(ctx, now)
	if b.monitor.backup.Date != domain.Date(now) || !b.monitor.backup.Created {
		t.Fatal(b.monitor.backup)
	}
	if err := b.health(request(b, "status", "alice")); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || !strings.Contains(sent[0], "1/7") || !strings.Contains(sent[0], "0/20") {
		t.Fatal(sent)
	}
	b.warn(issueSources)
	b.maintenance(ctx, now)
	if len(sent) != 1 {
		t.Fatal("alert without opt-in")
	}
	if err := b.Store.Set(ctx, "admin_log_channel_id", "audit"); err != nil {
		t.Fatal(err)
	}
	b.Remote.HTTP.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) { return interactionHTTP(429, "private-body"), nil })
	if _, err := b.AI.Text(ctx, "private-prompt", false); err == nil {
		t.Fatal("expected 429")
	}
	b.warn(issueDelivery)
	b.warn(issueDelivery)
	b.maintenance(ctx, now)
	b.warn(issueDelivery)
	b.maintenance(ctx, now.Add(time.Minute))
	if len(sent) != 2 || !strings.Contains(sent[1], "Gemini") || !strings.Contains(sent[1], "news-status") || !strings.Contains(sent[1], `"parse":[]`) {
		t.Fatal(sent)
	}
	b.warn(issueDelivery)
	b.maintenance(ctx, now.Add(time.Hour))
	if len(sent) != 3 || strings.Contains(sent[2], "Gemini") {
		t.Fatal(sent)
	}
	b.Config.BackupKeep = 31 // simulate a storage error
	b.dailyBackup(ctx, now.AddDate(0, 0, 1))
	if b.monitor.backupRetry.IsZero() || b.monitor.backup.Date != domain.Date(now) {
		t.Fatal("backup failure hidden")
	}
	b.Config.BackupKeep = 7
	b.dailyBackup(ctx, now.AddDate(0, 0, 1).Add(16*time.Minute))
	if !b.monitor.backupRetry.IsZero() {
		t.Fatal("backup never resumed")
	}
}

func TestAIUserLimitAppliedAcrossDiscordCommands(t *testing.T) {
	b := testBot(t)
	b.AI.Key = "test"
	b.AI.UserHourlyLimit = 1
	b.Remote.HTTP.Transport = fakeTransport(func(*http.Request) (*http.Response, error) {
		return interactionHTTP(200, `{"candidates":[{"content":{"parts":[{"text":"a reply"}]}}]}`), nil
	})
	var messages []string
	b.Session.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			return interactionHTTP(204, ""), nil
		}
		data, _ := io.ReadAll(r.Body)
		messages = append(messages, string(data))
		return interactionHTTP(200, `{"id":"ok"}`), nil
	})
	i := slashCommand(b, "ask", "first")
	i.Data = discordgo.ApplicationCommandInteractionData{Name: "ask", Options: []*discordgo.ApplicationCommandInteractionDataOption{{Name: "cau_hoi", Type: discordgo.ApplicationCommandOptionString, Value: "a question"}}}
	b.handle(b.Session, i)
	b.handle(b.Session, slashCommand(b, "uma-quiz", "second"))
	if len(messages) != 2 || !strings.Contains(messages[0], "a reply") || !strings.Contains(messages[1], "1 lượt Gemini") || b.AI.Requests.Load() != 1 {
		t.Fatal(messages)
	}
}

func scheduledFixture(t *testing.T) (*Bot, *atomic.Int64) {
	t.Helper()
	b := testBot(t)
	b.Config.NewsChannel = "news"
	b.AI.Key = "test"
	b.Ready.Store(true)
	b.Crawler.Sources = []news.Source{{ID: "rss", Name: "RSS", Lang: "en", Kind: "rss", URL: "https://example.com/feed"}}
	if err := b.Store.Set(context.Background(), "auto_digest", true); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	b.Remote.HTTP.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "umapyoi.net":
			return interactionHTTP(200, `[{"name_en":"Test Runner","birthday":"07/03","category_label_en":"Umamusume"}]`), nil
		case "example.com":
			return interactionHTTP(200, fmt.Sprintf(`<rss version="2.0"><channel><title>News</title><item><title>Campaign begins today</title><link>https://example.com/article</link><pubDate>%s</pubDate></item></channel></rss>`, time.Now().UTC().Format(http.TimeFormat))), nil
		case "generativelanguage.googleapis.com":
			calls.Add(1)
			return interactionHTTP(200, `{"candidates":[{"content":{"parts":[{"text":"summary"}]}}]}`), nil
		}
		t.Errorf("unexpected host %s", r.URL.Host)
		return interactionHTTP(500, ""), nil
	})
	return b, &calls
}

func TestScheduledNewsVerifiedOnceAndFailureReserved(t *testing.T) {
	for _, status := range []int{200, 403, 429, 502} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			b, calls := scheduledFixture(t)
			ctx := context.Background()
			var posts int
			b.Session.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
				var msg discordgo.MessageSend
				if json.NewDecoder(r.Body).Decode(&msg) != nil || msg.AllowedMentions == nil || len(msg.AllowedMentions.Parse) != 0 || !strings.Contains(r.URL.Path, "channels/news/") {
					t.Error("unexpected message")
				}
				posts++
				if status == 429 {
					return interactionHTTP(status, `{"retry_after":0.02}`), nil
				}
				return interactionHTTP(status, `{"id":"post"}`), nil
			})
			if n, err := b.checkNews(ctx, false); n != 0 || err != nil {
				t.Fatal(n, err)
			}
			if v, _ := b.stringSetting(ctx, "last_check", ""); v == "" {
				t.Fatal("missing baseline check time")
			}
			at := time.Date(2026, 7, 3, 7, 59, 0, 0, domain.VN)
			b.autoPostsAt(ctx, at)
			if posts != 0 {
				t.Fatal("too early")
			}
			for _, m := range []int{1, 2, 721, 725, 741} {
				b.autoPostsAt(ctx, at.Add(time.Duration(m)*time.Minute).UTC())
			}
			if posts != 2 || calls.Load() != 1 {
				t.Fatal(posts, calls.Load())
			}
			for _, key := range []string{"birthday_result", "digest_result"} {
				v, err := b.stringSetting(ctx, key, "")
				if err != nil || !strings.Contains(v, domain.Date(at)) || (status == 200 && !strings.Contains(v, "Đã gửi")) || (status != 200 && !strings.Contains(v, "Chờ đối soát")) {
					t.Fatal(key, v, err)
				}
			}
		})
	}
}

func TestDigestPreparationThrottleAndNewsFallback(t *testing.T) {
	b, _ := scheduledFixture(t)
	b.Config.GeminiKey = "configured"
	ctx := context.Background()
	if err := b.Store.Set(ctx, "auto_birthday", false); err != nil {
		t.Fatal(err)
	}
	prev := b.Remote.HTTP.Transport
	var tries, fallback atomic.Int64
	b.Remote.HTTP.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "generativelanguage.googleapis.com":
			tries.Add(1)
			return interactionHTTP(403, ""), nil
		case "translate.googleapis.com":
			fallback.Add(1)
			return interactionHTTP(200, `[[["dịch"]]]`), nil
		default:
			return prev.RoundTrip(r)
		}
	})
	at := time.Date(2026, 7, 3, 20, 0, 0, 0, domain.VN)
	for _, m := range []int{0, 1, 9, 10, 11} {
		b.autoPostsAt(ctx, at.Add(time.Duration(m)*time.Minute))
	}
	if tries.Load() != 2 {
		t.Fatal("too many digest attempts", tries.Load())
	}
	_, e, _, _, err := b.newsPayload(ctx, domain.Article{Title: "Title", Body: "Text", Type: "youtube", Lang: "ja"})
	if err != nil || !strings.Contains(e.Footer.Text, "Auto Translate") || tries.Load() != 3 || fallback.Load() != 4 {
		t.Fatal(err, tries.Load(), fallback.Load())
	}
}
