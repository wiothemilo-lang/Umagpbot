package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
