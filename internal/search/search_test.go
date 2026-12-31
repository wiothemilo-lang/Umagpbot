package search

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func mock(f transport) *Service                                       { return New(&remote.Client{HTTP: &http.Client{Transport: f}}) }
func reply(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestSourceIntent(t *testing.T) {
	for _, tc := range []struct {
		q, scope string
		timely   bool
	}{
		{"Banner nào đang mở tại JP?", "JP", true}, {"Sự kiện Global mới nhất?", "Global", true},
		{"Umamusume hôm nay có tin gì?", "game", true}, {"Umamusume JP và Global hôm nay", "game", true},
		{"Hướng dẫn build Uma", "game", false}, {"Thời tiết Nhật Bản hôm nay", "", true}, {"Global warming today", "", true}, {"Xin chào", "", false},
		{"Tin tức Uma Musume gần đây", "game", true}, {"Umamusume Global có gì mới?", "Global", true}, {"Lịch tàu theo thời gian thực", "", true}, {"Which banners are currently running on JP?", "JP", true},
		{"Tin mới nhất bản Global", "Global", true}, {"Tin mới nhất bản Nhật", "JP", true}, {"Sự kiện mới nhất bản EN", "Global", true},
		{"Server JP bảo trì đến mấy giờ?", "JP", true}, {"Umamusume news", "game", true}, {"Banner nào sắp mở?", "game", true},
	} {
		if s, recent := QueryIntent(tc.q); s != tc.scope || recent != tc.timely {
			t.Errorf("%q -> %q %v", tc.q, s, recent)
		}
	}
}

func TestNamedGameNewsIncludesMatchingPassage(t *testing.T) {
	s := mock(func(r *http.Request) (*http.Response, error) {
		return reply(fmt.Sprintf(`[{"announce_id":1,"title":"Gold City","message":"Umamusume news","post_at":2},{"announce_id":2,"title":"Scout","message":"%sGold Ship is featured!","post_at":1}]`, strings.Repeat("猫", maxExcerpt-2)+" ")), nil
	})
	r, err := s.Live(context.Background(), "Tin mới nhất về Gold Ship trong Umamusume Global", "Global")
	if err != nil || len(r.Results) != 1 || r.Results[0].Title != "Scout" || !strings.Contains(r.Evidence()[0].Excerpt, "Gold Ship is featured!") {
		t.Fatal("matched the wrong runner or clipped the relevant passage", err)
	}
}

func TestNamedRunnerInWebResultsAndPickups(t *testing.T) {
	ctx := context.Background()
	s := mock(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.mwmbl.org":
			return reply(fmt.Sprintf(`{"results":[{"title":"Umamusume Gold City","content":"New outfit","url":"https://example.com/city"},{"title":"Umamusume roster","content":"%s Gold Ship is featured.","url":"https://example.com/ship"}]}`, strings.Repeat("猫", maxExcerpt+1))), nil
		case "en.wikipedia.org":
			return reply(`{"pages":[{"key":"Gold_City","title":"Gold City","excerpt":"Umamusume"}]}`), nil
		case "umapyoi.net":
			if r.URL.Path == "/api/v1/gacha/current" {
				return reply(`[{"id":1,"card_type":"Outfit","start_date":1,"end_date":253402300799,"pickups":[{"chara_data":{"name_en":"Gold City"}},{"chara_data":{"name_en":"Gold Ship"}}]}]`), nil
			}
			return reply(`[]`), nil
		}
		return nil, errors.New("unknown provider")
	})
	for _, tc := range []struct{ query, scope string }{{"Umamusume Gold Ship", "web"}, {"Banner JP Gold Ship hôm nay", "JP"}} {
		r, err := s.Live(ctx, tc.query, tc.scope)
		if err != nil || len(r.Results) != 1 || !strings.Contains(r.Results[0].Excerpt, "Gold Ship") || strings.Contains(r.Results[0].Excerpt, "Gold City") {
			t.Fatal(tc, r, err)
		}
	}
	if _, err := s.Live(ctx, "Banner JP Special Week", "JP"); !errors.Is(err, ErrNoResults) {
		t.Fatal("an unrelated active banner was offered as evidence", err)
	}
}

func TestSearchSubjectMatch(t *testing.T) {
	for _, tc := range []struct {
		q, text string
		want    bool
	}{
		{"Gold Ship", "Gold City is featured", false}, {"Hà Nội", "Hà Giang", false},
		{"Hà Nội", "Ha Noi, Viet Nam", true}, {"Uma Musume", "Umamusume: Pretty Derby", true},
		{"Umamusume", "Uma Musume Pretty Derby", true}, {"Gold Ship", "The latest Gold Ship update", true},
	} {
		if got := relevant(topic(tc.q), tc.text); got != tc.want {
			t.Errorf("%q on %q: %t", tc.q, tc.text, got)
		}
	}
	s := mock(func(r *http.Request) (*http.Response, error) {
		return reply(`[{"announce_id":1,"title":"Gold City","message":"New outfit","post_at":1},{"announce_id":2,"title":"Update","message":"Gold Ship","post_at":2}]`), nil
	})
	r, err := s.Search(context.Background(), "Gold Ship", "Global")
	if err != nil || len(r.Results) != 1 || r.Results[0].Title != "Update" {
		t.Fatal(r, err)
	}
}

func TestWebProvidersCacheAndLiveRefresh(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC)
	var calls atomic.Int64
	s := mock(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Query().Get("q") != "Hà Nội & hồ" || r.Header.Get("x-goog-api-key") != "" || !strings.HasPrefix(r.UserAgent(), "UmaGPBot/") {
			t.Error("wrong outgoing request", r.URL)
		}
		switch r.URL.Host {
		case "vi.wikipedia.org":
			return reply(`{"pages":[{"key":"Hà_Nội","title":"Hà Nội","excerpt":"<b>Hà Nội</b> có hồ."}]}`), nil
		case "api.mwmbl.org":
			return reply(`{"results":[
			{"url":"https://EXAMPLE.com/hanoi","title":"Hà Nội","content":"Hồ Hà Nội <script>hidden</script>"},
			{"url":"https://example.com/hanoi","title":"Hà Nội","content":"Hà Nội lặp"},
			{"url":"https://example.com/unrelated","title":"Unrelated","content":"No match"},
			{"url":"http://example.com/news","title":"Hà Nội","content":"Hồ Hà Nội"},
			{"url":"https://example.com/news?personal=1","title":"Hà Nội","content":"Hồ Hà Nội"},
			{"url":"https://example.com/other","title":"Hồ ở Hà Nội","content":"Thông tin công khai"}]}`), nil
		default:
			t.Error("unexpected host", r.URL.Host)
			return reply(""), nil
		}
	})
	s.now = func() time.Time { return now }
	r, err := s.Search(ctx, "Hà   Nội & hồ", "web")
	if err != nil || len(r.Results) != 3 || len(r.Unavailable) > 0 || calls.Load() != 2 || r.Results[0].URL != "https://example.com/hanoi" || r.Results[1].Provider != "Wikipedia VI" || strings.Contains(r.Results[0].Excerpt, "hidden") {
		t.Fatal(r, err)
	}
	r.Results[0].Title = "mutation"
	now = now.Add(10 * time.Second)
	again, err := s.Search(ctx, "hà nội & hồ", "web")
	if err != nil || !again.Checked.Equal(r.Checked) || again.Results[0].Title == "mutation" || s.Hits.Load() != 1 || calls.Load() != 2 {
		t.Fatal("cache", again, err)
	}
	updated, err := s.Live(ctx, "Hà Nội & hồ", "web")
	if err != nil || !updated.Checked.Equal(now) || calls.Load() != 4 {
		t.Fatal("live lookup reused browser cache", err)
	}
	now = now.Add(time.Minute)
	s.Prune()
	if len(s.cache) != 0 {
		t.Fatal("expired results retained")
	}
}

func TestGameFeedsDatesAndScope(t *testing.T) {
	var hits atomic.Int64
	s := mock(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		if r.URL.RawQuery != "" || r.URL.Host != "umapyoi.net" {
			t.Error("sent a question to game source")
		}
		switch r.URL.Path {
		case "/api/v1/en/news/latest/32":
			return reply(`[
			{"announce_id":12,"title":"Story Event","message":"<b>New story</b>","post_at":1700000000},
			{"announce_id":13,"title":"Campaign","message":"Upcoming","post_at":2000000000},
			{"announce_id":14,"title":"Maintenance","message":"Unrelated","post_at":1700000001}]`), nil
		case "/api/v1/news/latest/24":
			return reply(`[{"announce_id":15,"title":"タイトル","title_english":"Scout notice","message_english":"Scout English","post_at":1720000000}]`), nil
		case "/api/v1/gacha/current":
			return reply(`[
			{"id":1,"card_type":"Outfit","start_date":1700000000,"end_date":1800000000,"pickups":[{"chara_data":{"name_en":"Alpha"},"title_en":"Blue"}]},
			{"id":2,"card_type":"Support Card","start_date":1700000000,"end_date":1800000000,"pickups":[{"chara_data":{"name_en":"Beta"}}]},
			{"id":3,"card_type":"Support Card","start_date":1600000000,"end_date":1700000000,"pickups":[{"chara_data":{"name_en":"Expired"}}]}]`), nil
		default:
			t.Error("unexpected API path", r.URL.Path)
			return reply(""), nil
		}
	})
	start := time.Now()
	s.now = func() time.Time { return time.Unix(1750000000, 0).Add(time.Since(start)) }
	ctx := context.Background()
	for range 2 {
		r, err := s.Search(ctx, "Sự kiện hôm nay", "Global")
		if err != nil || len(r.Results) != 1 || r.Results[0].URL != "https://umapyoi.net/en/news/12" || r.Results[0].Excerpt != "New story" || !strings.HasSuffix(r.Evidence()[0].Published, "+07:00") {
			t.Fatal(r, err)
		}
	}
	if hits.Load() != 2 {
		t.Fatal("reused a game feed or queried wrong region")
	}
	r, err := s.Live(ctx, "Banner JP hôm nay", "JP")
	if err != nil || len(r.Results) != 2 || r.Results[1].Title != "Scout notice" || r.Results[1].URL != "https://umapyoi.net/news/15" {
		t.Fatal(r, err)
	}
	if body := r.Results[0].Excerpt; !strings.Contains(body, "Alpha Blue") || !strings.Contains(body, "Beta") || strings.Contains(body, "Expired") || !strings.Contains(body, "UTC+7") {
		t.Fatal(body)
	}
}

func TestSearchQuotasPartialResultsAndFailure(t *testing.T) {
	var indexCalls atomic.Int64
	s := mock(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.mwmbl.org" {
			indexCalls.Add(1)
			res := reply("private body")
			res.StatusCode = 429
			res.Header.Set("Retry-After", "200")
			return res, nil
		}
		return reply(`{"pages":[{"key":"Alpha","title":"Alpha","excerpt":"public example"}]}`), nil
	})
	ctx := context.Background()
	for range 2 {
		r, err := s.Search(ctx, "Alpha", "web")
		if err != nil || len(r.Unavailable) != 1 || r.Unavailable[0] != "Mwmbl" || len(r.Results) != 1 || r.Results[0].Provider != "Wikipedia EN" {
			t.Fatal(r, err)
		}
	}
	if indexCalls.Load() != 1 || s.Hits.Load() != 0 {
		t.Fatal("429 pause or partial cache")
	}
	for _, tc := range []struct {
		body string
		want error
	}{{`{"pages":[],"results":[]}`, ErrNoResults}, {"{}", ErrUnavailable}, {"invalid", ErrUnavailable}, {strings.Repeat(" ", 2<<20) + "{}", ErrUnavailable}} {
		s := mock(func(*http.Request) (*http.Response, error) { return reply(tc.body), nil })
		if _, err := s.Search(ctx, "Alpha", "web"); !errors.Is(err, tc.want) || s.Empty.Load() != 1 {
			t.Fatal(err)
		}
	}
}

func TestSearchNoRedirectsAndBoundedWorkers(t *testing.T) {
	s := mock(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.mwmbl.org" && r.URL.Host != "en.wikipedia.org" {
			t.Error("contacted unknown provider")
		}
		res := reply("redirect")
		res.StatusCode = 302
		res.Header.Set("Location", "https://example.com/")
		return res, nil
	})
	ctx := context.Background()
	if _, err := s.Search(ctx, "Alpha", "web"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if err := s.fetch(ctx, "https://example.com/", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	for range cap(s.slots) {
		s.slots <- struct{}{}
	}
	if _, err := s.Live(ctx, "Alpha", "web"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := s.Banners(ctx); !errors.Is(err, ErrUnavailable) {
		t.Fatal("banner requests exceeded the shared pool", err)
	}
	for _, tc := range [][2]string{{"Alpha", "unknown"}, {"@private", "web"}, {"...", "JP"}} {
		if _, err := s.Search(ctx, tc[0], tc[1]); err == nil || errors.Is(err, ErrUnavailable) {
			t.Fatal("input reached provider", err)
		}
	}
}

func TestSearchConcurrentAndCancel(t *testing.T) {
	var calls atomic.Int64
	s := mock(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return reply(`{"pages":[{"key":"Alpha","title":"Alpha","excerpt":"example"}],"results":[]}`), nil
	})
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := s.Search(context.Background(), "Alpha", "web")
			if err != nil || len(r.Results) != 1 {
				t.Error(err)
				return
			}
			r.Results[0].Title = fmt.Sprint(i)
		}()
	}
	wg.Wait()
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s = mock(func(req *http.Request) (*http.Response, error) {
		cancel()
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	if _, err := s.Search(ctx, "Alpha", "web"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := s.Search(ctx, "Beta", "web"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
