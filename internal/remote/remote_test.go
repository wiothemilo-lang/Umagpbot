package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(body, ct string, status int) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{ct}}, Body: io.NopCloser(strings.NewReader(body))}
}
func client(fn roundTrip) *Client { return &Client{HTTP: &http.Client{Transport: fn}} }
func TestURLGuardAndSize(t *testing.T) {
	for _, u := range []string{"file:///etc/passwd", "http://127.0.0.1/x", "http://[::1]/", "http://10.0.0.1/", "http://169.254.169.254/", "https://user:pass@example.com/"} {
		if ValidateURL(u) == nil {
			t.Fatal(u)
		}
	}
	c := client(func(r *http.Request) (*http.Response, error) { return response("123456", "text/plain", 200), nil })
	if _, _, err := c.Get(context.Background(), "https://example.com/x", 5); err == nil {
		t.Fatal("unbounded response")
	}
}

func TestPublicIPBlocklist(t *testing.T) {
	blocked := []string{
		"http://100.64.0.0/",
		"http://100.127.255.255/",
		"http://192.0.2.0/",
		"http://198.18.0.0/",
		"http://198.19.255.255/",
		"http://198.51.100.0/",
		"http://203.0.113.255/",
		"http://0.1.2.3/",
		"http://240.0.0.0/",
		"http://255.255.255.255/",
		"http://[100::1]/",
		"http://[2001:2::1]/",
		"http://[2001:db8::1]/",
		"http://[3fff:0fff:ffff:ffff:ffff:ffff:ffff:ffff]/",
		"http://[fec0::1]/",
		"http://[::ffff:127.0.0.1]/",
		"http://[::ffff:100.64.0.1]/",
	}
	for _, u := range blocked {
		if err := ValidateURL(u); err == nil {
			t.Errorf("ValidateURL(%q) allowed non-public address", u)
		}
	}
	allowed := []string{
		"https://8.8.8.8/",
		"https://100.63.255.255/",
		"https://100.128.0.0/",
		"https://192.0.3.1/",
		"https://198.20.0.1/",
		"https://203.0.114.1/",
		"https://[2001:3::1]/",
		"https://[2001:db9::1]/",
		"https://[3fff:1000::1]/",
		"https://[2606:4700:4700::1111]/",
	}
	for _, u := range allowed {
		if err := ValidateURL(u); err != nil {
			t.Errorf("ValidateURL(%q) rejected public address: %v", u, err)
		}
	}
	if publicIP(nil) || publicIP([]byte{1, 2, 3}) {
		t.Fatal("invalid IP must not be public")
	}
}

func TestHTTPCancellationPreservesCause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c := client(func(r *http.Request) (*http.Response, error) { cancel(); return nil, context.Canceled })
	_, _, err := c.Get(ctx, "https://example.com/private", 100)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("lost context cancellation", err)
	}
}
func TestAIValidationQuotaAndCancellation(t *testing.T) {
	c := client(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("x-goog-api-key") != "test-secret" {
			t.Error("missing API key header")
		}
		if strings.Contains(r.URL.RawQuery, "test-secret") {
			t.Error("key in URL")
		}
		return response(`{"candidates":[{"content":{"parts":[{"text":"Xin chào"}]}}]}`, "application/json", 200), nil
	})
	a := NewAI(c, "test-secret", "test-model", 1)
	text, err := a.Text(context.Background(), "hello", false)
	if err != nil || text != "Xin chào" {
		t.Fatal(text, err)
	}
	a.slots <- struct{}{}
	if _, err = a.Text(context.Background(), "hello", false); err == nil {
		t.Fatal("quota limit ignored")
	}
	<-a.slots
	c.HTTP.Transport = roundTrip(func(r *http.Request) (*http.Response, error) { return response("{}", "application/json", 429), nil })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = a.Text(ctx, "hello", false); err == nil {
		t.Fatal("retry not cancelled")
	}
	c.HTTP.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		return response(`{"candidates":[]}`, "application/json", 200), nil
	})
	if _, err = a.Text(context.Background(), "hello", false); err == nil {
		t.Fatal("empty model response")
	}
}
func TestCharacterSingleflightAndFilters(t *testing.T) {
	var calls atomic.Int64
	var characters []map[string]any
	for i := 0; i < 25; i++ {
		characters = append(characters, map[string]any{"id": fmt.Sprint(i), "name_en": fmt.Sprintf("Uma %d", i), "category_label_en": "Umamusume", "thumb_img": "https://example.com/image.png", "birthday": "December 29"})
	}
	characters = append(characters, map[string]any{"name_en": "Tazuna Hayakawa", "category_label_en": "Staff"})
	raw, _ := json.Marshal(characters)
	c := client(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		time.Sleep(20 * time.Millisecond)
		return response(string(raw), "application/json", 200), nil
	})
	u := NewUma(c)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := u.Sync(context.Background(), false); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("requests:", calls.Load())
	}
	if len(u.Pool()) != 25 {
		t.Fatal(len(u.Pool()))
	}
	found, err := u.Find(context.Background(), "Uma 3")
	if err != nil || found.Name != "Uma 3" {
		t.Fatal(found, err)
	}
	birthdays, err := u.Birthdays(context.Background(), 12, 29)
	if err != nil || len(birthdays) != 25 {
		t.Fatal(len(birthdays), err)
	}
}
func TestBirthdaysAndImageExtraction(t *testing.T) {
	for _, raw := range []string{"March 6", "3月6日", "03/06", "2020-03-06"} {
		has, match := Birthday(map[string]any{"birthday": raw}, 3, 6)
		if !has || !match {
			t.Fatal(raw)
		}
	}
	if image := ImageURL(map[string]any{"url": "https://example.com/character/1", "image": "/images/uma.png"}); image != "https://umapyoi.net/images/uma.png" {
		t.Fatal(image)
	}
}

func TestDoWithMaxInt64Limit(t *testing.T) {
	c := client(func(r *http.Request) (*http.Response, error) { return response("hello world", "text/plain", 200), nil })
	data, ct, err := c.Do(context.Background(), "GET", "https://example.com/", nil, nil, math.MaxInt64)
	if err != nil || string(data) != "hello world" || ct != "text/plain" {
		t.Fatal(data, ct, err)
	}
	if _, _, err := c.Do(context.Background(), "GET", "https://example.com/", nil, nil, -1); err == nil {
		t.Fatal("negative limit accepted")
	}
}

func TestHTTPErrorDelay(t *testing.T) {
	cases := []struct {
		retryAfter string
		attempt    int
		want       time.Duration
	}{
		{"2", 0, 2 * time.Second},
		{"240", 0, 30 * time.Second},
		{"", 0, 1500 * time.Millisecond},
		{"", 1, 3000 * time.Millisecond},
	}
	for _, tc := range cases {
		e := &HTTPError{Status: 503, RetryAfter: tc.retryAfter}
		if got := e.Delay(tc.attempt); got != tc.want {
			t.Fatalf("RetryAfter %q attempt %d: got %v want %v", tc.retryAfter, tc.attempt, got, tc.want)
		}
	}
	future := time.Now().Add(time.Hour)
	e := &HTTPError{Status: 503, RetryAfter: future.Format(http.TimeFormat)}
	if got := e.Delay(0); got != 30*time.Second {
		t.Fatal(got)
	}
}
