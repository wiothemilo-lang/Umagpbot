package news

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
	"golang.org/x/text/unicode/norm"
)

func TestNormalizeAndDuplicate(t *testing.T) {
	if got := Normalize("Uma NEWS! #イベント @someone https://example.com/a 日本語 Việt 🏇"); got != "uma news 日本語 việt" {
		t.Fatal(got)
	}
	d := NewDeduper([]string{"New Umamusume campaign with free carats and login bonus"})
	if !d.Duplicate("New Umamusume campaign with free carats and login bonus!") {
		t.Fatal("missed duplicate")
	}
	if d.Duplicate("abc") {
		t.Fatal("short text")
	}
	if d.Duplicate("Completely unrelated technical benchmark of an SQLite database") {
		t.Fatal("false positive")
	}
	if ratio := remote.Ratio("abcd", "abxd"); ratio != .75 {
		t.Fatal(ratio)
	}
}
func TestRSSAndStableIDs(t *testing.T) {
	raw := []byte(`<?xml version="1.0"?><rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/"><channel><title>Test</title><item><title>Umamusume new campaign starts today</title><link>https://example.com/news/1</link><description><![CDATA[<p>Free login bonus for players.</p>]]></description><pubDate>Tue, 29 Dec 2026 09:00:00 GMT</pubDate><media:thumbnail url="https://example.com/banner.png"/></item></channel></rss>`)
	src := Source{ID: "test", Name: "Test", Kind: "facebook", Lang: "en"}
	items, err := ParseFeed(raw, src)
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	a := items[0]
	if a.ID != ID("fb:"+Normalize(a.Title)) || a.Body != "Free login bonus for players." || a.Image != "https://example.com/banner.png" || a.Published.IsZero() {
		t.Fatal(a)
	}
}
func TestWebParsers(t *testing.T) {
	items, err := ParseWeb([]byte(`<html><body><a href="/news/"><span>News</span></a><a href="/news/campaign"><span>Umamusume anniversary campaign</span><img src="/banner.png"></a></body></html>`), Source{Kind: "web_official", URL: "https://example.com/news/", Name: "Official"})
	if err != nil || len(items) != 1 || items[0].URL != "https://example.com/news/campaign" || items[0].Image != "https://example.com/banner.png" {
		t.Fatal(items, err)
	}
	items, err = ParseWeb([]byte(`<div class="archive-style-wrapper"><h2 id="event">New Umamusume campaign information</h2><p>There is a new campaign for all the Umamusume players.</p><div><img src="/banner.png"></div><h2>Related Guides</h2></div>`), Source{Kind: "web_game8", URL: "https://example.com/page", Name: "Game8"})
	if err != nil || len(items) != 1 || items[0].ID != ID("game8:"+Normalize(items[0].Title)) {
		t.Fatal(items, err)
	}
}
func TestNormalizeCanonicalEquivalence(t *testing.T) {
	// Composed and decomposed spellings of the same Vietnamese text must
	// share one normalized key (and therefore one ID).
	composed := "Tiếng Việt chiến thắng"
	decomposed := norm.NFD.String(composed)
	if Normalize(composed) != Normalize(decomposed) {
		t.Fatalf("composed=%q decomposed=%q", Normalize(composed), Normalize(decomposed))
	}
	if ID(Normalize(composed)) != ID(Normalize(decomposed)) {
		t.Fatal("unstable ID across Unicode forms")
	}
	// Compatibility forms fold: fullwidth/halfwidth and ligatures.
	if Normalize("ＦＵＬＬ") != Normalize("FULL") {
		t.Fatal("fullwidth did not fold")
	}
	if Normalize("ｳﾏ娘") != Normalize("ウマ娘") {
		t.Fatal("halfwidth kana did not fold")
	}
	if Normalize("ﬁle") != Normalize("file") {
		t.Fatal("ligature did not fold")
	}
	// Combining acute must not split e + U+0301 into "e " once recomposed.
	if got := Normalize("cafe\u0301 campaign today"); got != Normalize("café campaign today") {
		t.Fatalf("decomposed e-acute: %q", got)
	}
	// Punctuation still separates words; digits/underscore kept.
	if got := Normalize("Umamusume_Prétty-Derby!【速報】"); !strings.Contains(got, "umamusume_prétty derby") {
		t.Fatalf("unexpected normalize: %q", got)
	}
}

func TestDeduperShortFragmentIsNotDuplicate(t *testing.T) {
	d := NewDeduper([]string{"Umamusume new campaign login bonus free carats for everyone today"})
	// A short, distinct follow-up sharing a few words is NOT a repost:
	// min-side overlap would otherwise be 100% (2/2, 3/3).
	if d.Duplicate("campaign login bonus") {
		t.Fatal("short fragment matched long entry via min-overlap")
	}
	if d.Duplicate("free carats today") {
		t.Fatal("short fragment matched long entry via min-overlap")
	}
	// A true near-copy at comparable length still is.
	if !d.Duplicate("Umamusume new campaign login bonus free carats for everyone today!") {
		t.Fatal("missed true duplicate")
	}
	// Decomposed-accent duplicate of a composed entry is detected.
	d2 := NewDeduper([]string{"Tiếng Việt chiến thắng giải vô địch mùa này hôm nay"})
	if !d2.Duplicate(norm.NFD.String("Tiếng Việt chiến thắng giải vô địch mùa này hôm nay!")) {
		t.Fatal("missed decomposed-accent duplicate")
	}
}

func TestCleanDeepNestingAndHiddenBlocks(t *testing.T) {
	deep := strings.Repeat("<div>", 5000) + "deep text here" + strings.Repeat("</div>", 5000)
	if got := Clean(deep); got != "deep text here" {
		t.Fatalf("deep nesting: %q", got)
	}
	if got := Clean("<script>alert(1)</script>Visible text"); got != "Visible text" {
		t.Fatalf("script leaked: %q", got)
	}
	if got := Clean("<noscript>hidden fallback</noscript>Visible text"); got != "Visible text" {
		t.Fatalf("noscript leaked: %q", got)
	}
	if got := Clean("<template>template text</template>Visible text"); got != "Visible text" {
		t.Fatalf("template leaked: %q", got)
	}
}

func TestParseFeedDates(t *testing.T) {
	const tmpl = `<rss version="2.0"><channel><item><title>Umamusume new campaign starts today</title><link>https://example.com/news/1</link><pubDate>%s</pubDate></item></channel></rss>`
	cases := []struct {
		raw  string
		want string // RFC3339 in UTC; "" means zero is WRONG (must parse)
	}{
		// gofeed's named-zone handling stores the wall clock as UTC; JST
		// 09:00 is 00:00Z, PST 09:00 is 17:00Z.
		{"Tue, 29 Dec 2026 09:00:00 JST", "2026-12-29T00:00:00Z"},
		{"Tue, 29 Dec 2026 09:00:00 PST", "2026-12-29T17:00:00Z"},
		{"Tue, 29 Dec 2026 09:00:00 (JST)", "2026-12-29T00:00:00Z"},
		{"Tue, 29 Dec 2026 09:00:00 (PST)", "2026-12-29T17:00:00Z"},
		{"29 Dec 2026 09:00:00 +0900 (JST)", "2026-12-29T00:00:00Z"},
		// A numeric offset already pins the instant; a parenthesized or
		// trailing zone name must not shift it again.
		{"29 Dec 2026 09:00:00 +0000 (JST)", "2026-12-29T09:00:00Z"},
		{"Tue, 29 Dec 2026 09:00:00 +0000 JST", "2026-12-29T09:00:00Z"},
		{"Dec 29, 2026 9:00 AM", "2026-12-29T09:00:00Z"},
		{"2026/12/29 09:00:00", "2026-12-29T09:00:00Z"},
		{"2026/12/29", "2026-12-29T00:00:00Z"},
		// Already-parsed formats must not regress.
		{"Tue, 29 Dec 2026 09:00:00 GMT", "2026-12-29T09:00:00Z"},
		{"2026-12-29T09:00:00+09:00", "2026-12-29T00:00:00Z"},
	}
	for _, tc := range cases {
		items, err := ParseFeed([]byte(strings.Replace(tmpl, "%s", tc.raw, 1)), Source{Kind: "rss"})
		if err != nil || len(items) != 1 {
			t.Fatalf("%q: items=%v err=%v", tc.raw, items, err)
		}
		if items[0].Published.IsZero() {
			t.Fatalf("%q: zero published", tc.raw)
		}
		if got := items[0].Published.UTC().Format(time.RFC3339); got != tc.want {
			t.Errorf("%q: got %s want %s", tc.raw, got, tc.want)
		}
	}
	// Unparseable date stays zero rather than inventing a time.
	items, _ := ParseFeed([]byte(strings.Replace(tmpl, "%s", "not a date", 1)), Source{Kind: "rss"})
	if len(items) != 1 || !items[0].Published.IsZero() {
		t.Fatalf("junk date should stay zero: %+v", items)
	}
}

func TestParseFeedMediaAndDuplicates(t *testing.T) {
	raw := []byte(`<?xml version="1.0"?><rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/"><channel>
<item><title>Umamusume media campaign announcement today</title><link>https://example.com/news/1</link><description>Body text here.</description><media:thumbnail url="https://example.com/thumb.png"/><media:content url="https://example.com/video.mp4" type="video/mp4"/></item>
<item><title>Umamusume media campaign announcement today</title><link>https://example.com/news/1</link><description>Body text here.</description></item>
<item><title>Another distinct Umamusume announcement here</title><link>https://example.com/news/2</link><description><![CDATA[<img src="https://googleusercontent.com/g-img/pixel.png"><p>body text here now</p>]]></description></item>
</channel></rss>`)
	items, err := ParseFeed(raw, Source{Kind: "rss", Name: "T"})
	if err != nil || len(items) != 2 {
		t.Fatalf("items=%v err=%v (duplicate ID must be dropped)", items, err)
	}
	// Thumbnail wins; the video URL must not become the embed image.
	if items[0].Image != "https://example.com/thumb.png" {
		t.Fatalf("media image=%q", items[0].Image)
	}
	// Bad (tracker) images from description HTML are rejected.
	if items[1].Image != "" {
		t.Fatalf("tracker image accepted: %q", items[1].Image)
	}
	// media:content with an image type is used when no thumbnail exists.
	raw2 := []byte(`<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/"><channel><item><title>Umamusume content image announcement today</title><link>https://example.com/news/3</link><description>Body.</description><media:content url="https://example.com/pic.png" type="image/png"/></item></channel></rss>`)
	items2, _ := ParseFeed(raw2, Source{Kind: "rss"})
	if len(items2) != 1 || items2[0].Image != "https://example.com/pic.png" {
		t.Fatalf("image content: %+v", items2)
	}
	// Atom/JSON Feed long text lives in Content.
	raw3 := []byte(`<feed xmlns="http://www.w3.org/2005/Atom"><entry><title>Umamusume atom campaign announcement today</title><id>urn:1</id><link href="https://example.com/a"/><published>2026-12-29</published><summary>Short summary here</summary><content type="html">&lt;img src="https://example.com/c.png"&gt;Long content body here for players today.</content></entry></feed>`)
	items3, _ := ParseFeed(raw3, Source{Kind: "rss"})
	if len(items3) != 1 || !strings.Contains(items3[0].Body, "Long content body") {
		t.Fatalf("atom content body: %+v", items3)
	}
	if len(items3) == 1 && items3[0].Image != "https://example.com/c.png" {
		t.Fatalf("atom content image: %q", items3[0].Image)
	}
}

func TestNormalizeXHostBoundary(t *testing.T) {
	cases := map[string]string{
		"https://nitter.net/user/status/1":           "https://x.com/user/status/1",
		"https://twitter.com/user/status/1":          "https://x.com/user/status/1",
		"https://xcancel.com/user/status/1":          "https://x.com/user/status/1",
		"https://nitter.net.evil.com/user/status/1":  "https://nitter.net.evil.com/user/status/1",
		"https://twitter.com.evil.com/user/status/1": "https://twitter.com.evil.com/user/status/1",
		"https://example.com/user/status/1":          "https://example.com/user/status/1",
	}
	for in, want := range cases {
		if got := normalizeX(in); got != want {
			t.Errorf("normalizeX(%q)=%q want %q", in, got, want)
		}
	}
}

func TestParseWebGuards(t *testing.T) {
	// Official: empty img src must not resolve to the page URL; javascript:
	// links are dropped; lazy data-src images are kept; one shared timestamp.
	items, err := ParseWeb([]byte(`<a href="/news/a"><span>Umamusume first campaign announcement</span><img src=""></a><a href="javascript:void(0)"><span>Umamusume javascript link announcement</span></a><a href="/news/b"><span>Umamusume second campaign announcement</span><img data-src="/lazy-b.png"></a>`), Source{Kind: "web_official", URL: "https://example.com/news/", Name: "Official"})
	if err != nil || len(items) != 2 {
		t.Fatalf("items=%v err=%v", items, err)
	}
	if items[0].Image != "" {
		t.Fatalf("empty src resolved to %q", items[0].Image)
	}
	if items[1].Image != "https://example.com/lazy-b.png" {
		t.Fatalf("lazy image=%q", items[1].Image)
	}
	if !items[0].Published.Equal(items[1].Published) {
		t.Fatal("page items must share one fetch timestamp")
	}
	// Game8: duplicate headings collapse to one article.
	items2, _ := ParseWeb([]byte(`<div class="archive-style-wrapper"><h2 id="a">Umamusume same campaign announcement</h2><p>Same body paragraph longer than twenty five characters here.</p><h2 id="a">Umamusume same campaign announcement</h2><p>Same body paragraph longer than twenty five characters here.</p></div>`), Source{Kind: "web_game8", URL: "https://example.com/page", Name: "Game8"})
	if len(items2) != 1 {
		t.Fatalf("duplicate headings kept: %d", len(items2))
	}
}

type rtTransport func(*http.Request) (*http.Response, error)

func (f rtTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func htmlResponse(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestEnrichPreservesBodyAndOgImage(t *testing.T) {
	// No long paragraphs on the page: existing body must survive.
	c := &Crawler{Client: &remote.Client{HTTP: &http.Client{Transport: rtTransport(func(r *http.Request) (*http.Response, error) {
		return htmlResponse(`<html><head><meta property="og:image" content=""></head><body><p>short</p></body></html>`), nil
	})}}}
	a := domain.Article{Type: "web_official", URL: "https://example.com/news/1", Title: "Some title here", Body: "existing body from the feed"}
	out := c.Enrich(context.Background(), a)
	if out.Body != "existing body from the feed" {
		t.Fatalf("body wiped: %q", out.Body)
	}
	if out.Image != "" && out.Image == out.URL {
		t.Fatalf("empty og:image resolved to page URL: %q", out.Image)
	}
	// Bad first candidate must not stop the scan: real og:image is found.
	c2 := &Crawler{Client: &remote.Client{HTTP: &http.Client{Transport: rtTransport(func(r *http.Request) (*http.Response, error) {
		return htmlResponse(`<html><head><meta property="og:image" content="https://googleusercontent.com/x.png"><meta name="twitter:image" content="https://example.com/real.png"></head><body><p>A sufficiently long paragraph about the campaign for players.</p></body></html>`), nil
	})}}}
	out2 := c2.Enrich(context.Background(), domain.Article{Type: "web_official", URL: "https://example.com/news/1", Title: "T"})
	if out2.Image != "https://example.com/real.png" {
		t.Fatalf("og image=%q", out2.Image)
	}
	if !strings.Contains(out2.Body, "campaign") {
		t.Fatalf("paragraph not enriched: %q", out2.Body)
	}
	// X article without a status URL: no page fetch is attempted.
	var fetched bool
	c3 := &Crawler{Client: &remote.Client{HTTP: &http.Client{Transport: rtTransport(func(r *http.Request) (*http.Response, error) {
		fetched = true
		return htmlResponse(`<html><body><p>should not be fetched at all here ok</p></body></html>`), nil
	})}}}
	out3 := c3.Enrich(context.Background(), domain.Article{Type: "x", URL: "", Title: "T", Body: "tweet body here"})
	if fetched || out3.Body != "tweet body here" {
		t.Fatalf("empty-URL X article fetched=%v body=%q", fetched, out3.Body)
	}
}

func TestFetchAgeAndZeroDate(t *testing.T) {
	now := time.Now().UTC()
	recent := now.Add(-time.Hour).Format("Mon, 02 Jan 2006 15:04:05 GMT")
	old := now.Add(-100 * time.Hour).Format("Mon, 02 Jan 2006 15:04:05 GMT")
	feed := func(date string) string {
		return `<rss version="2.0"><channel><item><title>Umamusume fresh campaign announcement rises</title><link>https://example.com/news/1</link><description>Free login bonus for players everywhere today.</description><pubDate>` + date + `</pubDate></item></channel></rss>`
	}
	zero := `<rss version="2.0"><channel><item><title>Umamusume dateless campaign announcement rises</title><link>https://example.com/news/9</link><description>Body text here for players.</description></item></channel></rss>`
	mk := func(payload string) *Crawler {
		return &Crawler{
			Client:   &remote.Client{HTTP: &http.Client{Transport: rtTransport(func(r *http.Request) (*http.Response, error) { return htmlResponse(payload), nil })}},
			Sources:  []Source{{ID: "s1", Name: "S", Kind: "rss", URL: "https://example.com/feed"}},
			cache:    map[string]cached{},
			channels: map[string]string{},
		}
	}
	if items, _ := mk(feed(recent)).Fetch(context.Background(), nil, false, false); len(items) != 1 {
		t.Fatalf("recent filtered: %d", len(items))
	}
	if items, _ := mk(feed(old)).Fetch(context.Background(), nil, false, false); len(items) != 0 {
		t.Fatalf("old must be filtered without ignoreAge: %d", len(items))
	}
	if items, _ := mk(feed(old)).Fetch(context.Background(), nil, false, true); len(items) != 1 {
		t.Fatalf("old with ignoreAge: %d", len(items))
	}
	if items, _ := mk(zero).Fetch(context.Background(), nil, false, false); len(items) != 0 {
		t.Fatalf("zero-date must be filtered without ignoreAge: %d", len(items))
	}
	if items, _ := mk(zero).Fetch(context.Background(), nil, false, true); len(items) != 1 {
		t.Fatalf("zero-date with ignoreAge: %d", len(items))
	}
}

func TestCategory(t *testing.T) {
	label, _ := Category("Emergency maintenance", "", "web_official")
	if label != "🚨 Bảo trì / Lưu ý" {
		t.Fatal(label)
	}
	label, _ = Category("Training guide", "", "youtube")
	if label != "🎬 Video / Shorts" {
		t.Fatal(label)
	}
	// Substrings inside other words must not fire: "debug" contains "bug",
	// "occupy" contains "cup", "bugfix" contains "bug".
	if label, _ = Category("Debug build for occupy race condition", "", ""); label == "🚨 Bảo trì / Lưu ý" {
		t.Fatal("debug/occupy substring false positive:", label)
	}
	if label, _ = Category("Bugfix deployed for login", "", ""); label == "🚨 Bảo trì / Lưu ý" {
		t.Fatal("bugfix substring false positive:", label)
	}
	// ...while the standalone words still fire.
	if label, _ = Category("Known bug in scout", "", ""); label != "🚨 Bảo trì / Lưu ý" {
		t.Fatal("standalone bug missed:", label)
	}
	if label, _ = Category("World Cup qualifier announcement", "", ""); label != "🎉 Sự kiện" {
		t.Fatal("whole-word cup missed:", label)
	}
	// Decomposed-accent maintenance title still categorizes.
	if label, _ = Category(norm.NFD.String("Bảo trì khẩn cấp maintenance"), "", ""); label != "🚨 Bảo trì / Lưu ý" {
		t.Fatal("decomposed maintenance title:", label)
	}
	// English plurals still match their singular keyword.
	if label, _ = Category("Upcoming events and campaigns for all players", "", ""); label != "🎉 Sự kiện" {
		t.Fatal("plural keywords missed:", label)
	}
}
