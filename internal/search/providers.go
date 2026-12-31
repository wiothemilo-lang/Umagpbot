package search

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/wiothemilo-lang/Umagpbot/internal/news"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
)

// Never send a query or receive data from a redirect target. All hosts and
// paths are fixed; only the escaped q parameter can contain search terms.
func (s *Service) fetch(ctx context.Context, endpoint string, dst any) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return ErrUnavailable
	}
	var interval time.Duration
	switch u.Host {
	case "api.mwmbl.org":
		interval = 1100 * time.Millisecond
	case "vi.wikipedia.org", "en.wikipedia.org", "umapyoi.net":
		interval = 210 * time.Millisecond
	default:
		return ErrUnavailable
	}
	if err := s.waitTurn(ctx, u.Host, interval); err != nil {
		return err
	}
	hc := *s.client.HTTP
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client := remote.Client{HTTP: &hc}
	raw, _, err := client.Do(ctx, http.MethodGet, endpoint, nil, map[string]string{"User-Agent": "UmaGPBot/2.2 (+https://github.com/wiothemilo-lang/Umagpbot)", "Accept": "application/json"}, 2<<20)
	if err != nil {
		var he *remote.HTTPError
		if errors.As(err, &he) && he.Status == 429 {
			s.mu.Lock()
			now := s.now()
			pause := now.Add(max(time.Minute, remote.RetryDelay(he.RetryAfter, now)))
			if pause.After(s.next[u.Host]) {
				s.next[u.Host] = pause
			}
			s.mu.Unlock()
		}
		return ErrUnavailable
	}
	if json.Unmarshal(raw, dst) != nil {
		return ErrUnavailable
	}
	return nil
}

// Recheck after waiting: a concurrent response might have set Retry-After.
func (s *Service) waitTurn(ctx context.Context, host string, interval time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, 2600*time.Millisecond)
	defer cancel()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.mu.Lock()
		now := s.now()
		delay := s.next[host].Sub(now)
		if delay <= 0 {
			s.next[host] = now.Add(interval)
		}
		s.mu.Unlock()
		if delay <= 0 {
			return nil
		}
		if delay > 2500*time.Millisecond {
			return ErrUnavailable
		}
		if err := remote.Wait(ctx, delay); err != nil {
			return err
		}
	}
}

func (s *Service) mwmbl(ctx context.Context, q string) ([]Result, error) {
	var result struct {
		Results []struct{ Title, Content, URL string } `json:"results"`
	}
	if err := s.fetch(ctx, "https://api.mwmbl.org/api/v2/search/?q="+url.QueryEscape(q), &result); err != nil || result.Results == nil {
		return nil, ErrUnavailable
	}
	var items []Result
	for _, hit := range result.Results[:min(32, len(result.Results))] {
		if len(hit.Title) > 2000 || len(hit.Content) > 8000 {
			continue
		}
		items = append(items, Result{Title: news.Clean(hit.Title), Excerpt: news.Clean(hit.Content), URL: hit.URL, Provider: "Mwmbl"})
	}
	return items, nil
}

func (s *Service) wikipedia(ctx context.Context, q string) ([]Result, error) {
	lang := "en"
	if strings.IndexFunc(q, func(r rune) bool { return r > 127 && unicode.IsLetter(r) && unicode.In(r, unicode.Latin) }) >= 0 {
		lang = "vi"
	}
	base := "https://" + lang + ".wikipedia.org"
	var hits struct {
		Pages []struct{ Key, Title, Excerpt string } `json:"pages"`
	}
	if err := s.fetch(ctx, base+"/w/rest.php/v1/search/page?limit=5&q="+url.QueryEscape(q), &hits); err != nil || hits.Pages == nil {
		return nil, ErrUnavailable
	}
	var items []Result
	for _, hit := range hits.Pages[:min(5, len(hits.Pages))] {
		if hit.Key == "" || len(hit.Title) > 2000 || len(hit.Excerpt) > 8000 {
			continue
		}
		items = append(items, Result{Title: news.Clean(hit.Title), Excerpt: news.Clean(hit.Excerpt), URL: base + "/wiki/" + url.PathEscape(hit.Key), Provider: "Wikipedia " + strings.ToUpper(lang)})
	}
	return items, nil
}
