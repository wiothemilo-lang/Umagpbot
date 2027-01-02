package news

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/mmcdole/gofeed"
	"github.com/wiothemilo-lang/Umagpbot/internal/config"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
	"golang.org/x/sync/singleflight"
)

type Source struct {
	ID, Name, Kind, Lang, URL, Handle string
	Filter                            bool
}
type SourceStatus struct {
	At    time.Time
	Error string
	Count int
}
type cached struct {
	items []domain.Article
	at    time.Time
	err   string
}
type Crawler struct {
	Client   *remote.Client
	Sources  []Source
	mu       sync.Mutex
	cache    map[string]cached
	channels map[string]string
	group    singleflight.Group
}

func New(c *remote.Client, cfg config.Config) *Crawler {
	value := func(s, d string) string {
		if s != "" {
			return s
		}
		return d
	}
	return &Crawler{Client: c, Sources: []Source{
		{"uma-official", "Umamusume Official News", "web_official", "en", "https://umamusume.com/news/", "", false},
		{"game8-uma", "Game8 Umamusume", "web_game8", "en", "https://game8.co/games/Umamusume-Pretty-Derby/archives/535883", "", false},
		{"yt-nosoydarku", "YouTube • @nosoydarku", "youtube", "en", "https://www.youtube.com/@nosoydarku/shorts", "", true},
		{"yt-atlasum4", "YouTube • @AtlasUM4", "youtube", "en", "https://www.youtube.com/@AtlasUM4/shorts", "", false},
		{"x-umamusume-eng", "X • @umamusume_eng", "x", "en", cfg.XEN, "umamusume_eng", false},
		{"x-uma-musu", "X • @uma_musu (JP)", "x", "ja", cfg.XJP, "uma_musu", false},
		{"fb-umamusume-eng", "Facebook • Umamusume EN", "facebook", "en", value(cfg.Facebook, "https://news.google.com/rss/search?q=site:facebook.com/umamusume.eng&hl=en-US&gl=US&ceid=US:en"), "", false},
	}, cache: map[string]cached{}, channels: map[string]string{}}
}
func (c *Crawler) Status() map[string]SourceStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]SourceStatus{}
	for k, v := range c.cache {
		out[k] = SourceStatus{v.at, v.err, len(v.items)}
	}
	return out
}
func (c *Crawler) Fetch(ctx context.Context, disabled []string, force, ignoreAge bool) ([]domain.Article, error) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	out := []domain.Article{}
	success := 0
	for _, source := range c.Sources {
		if slices.Contains(disabled, source.ID) {
			continue
		}
		wg.Add(1)
		go func(src Source) {
			defer wg.Done()
			items, err := c.one(ctx, src, force)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				success++
			}
			for _, a := range items {
				if ignoreAge || (!a.Published.IsZero() && a.Published.After(time.Now().Add(-72*time.Hour))) {
					out = append(out, a)
				}
			}
		}(source)
	}
	wg.Wait()
	slices.SortStableFunc(out, func(a, b domain.Article) int { return b.Published.Compare(a.Published) })
	if success == 0 && len(out) == 0 {
		return out, fmt.Errorf("không lấy được tin từ các nguồn đang bật")
	}
	return out, nil
}
func (c *Crawler) one(ctx context.Context, src Source, force bool) ([]domain.Article, error) {
	c.mu.Lock()
	v, ok := c.cache[src.ID]
	c.mu.Unlock()
	if ok && !force && time.Since(v.at) < 2*time.Minute {
		if v.err != "" {
			return slices.Clone(v.items), fmt.Errorf("%s", v.err)
		}
		return slices.Clone(v.items), nil
	}
	value, err, _ := c.group.Do(src.ID, func() (any, error) {
		ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
		defer cancel()
		var items []domain.Article
		var err error
		switch src.Kind {
		case "web_official", "web_game8":
			items, err = c.web(ctx, src)
		case "youtube":
			items, err = c.youtube(ctx, src)
		case "x":
			items, err = c.x(ctx, src)
		default:
			items, err = c.rss(ctx, src, src.URL)
		}
		state := cached{items: items, at: time.Now()}
		if err != nil {
			state.err = err.Error()
		}
		c.mu.Lock()
		c.cache[src.ID] = state
		c.mu.Unlock()
		return items, err
	})
	if value == nil {
		return nil, err
	}
	return slices.Clone(value.([]domain.Article)), err
}
func article(src Source, title, body, link string, published time.Time) domain.Article {
	a := domain.Article{ID: ID(link), Title: domain.Clip(title, 200), Body: domain.Clip(body, 850), URL: link, Source: src.Name, SourceID: src.ID, Type: src.Kind, Lang: src.Lang, Published: published}
	if src.Kind == "web_game8" {
		a.ID = ID("game8:" + Normalize(title))
	}
	if src.Kind == "facebook" {
		a.ID = ID("fb:" + Normalize(title))
	}
	return a
}
func resolve(base, ref string) string {
	if strings.TrimSpace(ref) == "" {
		return ""
	}
	b, e := url.Parse(base)
	if e != nil {
		return ""
	}
	r, e := url.Parse(ref)
	if e != nil {
		return ""
	}
	return b.ResolveReference(r).String()
}

// parseDate prefers gofeed's parsed instant, but corrects two systematic
// gofeed deviations and fills formats it cannot parse:
//   - Named zones (JST, PST, ...), including parenthesized ones like "(JST)",
//     are parsed as UTC, shifting the instant by hours; reinterpret the wall
//     clock in that zone. A numeric offset already pins the instant, so never
//     reinterpret it when one is present.
//   - A trailing "(JST)"-style zone name after a numeric offset is dropped by
//     gofeed; strip it and retry.
//   - Formats gofeed rejects ("Dec 29, 2026 9:00 AM", "2026/12/29 09:00:00")
//     get a small explicit fallback set. English-oriented layouts only; the
//     offset-less ones are treated as UTC like gofeed does.
var (
	trailingZoneName   = regexp.MustCompile(`\s*\([^)]*\)\s*$`)
	numericZoneOffsets = []*regexp.Regexp{
		regexp.MustCompile(`[+-]\d{4}`),
		regexp.MustCompile(`[+-]\d{2}:\d{2}`),
		regexp.MustCompile(`(?:^|\s)[+-]\d{2}(?:\s|\(|$)`),
	}
	zoneAbbreviations = []string{"JST", "KST", "UTC", "GMT", "UT", "EST", "EDT", "CST", "CDT", "MST", "MDT", "PST", "PDT", "AKST", "AKDT", "HST"}
)

func hasNumericOffset(s string) bool {
	for _, re := range numericZoneOffsets {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

func parseDate(raw string, parsed *time.Time) time.Time {
	if parsed != nil {
		if !hasNumericOffset(raw) {
			if loc := zoneLocation(zoneAbbrev(raw)); loc != nil {
				// Parsed stores the wall clock as UTC; move it to the zone.
				return time.Date(parsed.Year(), parsed.Month(), parsed.Day(), parsed.Hour(), parsed.Minute(), parsed.Second(), parsed.Nanosecond(), loc)
			}
		}
		return *parsed
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	stripped := trailingZoneName.ReplaceAllString(s, "")
	z := ""
	if !hasNumericOffset(s) {
		z = zoneAbbrev(s)
	}
	for _, layout := range []string{
		time.RFC1123Z, time.RFC1123,
		"Mon, 02 Jan 2006 15:04:05 -0700",
		"02 Jan 2006 15:04:05 -0700",
		"Mon, 2 Jan 2006 15:04:05 -0700",
		"02 Jan 2006 15:04 -0700",
		"Mon, 02 Jan 2006 15:04:05",
		"Mon, 2 Jan 2006 15:04:05",
		"02 Jan 2006 15:04:05",
		"02 Jan 2006 15:04",
		"Jan 2, 2006 3:04 PM",
		"Jan 02, 2006 03:04 PM",
		"Jan 2, 2006 15:04:05",
		"January 2, 2006 3:04 PM",
		"2006/01/02 15:04:05",
		"2006/01/02 15:04",
		"2006/01/02",
		"2006-01-02 3:04 PM",
	} {
		for _, cand := range []string{s, stripped} {
			if t, err := time.Parse(layout, cand); err == nil {
				if z != "" {
					if loc := zoneLocation(z); loc != nil {
						return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), loc)
					}
				}
				return t
			}
		}
	}
	return time.Time{}
}

func zoneAbbrevSuffix(s string) string {
	s = strings.TrimSpace(s)
	for _, z := range zoneAbbreviations {
		if strings.HasSuffix(s, " "+z) {
			return z
		}
	}
	return ""
}

func parenZoneAbbrev(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasSuffix(s, ")") {
		return ""
	}
	open := strings.LastIndexByte(s, '(')
	if open < 0 {
		return ""
	}
	inner := strings.TrimSpace(s[open+1 : len(s)-1])
	for _, z := range zoneAbbreviations {
		if inner == z {
			return z
		}
	}
	return ""
}

func zoneAbbrev(s string) string {
	if z := zoneAbbrevSuffix(s); z != "" {
		return z
	}
	return parenZoneAbbrev(s)
}

func zoneLocation(abbr string) *time.Location {
	switch abbr {
	case "JST":
		return time.FixedZone("JST", 9*60*60)
	case "KST":
		return time.FixedZone("KST", 9*60*60)
	case "EST":
		return time.FixedZone("EST", -5*60*60)
	case "EDT":
		return time.FixedZone("EDT", -4*60*60)
	case "CST":
		return time.FixedZone("CST", -6*60*60)
	case "CDT":
		return time.FixedZone("CDT", -5*60*60)
	case "MST":
		return time.FixedZone("MST", -7*60*60)
	case "MDT":
		return time.FixedZone("MDT", -6*60*60)
	case "PST":
		return time.FixedZone("PST", -8*60*60)
	case "PDT":
		return time.FixedZone("PDT", -7*60*60)
	case "AKST":
		return time.FixedZone("AKST", -9*60*60)
	case "AKDT":
		return time.FixedZone("AKDT", -8*60*60)
	case "HST":
		return time.FixedZone("HST", -10*60*60)
	default:
		return nil // UTC/GMT/UT: gofeed is already correct
	}
}
func junk(s string) bool {
	if len([]rune(s)) < 8 {
		return true
	}
	return slices.Contains([]string{"umamusume: pretty derby - facebook", "umamusume: pretty derby | facebook", "umamusume: pretty derby", "facebook", "x"}, strings.ToLower(strings.TrimSpace(s)))
}
func (c *Crawler) rss(ctx context.Context, src Source, u string) ([]domain.Article, error) {
	raw, _, err := c.Client.Get(ctx, u, 4<<20)
	if err != nil {
		return nil, err
	}
	return ParseFeed(raw, src)
}
func ParseFeed(raw []byte, src Source) ([]domain.Article, error) {
	feed, err := gofeed.NewParser().ParseString(string(raw))
	if err != nil {
		return nil, fmt.Errorf("RSS không hợp lệ")
	}
	items := []domain.Article{}
	seenIDs := map[string]bool{}
	for _, entry := range feed.Items {
		if len(items) >= 15 {
			break
		}
		title := Clean(entry.Title)
		link := strings.TrimSpace(entry.Link)
		if junk(title) || link == "" || strings.HasPrefix(title, "RT by ") {
			continue
		}
		// Atom/JSON Feed carry the long text in Content, not Description.
		bodySrc := entry.Description
		if len([]rune(Clean(bodySrc))) < 40 && len([]rune(Clean(entry.Content))) > len([]rune(Clean(bodySrc))) {
			bodySrc = entry.Content
		}
		body := Clean(bodySrc)
		if body == title {
			body = ""
		}
		if src.Filter {
			hay := strings.ToLower(title + " " + body)
			match := false
			for _, s := range []string{"umamusume", "uma musume", "pretty derby", "uma ", "cygames", "tracen", "gold ship", "oguri", "special week", "kitasan", "tokai teio", "mejiro", "rice shower", "haru urara", "satono", "symboli", "daiwa scarlet", "vodka", "agnes tachyon", "manhattan cafe", "still in love", "gentildonna", "orfevre", "almond eye", "katsuragi", "daiichi ruby", "twin turbo", "mr. c.b"} {
				match = match || strings.Contains(hay, s)
			}
			if !match {
				continue
			}
		}
		published := parseDate(entry.Published, entry.PublishedParsed)
		if published.IsZero() {
			published = parseDate(entry.Updated, entry.UpdatedParsed)
		}
		if src.Kind == "x" {
			link = normalizeX(link)
		}
		a := article(src, title, body, link, published)
		if src.Kind == "web_official" {
			a.ID = ID(Normalize(title))
		}
		if entry.Image != nil && !remote.BadImage(entry.Image.URL) {
			a.Image = entry.Image.URL
		}
		if a.Image == "" {
			for _, enc := range entry.Enclosures {
				if strings.HasPrefix(strings.ToLower(enc.Type), "image/") && !remote.BadImage(enc.URL) {
					a.Image = enc.URL
					break
				}
			}
		}
		// media:thumbnail is deliberately preferred; only fall back to
		// media:content when it declares an image (a video URL as the
		// embed image breaks Discord and overrides the real thumbnail).
		if a.Image == "" {
			for _, key := range []string{"thumbnail", "content"} {
				for _, ext := range entry.Extensions["media"][key] {
					image := ext.Attrs["url"]
					if image == "" || remote.BadImage(image) {
						continue
					}
					if key == "content" {
						if t := strings.ToLower(ext.Attrs["type"]); t != "" && !strings.HasPrefix(t, "image/") {
							continue
						}
					}
					a.Image = image
					break
				}
				if a.Image != "" {
					break
				}
			}
		}
		if a.Image == "" {
			doc, e := goquery.NewDocumentFromReader(strings.NewReader(entry.Description + entry.Content))
			if e == nil {
				doc.Find("img").EachWithBreak(func(_ int, s *goquery.Selection) bool {
					srcAttr, _ := s.Attr("src")
					if srcAttr == "" {
						srcAttr, _ = s.Attr("data-src")
					}
					if srcAttr != "" && !remote.BadImage(srcAttr) {
						a.Image = srcAttr
						return false
					}
					return true
				})
			}
		}
		if src.Kind == "youtube" {
			video := videoID.FindStringSubmatch(link)
			id := link
			if len(video) > 1 {
				id = video[1]
				a.Image = "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg"
			}
			a.ID = ID("yt:" + id)
			a.Video = link
		}
		if seenIDs[a.ID] {
			continue
		}
		seenIDs[a.ID] = true
		items = append(items, a)
	}
	return items, nil
}

var videoID = regexp.MustCompile(`(?:v=|/shorts/)([\w-]{11})`)
var channelID = regexp.MustCompile(`(?:"channelId":"|itemprop="identifier" content="|youtube\.com/channel/)(UC[\w-]{20,})`)

func (c *Crawler) youtube(ctx context.Context, src Source) ([]domain.Article, error) {
	c.mu.Lock()
	id := c.channels[src.ID]
	c.mu.Unlock()
	if id == "" {
		raw, _, err := c.Client.Get(ctx, strings.TrimSuffix(src.URL, "/shorts"), 4<<20)
		if err != nil {
			return nil, err
		}
		match := channelID.FindSubmatch(raw)
		if len(match) < 2 {
			return nil, fmt.Errorf("không tìm được YouTube channel ID")
		}
		id = string(match[1])
		c.mu.Lock()
		c.channels[src.ID] = id
		c.mu.Unlock()
	}
	return c.rss(ctx, src, "https://www.youtube.com/feeds/videos.xml?channel_id="+url.QueryEscape(id))
}

// normalizeX rewrites known mirror hosts to x.com. A plain regexp would
// also match lookalike hosts (nitter.net.evil.com, twitter.com.evil.com);
// RE2 has no lookahead, so check the host boundary manually.
func normalizeX(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	host := strings.ToLower(u.Hostname())
	// Hostname() is the full registrable host + subdomains: require the
	// mirror to be exactly nitter.<tld> with no further labels, so
	// nitter.net.evil.com does not pass as a nitter mirror.
	labels := strings.Split(host, ".")
	isNitter := len(labels) == 2 && labels[0] == "nitter"
	if host == "xcancel.com" || host == "twitter.com" || isNitter {
		u.Scheme = "https"
		u.Host = "x.com"
		return u.String()
	}
	return s
}
func (c *Crawler) x(ctx context.Context, src Source) ([]domain.Article, error) {
	urls := []string{}
	if src.URL != "" && !strings.Contains(src.URL, "x.com/") {
		urls = append(urls, src.URL)
	}
	for _, base := range []string{"https://xcancel.com", "https://nitter.net", "https://nitter.poast.org", "https://nitter.privacydev.net"} {
		urls = append(urls, base+"/"+src.Handle+"/rss")
	}
	urls = append(urls, "https://news.google.com/rss/search?q="+url.QueryEscape("site:x.com/"+src.Handle)+"&hl=en-US&gl=US&ceid=US:en")
	var last error
	for _, u := range urls {
		attempt, cancel := context.WithTimeout(ctx, 4*time.Second)
		items, err := c.rss(attempt, src, u)
		cancel()
		if err == nil && len(items) > 0 {
			return items, nil
		}
		last = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if last == nil {
		last = fmt.Errorf("nguồn X chưa có tin")
	}
	return nil, last
}
func (c *Crawler) web(ctx context.Context, src Source) ([]domain.Article, error) {
	raw, _, err := c.Client.Get(ctx, src.URL, 8<<20)
	if err == nil {
		items, e := ParseWeb(raw, src)
		if e == nil && len(items) > 0 {
			return items, nil
		}
		err = e
	}
	if src.Kind == "web_official" {
		return c.rss(ctx, src, "https://news.google.com/rss/search?q=site:umamusume.com/news&hl=en-US&gl=US&ceid=US:en")
	}
	if err == nil {
		err = fmt.Errorf("trang web chưa có tin phù hợp")
	}
	return nil, err
}
func ParseWeb(raw []byte, src Source) ([]domain.Article, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(raw)))
	if err != nil {
		return nil, err
	}
	out := []domain.Article{}
	seen := map[string]bool{}
	// One timestamp for the whole page: per-item time.Now() makes items from
	// the same fetch sort by sub-millisecond call order instead of page order.
	fetchedAt := time.Now().UTC()
	if src.Kind == "web_official" {
		doc.Find("a[href]").EachWithBreak(func(_ int, s *goquery.Selection) bool {
			href, _ := s.Attr("href")
			if !strings.Contains(href, "/news/") || strings.HasSuffix(strings.TrimRight(href, "/"), "/news") {
				return true
			}
			link := resolve(src.URL, href)
			if link == "" {
				return true // javascript:, mailto:, malformed hrefs
			}
			title := Clean(s.Text())
			if len([]rune(title)) < 12 || seen[link] {
				return true
			}
			seen[link] = true
			a := article(src, title, "", link, fetchedAt)
			img := s.Find("img").First()
			image, _ := img.Attr("src")
			if strings.TrimSpace(image) == "" {
				image, _ = img.Attr("data-src")
			}
			if resolved := resolve(src.URL, image); resolved != "" && !remote.BadImage(resolved) {
				a.Image = resolved
			}
			out = append(out, a)
			return len(out) < 8
		})
	} else {
		main := doc.Find(".archive-style-wrapper").First()
		if main.Length() == 0 {
			main = doc.Selection
		}
		main.Find("h2,h3").EachWithBreak(func(_ int, s *goquery.Selection) bool {
			title := Clean(s.Text())
			if len([]rune(title)) < 12 {
				return true
			}
			for _, bad := range []string{"table of contents", "related", "comment", "guide", "popular"} {
				if strings.Contains(strings.ToLower(title), bad) {
					return true
				}
			}
			var body []string
			image := ""
			next := s.Next()
			for i := 0; i < 6 && next.Length() > 0 && !next.Is("h2,h3"); i++ {
				if image == "" {
					im := next.Find("img").First()
					image, _ = im.Attr("data-src")
					if image == "" {
						image, _ = im.Attr("src")
					}
				}
				if text := Clean(next.Text()); len([]rune(text)) > 25 {
					body = append(body, text)
				}
				next = next.Next()
			}
			if len(body) == 0 && image == "" {
				return true
			}
			link := src.URL
			if anchor, ok := s.Attr("id"); ok && anchor != "" {
				link += "#" + anchor
			}
			a := article(src, title, strings.Join(body, " "), link, fetchedAt)
			if image != "" {
				if resolved := resolve(src.URL, image); resolved != "" && !remote.BadImage(resolved) {
					a.Image = resolved
				}
			}
			if seen[a.ID] {
				return true
			}
			seen[a.ID] = true
			out = append(out, a)
			return len(out) < 6
		})
	}
	return out, nil
}

var tweetID = regexp.MustCompile(`/status/(\d+)`)

func (c *Crawler) Enrich(ctx context.Context, a domain.Article) domain.Article {
	if a.Type == "x" {
		if match := tweetID.FindStringSubmatch(a.URL); len(match) > 1 {
			if raw, _, err := c.Client.Get(ctx, "https://api.fxtwitter.com/status/"+match[1], 4<<20); err == nil {
				var v struct {
					Tweet struct {
						Text  string `json:"text"`
						Media struct {
							Photos []struct {
								URL string `json:"url"`
							} `json:"photos"`
							Videos []struct {
								URL       string `json:"url"`
								Thumbnail string `json:"thumbnail_url"`
							} `json:"videos"`
						} `json:"media"`
					} `json:"tweet"`
				}
				if decode(raw, &v) == nil && v.Tweet.Text != "" {
					a.Body = Clean(v.Tweet.Text)
					a.Title = domain.Clip(strings.Split(a.Body, "\n")[0], 180)
					if len(v.Tweet.Media.Photos) > 0 {
						a.Image = v.Tweet.Media.Photos[0].URL
					} else if len(v.Tweet.Media.Videos) > 0 {
						a.Image = v.Tweet.Media.Videos[0].Thumbnail
						a.Video = v.Tweet.Media.Videos[0].URL
					}
					return a
				}
			}
		}
	}
	// Lengths are rune counts: byte length would treat 76 Vietnamese
	// characters as a "long" body and never enrich it.
	if a.Type == "youtube" || a.Type == "web_game8" || (a.Image != "" && len([]rune(a.Body)) > 150) || a.URL == "" {
		return a
	}
	raw, _, err := c.Client.Get(ctx, a.URL, 4<<20)
	if err != nil {
		return a
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(raw)))
	if err != nil {
		return a
	}
	if a.Image == "" {
		// EachWithBreak's callback returns whether to CONTINUE, not stop:
		// stop only once a usable image is found (BadImage("") is true, so
		// an empty content must keep scanning). Assigning an empty/bad
		// candidate and breaking would lose the real og:image.
		doc.Find(`meta[property="og:image"],meta[name="twitter:image"],meta[property="twitter:image"]`).EachWithBreak(func(_ int, s *goquery.Selection) bool {
			content, _ := s.Attr("content")
			resolved := resolve(a.URL, content)
			if resolved != "" && !remote.BadImage(resolved) {
				a.Image = resolved
				return false
			}
			return true
		})
	}
	if len([]rune(a.Body)) < 150 {
		var paragraphs []string
		doc.Find("p").EachWithBreak(func(_ int, s *goquery.Selection) bool {
			if text := Clean(s.Text()); len([]rune(text)) > 45 {
				paragraphs = append(paragraphs, text)
			}
			return len(paragraphs) < 3
		})
		if joined := strings.Join(paragraphs, " "); len([]rune(joined)) > len([]rune(a.Body)) {
			a.Body = domain.Clip(joined, 850)
		}
	}
	return a
}
