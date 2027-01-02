package remote

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func aiReply(text string) *http.Response {
	return response(fmt.Sprintf(`{"candidates":[{"content":{"parts":[{"text":%q}]}}]}`, text), "application/json", 200)
}

func TestAIWindowsAndAnswerScopes(t *testing.T) {
	now := time.Now()
	var calls atomic.Int64
	a := NewAI(client(func(*http.Request) (*http.Response, error) {
		return aiReply(fmt.Sprint(calls.Add(1))), nil
	}), "placeholder", "model", 2)
	a.UserHourlyLimit = 2
	a.now = func() time.Time { return now }
	ctx := context.Background()
	alice, bob := WithAIUser(ctx, "alice"), WithAIUser(ctx, "bob")
	check := func(want string, f func(context.Context, string) (string, error), ctx context.Context) {
		t.Helper()
		if got, err := f(ctx, "same text"); err != nil || got != want {
			t.Fatal(got, want, err)
		}
	}
	check("1", a.UserText, alice)
	check("1", a.UserText, alice)
	check("2", a.UserText, bob)
	check("3", a.SharedText, alice)
	check("3", a.SharedText, bob)
	check("1", a.UserText, alice)
	if _, err := a.Text(alice, "quiz", true); err == nil || !strings.Contains(err.Error(), "2 lượt") {
		t.Fatal(err)
	}
	if st := a.Status("alice"); st.Used != 2 || st.Hits != 3 || st.Rejections != 1 || !st.Reset.Equal(now.Add(time.Hour)) {
		t.Fatal(st)
	}
	if st := a.Status("bob"); st.Used != 1 {
		t.Fatal(st)
	}
	for i := 0; i < 2; i++ {
		if _, err := a.Text(ctx, "quiz", true); err != nil {
			t.Fatal(err)
		}
	}
	if n := calls.Load(); n != 5 {
		t.Fatal("quiz must bypass the answer cache", n)
	}
	now = now.Add(15 * time.Minute)
	check("6", a.SharedText, bob)
	now = now.Add(45 * time.Minute)
	a.Prune()
	if len(a.usage.windows) != 0 || len(a.usage.answers) != 0 {
		t.Fatal("expired identities or replies retained")
	}
	if st := a.Status("alice"); st.Used != 0 || !st.Reset.IsZero() {
		t.Fatal(st)
	}
	check("7", a.UserText, alice)
	for i := 0; i < maxAnswers+4; i++ {
		if _, err := a.SharedText(ctx, fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	if len(a.usage.answers) != maxAnswers {
		t.Fatal("unbounded cache")
	}
}

func TestAI429SuppressesFanoutAndKeepsCache(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	var calls atomic.Int64
	a := NewAI(client(func(*http.Request) (*http.Response, error) {
		n := calls.Add(1)
		if n == 1 || n >= 5 {
			return aiReply("ok"), nil
		}
		res := response("private-body", "text/plain", 429)
		if n == 2 {
			res.Header.Set("Retry-After", "240")
		}
		return res, nil
	}), "private-data", "model", 1)
	a.UserHourlyLimit = 10
	a.now = func() time.Time { return now }
	ctx := WithAIUser(context.Background(), "alice")
	if _, err := a.UserText(ctx, "cache"); err != nil {
		t.Fatal(err)
	}
	for i, delay := range []time.Duration{240 * time.Second, 2 * time.Minute, 4 * time.Minute} {
		for j := 0; j < 5; j++ {
			_, err := a.Text(ctx, "private-query", false)
			if err == nil || !strings.Contains(err.Error(), "429") || strings.Contains(err.Error(), "private-") {
				t.Fatal(err)
			}
		}
		if got, err := a.UserText(ctx, "cache"); err != nil || got != "ok" {
			t.Fatal(got, err)
		}
		st := a.Status("alice")
		if st.Used != i+2 || st.Limits != int64(i+1) || !st.PausedUntil.Equal(now.Add(delay)) {
			t.Fatal(st)
		}
		now = now.Add(delay)
	}
	if got, err := a.Text(ctx, "resumed", false); err != nil || got != "ok" || calls.Load() != 5 {
		t.Fatal(got, err, calls.Load())
	}
	if v := RetryDelay(now.Add(time.Hour).Format(http.TimeFormat), now); v != time.Hour {
		t.Fatal(v)
	}
	if v := RetryDelay("1.5", now); v != 1500*time.Millisecond {
		t.Fatal(v)
	}
	for _, header := range []string{"-1", "NaN", "+Inf", "1e60", "n/a"} {
		if v := RetryDelay(header, now); v != 0 {
			t.Fatal(header, v)
		}
	}
}

func TestAIConcurrentCacheAndCancellation(t *testing.T) {
	var calls atomic.Int64
	started, resume := make(chan struct{}), make(chan struct{})
	a := NewAI(client(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-resume
		return aiReply("success"), nil
	}), "placeholder", "model", 1)
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := a.SharedText(context.Background(), "public")
			if got != "success" || err != nil {
				t.Error(got, err)
			}
		}()
	}
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.SharedText(ctx, "public"); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	close(resume)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func TestAIFailedOrOversizedRepliesAreNotCached(t *testing.T) {
	var calls atomic.Int64
	a := NewAI(client(func(*http.Request) (*http.Response, error) {
		switch calls.Add(1) {
		case 1:
			return response("{}", "application/json", 403), nil
		case 2:
			return aiReply(""), nil
		case 3:
			return aiReply(strings.Repeat("a", 8193)), nil
		}
		return aiReply("ok"), nil
	}), "placeholder", "model", 1)
	for i := 0; i < 5; i++ {
		got, err := a.SharedText(context.Background(), "profile")
		if (i < 2) != (err != nil) || (i >= 3 && got != "ok") {
			t.Fatal(i, err)
		}
	}
	if calls.Load() != 4 || a.Status("").ConfigErrors != 1 {
		t.Fatal(calls.Load())
	}
}
