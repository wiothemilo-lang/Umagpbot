// Package search retrieves bounded public evidence for Discord and Gemini.
// Only explicit web searches send keywords to a search provider. Game feeds
// have fixed URLs; regular /ask questions never go to a search engine.
package search

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
	"golang.org/x/sync/singleflight"
)

const (
	MaxResults  = 5
	MaxKeywords = 160
	MaxQuestion = 800
	maxExcerpt  = 1100
)

type Result struct {
	Title, Excerpt, URL, Provider string
	Image                         string
	Published                     time.Time
}

type Report struct {
	Results     []Result
	Unavailable []string
	Checked     time.Time
}

func (r Report) Evidence() []remote.Evidence {
	out := make([]remote.Evidence, 0, len(r.Results))
	for i, item := range r.Results {
		u, _ := url.Parse(item.URL)
		v := remote.Evidence{ID: i + 1, Site: item.Provider + " · " + u.Hostname(), Title: item.Title, Excerpt: item.Excerpt}
		if !item.Published.IsZero() {
			v.Published = item.Published.In(domain.VN).Format(time.RFC3339)
		}
		out = append(out, v)
	}
	return out
}

type Service struct {
	client                *remote.Client
	now                   func() time.Time
	group                 singleflight.Group
	slots                 chan struct{}
	mu                    sync.Mutex
	next                  map[string]time.Time
	cache                 map[[32]byte]Report
	Requests, Hits, Empty atomic.Int64
}

func New(c *remote.Client) *Service {
	return &Service{client: c, now: time.Now, slots: make(chan struct{}, 3), next: make(map[string]time.Time), cache: make(map[[32]byte]Report)}
}

var (
	ErrNoResults   = errors.New("không tìm thấy nguồn phù hợp. Hãy thử vài từ khóa cụ thể hơn hoặc dùng /ask-web với link bài viết")
	ErrUnavailable = errors.New("các nguồn tra cứu đang bận hoặc không phản hồi. Chưa xác minh được thông tin mới, hãy thử lại sau")
)

// Search may reuse snippets for a minute in the source browser. All game
// feeds and calls from Gemini's Live path use a fresh lookup.
func (s *Service) Search(ctx context.Context, keywords, scope string) (Report, error) {
	return s.search(ctx, keywords, scope, scope == "web")
}

func (s *Service) Live(ctx context.Context, keywords, scope string) (Report, error) {
	return s.search(ctx, keywords, scope, false)
}

func (s *Service) search(ctx context.Context, keywords, scope string, cached bool) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	keywords = strings.Join(strings.Fields(keywords), " ")
	if !slices.Contains([]string{"web", "Global", "JP", "game"}, scope) {
		return Report{}, errors.New("nguồn tra cứu không hợp lệ")
	}
	limit := MaxQuestion
	if scope == "web" {
		limit = MaxKeywords
	}
	if err := remote.ValidateWebText(keywords, limit); err != nil {
		return Report{}, err
	}
	if len(terms(keywords)) == 0 {
		return Report{}, errors.New("hãy nhập tên hoặc chủ đề cần tìm")
	}
	key := sha256.Sum256([]byte(scope + "\x00" + strings.ToLower(keywords)))
	groupKey := string(key[:])
	if cached {
		groupKey += "/cached"
	}
	ch := s.group.DoChan(groupKey, func() (any, error) {
		if cached {
			s.mu.Lock()
			r, ok := s.cache[key]
			s.mu.Unlock()
			if ok && s.now().Before(r.Checked.Add(time.Minute)) {
				s.Hits.Add(1)
				return r, nil
			}
		}
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		default:
			return Report{}, ErrUnavailable
		}
		s.Requests.Add(1)
		attempt, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		r := s.lookup(attempt, keywords, scope)
		if ctx.Err() != nil {
			return Report{}, ctx.Err()
		}
		if len(r.Results) == 0 {
			s.Empty.Add(1)
			if len(r.Unavailable) > 0 {
				return r, ErrUnavailable
			}
			return r, ErrNoResults
		}
		if scope == "web" && len(r.Unavailable) == 0 {
			s.mu.Lock()
			if len(s.cache) >= 64 {
				var oldest [32]byte
				var at time.Time
				for k, v := range s.cache {
					if at.IsZero() || v.Checked.Before(at) {
						oldest, at = k, v.Checked
					}
				}
				delete(s.cache, oldest)
			}
			s.cache[key] = r
			s.mu.Unlock()
		}
		return r, nil
	})
	select {
	case <-ctx.Done():
		return Report{}, ctx.Err()
	case got := <-ch:
		if got.Err != nil {
			return Report{}, got.Err
		}
		r := got.Val.(Report)
		r.Results = slices.Clone(r.Results)
		r.Unavailable = slices.Clone(r.Unavailable)
		return r, nil
	}
}

func (s *Service) Prune() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.cache {
		if !s.now().Before(v.Checked.Add(time.Minute)) {
			delete(s.cache, k)
		}
	}
}

type provider struct {
	name string
	get  func(context.Context) ([]Result, error)
}

func (s *Service) lookup(ctx context.Context, q, scope string) Report {
	var providers []provider
	if scope == "web" {
		providers = []provider{
			{"Mwmbl", func(ctx context.Context) ([]Result, error) { return s.mwmbl(ctx, q) }},
			{"Wikipedia", func(ctx context.Context) ([]Result, error) { return s.wikipedia(ctx, q) }},
		}
	} else {
		providers = s.gameProviders(q, scope)
	}
	type batch struct {
		items []Result
		err   error
	}
	batches := make([]batch, len(providers))
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Add(1)
		go func() { defer wg.Done(); batches[i].items, batches[i].err = p.get(ctx) }()
	}
	wg.Wait()
	r := Report{Checked: s.now()}
	for i, b := range batches {
		if b.err != nil {
			r.Unavailable = append(r.Unavailable, providers[i].name)
		}
	}
	// Interleave providers deterministically, preserving each provider's rank.
	seen := map[string]bool{}
	var match func(string) bool
	if scope == "web" {
		match = subjectFilter(normalized(q), false)
	}
	for n := 0; n < 32 && len(r.Results) < MaxResults; n++ {
		for _, b := range batches {
			if b.err != nil || n >= len(b.items) {
				continue
			}
			item := b.items[n]
			link, err := remote.PublicPage(item.URL)
			if err != nil || seen[link] || item.Title == "" || item.Excerpt == "" {
				continue
			}
			item.Title = domain.Clip(item.Title, 140)
			item.Excerpt = domain.Clip(matchingExcerpt(item.Title, item.Excerpt, match), maxExcerpt)
			if item.Excerpt == "" {
				continue
			}
			item.URL = link
			seen[link] = true
			r.Results = append(r.Results, item)
			if len(r.Results) == MaxResults {
				break
			}
		}
	}
	return r
}
