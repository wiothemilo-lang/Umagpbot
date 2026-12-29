package news

import (
	"testing"

	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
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
func TestCategory(t *testing.T) {
	label, _ := Category("Emergency maintenance", "", "web_official")
	if label != "🚨 Bảo trì / Lưu ý" {
		t.Fatal(label)
	}
	label, _ = Category("Training guide", "", "youtube")
	if label != "🎬 Video / Shorts" {
		t.Fatal(label)
	}
}
