package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

func interactionHTTP(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func slashCommand(b *Bot, name, token string) *discordgo.InteractionCreate {
	r := request(b, "test-interaction", "alice")
	r.I.User = r.User
	r.I.Token = token
	r.I.Data = discordgo.ApplicationCommandInteractionData{Name: name}
	return r.I
}

func TestInteractionPlainTextLimit(t *testing.T) {
	b := testBot(t)
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	calls := 0
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		res := interactionHTTP(429, "error code: 1015\n")
		res.Header.Set("Retry-After", "7200")
		res.Header.Set("X-RateLimit-Scope", "private-header")
		return res, nil
	})
	b.handle(b.Session, slashCommand(b, "uma-home", "private-token"))
	b.handle(b.Session, slashCommand(b, "daily", "private-other-token"))
	if calls != 1 || b.Failures.Load() != 2 {
		t.Errorf("expected one server rejection and one local pause; calls=%d failures=%d", calls, b.Failures.Load())
	}
	if count, err := b.Store.Count(context.Background()); err != nil || count != 0 {
		t.Fatalf("a rejected command created a profile: %d, %v", count, err)
	}
	for _, want := range []string{"429", "1015", "2h0m0s", "callback", "uma-home"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("missing %q in diagnostics: %s", want, logs.String())
		}
	}
	for _, secret := range []string{"private-", "discord.com", "alice", "test-interaction"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("sensitive interaction details in log")
		}
	}
}

func TestHomeRecoversFromShortInteractionLimit(t *testing.T) {
	for _, limitedMethod := range []string{http.MethodPost, http.MethodPatch} {
		t.Run(limitedMethod, func(t *testing.T) {
			b := testBot(t)
			var rejectedAt time.Time
			var rejectedBody []byte
			calls := 0
			b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				body, err := io.ReadAll(req.Body)
				if err != nil {
					t.Fatal(err)
				}
				if req.Method == limitedMethod {
					if rejectedAt.IsZero() {
						rejectedAt, rejectedBody = time.Now(), body
						res := interactionHTTP(429, `{"retry_after":0.001,"global":false}`)
						res.Header.Set("Retry-After", "0.025")
						return res, nil
					}
					if !bytes.Equal(rejectedBody, body) || time.Since(rejectedAt) < 25*time.Millisecond {
						t.Fatal("changed the payload or retried before Retry-After")
					}
				}
				if req.Method == http.MethodPost {
					var ack discordgo.InteractionResponse
					if err := json.Unmarshal(body, &ack); err != nil || ack.Type != discordgo.InteractionResponseDeferredChannelMessageWithSource || ack.Data == nil || ack.Data.Flags != discordgo.MessageFlagsEphemeral {
						t.Fatal("expected private deferred acknowledgement", err)
					}
					return interactionHTTP(204, ""), nil
				}
				if req.Method != http.MethodPatch || !bytes.Contains(body, []byte("Trạm huấn luyện của bạn")) {
					t.Fatal("expected the home panel")
				}
				return interactionHTTP(200, `{"id":"message"}`), nil
			})
			b.handle(b.Session, slashCommand(b, "uma-home", "private-token"))
			if calls != 3 || b.Requests.Load() != 1 || b.Failures.Load() != 0 {
				t.Fatalf("calls=%d requests=%d failures=%d", calls, b.Requests.Load(), b.Failures.Load())
			}
		})
	}
}

func TestInteractionRejectsWithoutExtraRequests(t *testing.T) {
	for _, tc := range []struct {
		name, body    string
		status, calls int
	}{
		{"no-wait-provided", "error from upstream: private-body", 429, 1},
		{"over-deadline", `{"retry_after":300}`, 429, 1},
		{"repeated", `{"retry_after":0.01}`, 429, 2},
		{"unknown-interaction", `{"code":10062,"message":"private-body"}`, 404, 1},
		{"uncertain", "private-body", 502, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := testBot(t)
			calls := 0
			b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodPost {
					return interactionHTTP(204, ""), nil
				}
				calls++
				return interactionHTTP(tc.status, tc.body), nil
			})
			b.handle(b.Session, slashCommand(b, "uma-home", "private-token"))
			if calls != tc.calls || b.Failures.Load() != 1 {
				t.Fatalf("unexpected error fallback after a failed edit: calls=%d failures=%d", calls, b.Failures.Load())
			}
		})
	}
}

func TestInteractionUnknownDelayRedactsResponse(t *testing.T) {
	b := testBot(t)
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		return interactionHTTP(429, "error with private-response"), nil
	})
	err := b.respond(slashCommand(b, "uma-home", "private-token").Interaction, &discordgo.InteractionResponse{Type: discordgo.InteractionResponseDeferredChannelMessageWithSource})
	var rate *discordgo.RateLimitError
	if !errors.As(err, &rate) || rate.RetryAfter != 0 || strings.Contains(err.Error(), "private-") || strings.Contains(safeMessage(err), "private-") {
		t.Fatal("expected a sanitized rate limit with unknown delay")
	}
}

func TestInteractionRetrySignals(t *testing.T) {
	for _, tc := range []struct {
		body, header, reset string
		want                time.Duration
		all                 bool
	}{
		{`{"retry_after":0.75}`, "0.01", "", 750 * time.Millisecond, false},
		{`{"retry_after":0.005,"global":true}`, "", "0.5", 500 * time.Millisecond, true},
		{`{"retry_after":"2.75"}`, "", "", 2750 * time.Millisecond, false},
		{"error code: 1015", "Wed, 21 Oct 2015 07:28:45 GMT", "", 45 * time.Second, true},
		{"<html>please wait</html>", "NaN", "-1", 0, true},
		{"", "+Inf", "1e50", 0, true},
	} {
		h := make(http.Header)
		h.Set("Date", "Wed, 21 Oct 2015 07:28:00 GMT")
		h.Set("Retry-After", tc.header)
		h.Set("X-RateLimit-Reset-After", tc.reset)
		_, got, all := parseInteractionLimit(h, []byte(tc.body))
		if got != tc.want || all != tc.all {
			t.Errorf("%+v: got %v, all=%v", tc, got, all)
		}
	}
}

func TestInteractionDeadlineAndCancellation(t *testing.T) {
	b := testBot(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		cancel()
		return interactionHTTP(429, `{"retry_after":1}`), nil
	})
	i := slashCommand(b, "uma-home", "token").Interaction
	i.ID = strconv.FormatInt((time.Now().Add(-5*time.Second).UnixMilli()-1420070400000)<<22, 10)
	err := b.respond(i, &discordgo.InteractionResponse{Type: discordgo.InteractionResponseDeferredChannelMessageWithSource})
	if !errors.Is(err, context.DeadlineExceeded) || calls != 0 {
		t.Fatal("attempted an expired callback", calls, err)
	}
	_, err = b.editResponse(ctx, i, &discordgo.WebhookEdit{})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal("cancellation did not stop retry", calls, err)
	}
}

func TestInteractionRetryDoesNotRepeatDaily(t *testing.T) {
	b := testBot(t)
	edits := 0
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost {
			return interactionHTTP(204, ""), nil
		}
		edits++
		body, err := io.ReadAll(req.Body)
		if err != nil || !bytes.Contains(body, []byte("Điểm danh thành công")) {
			t.Fatal("expected daily success on both attempts", err)
		}
		if edits == 1 {
			res := interactionHTTP(429, "error from edge")
			res.Header.Set("Retry-After", "0.01")
			return res, nil
		}
		return interactionHTTP(200, `{"id":"message"}`), nil
	})
	b.handle(b.Session, slashCommand(b, "daily", "private-token"))
	var credits int
	if err := b.Store.DB.QueryRow("SELECT COUNT(*) FROM ledger WHERE delta=3000").Scan(&credits); err != nil || credits != 1 || edits != 2 || b.Failures.Load() != 0 {
		t.Fatal("expected one committed daily reward", err, credits, edits)
	}
}
