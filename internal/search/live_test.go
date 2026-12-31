package search_test

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
	"github.com/wiothemilo-lang/Umagpbot/internal/search"
)

// Opt-in contract check against the public services. No Discord or Gemini
// requests, environment files or user-provided queries are needed.
func TestPublicSearchLive(t *testing.T) {
	if os.Getenv("UMAGP_TEST_PUBLIC_SEARCH") != "1" {
		t.Skip("set UMAGP_TEST_PUBLIC_SEARCH=1 to query public APIs")
	}
	client := remote.New()
	defer client.HTTP.CloseIdleConnections()
	s := search.New(client)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	for _, tc := range []struct {
		q, scope string
		need     []string
	}{
		{"Umamusume", "web", []string{"Mwmbl", "Wikipedia EN"}},
		{"Hà Nội", "web", []string{"Wikipedia VI"}},
		{"Tin mới nhất Umamusume Global", "Global", []string{"Umapyoi · Global"}},
		{"Tin mới nhất Umamusume JP", "JP", []string{"Umapyoi · JP"}},
	} {
		t.Run(tc.q, func(t *testing.T) {
			r, err := s.Search(ctx, tc.q, tc.scope)
			if err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			for _, v := range r.Results {
				u, err := url.Parse(v.URL)
				if err != nil || u.Scheme != "https" || v.Excerpt == "" {
					t.Fatal("missing HTTPS evidence")
				}
				if !seen[v.Provider] {
					t.Logf("%s: %s · %s", v.Provider, u.Hostname(), v.Title)
				}
				seen[v.Provider] = true
			}
			t.Logf("checked=%s sources=%d unavailable=%v", r.Checked.Format(time.RFC3339), len(r.Evidence()), r.Unavailable)
			for _, p := range tc.need {
				if !seen[p] {
					t.Errorf("no live result from %s", p)
				}
			}
		})
	}
	t.Run("active JP banners", func(t *testing.T) {
		b, err := s.Banners(ctx)
		if err == search.ErrNoResults {
			t.Skip("no current JP banners in the feed")
		}
		if err != nil || !strings.Contains(b.Excerpt, "UTC+7") {
			t.Fatal("invalid JP banner times", err)
		}
		t.Log(b.Excerpt)
	})
}
