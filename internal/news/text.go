package news

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"

	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
	"golang.org/x/net/html"
)

var urlText = regexp.MustCompile(`https?://\S+`)
var tags = regexp.MustCompile(`[#@][\p{L}\p{N}_]+`)

func ID(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func Normalize(s string) string {
	s = strings.ToLower(s)
	s = urlText.ReplaceAllString(s, "")
	s = tags.ReplaceAllString(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || unicode.IsSpace(r) {
			return r
		}
		return ' '
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
func Clean(s string) string {
	n, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return s
	}
	var parts []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			return
		}
		if n.Type == html.TextNode {
			parts = append(parts, n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(urlText.ReplaceAllString(strings.Join(parts, " "), "")), " ")
}

type prepared struct {
	text  string
	words map[string]bool
}
type Deduper struct{ recent []prepared }

func prepare(s string) prepared {
	p := prepared{Normalize(s), map[string]bool{}}
	for _, w := range strings.Fields(p.text) {
		if len([]rune(w)) > 2 {
			p.words[w] = true
		}
	}
	return p
}
func NewDeduper(recent []string) *Deduper {
	d := &Deduper{}
	for _, s := range recent {
		d.Add(s)
	}
	return d
}
func (d *Deduper) Add(s string) {
	d.recent = append(d.recent, prepare(s))
	if len(d.recent) > 60 {
		d.recent = d.recent[len(d.recent)-60:]
	}
}
func (d *Deduper) Duplicate(s string) bool {
	p := prepare(s)
	if len([]rune(p.text)) < 10 {
		return false
	}
	for _, old := range d.recent {
		if old.text == "" {
			continue
		}
		if p.text == old.text || remote.Ratio(p.text, old.text) >= .58 {
			return true
		}
		if len(p.words) > 0 && len(old.words) > 0 {
			n := 0
			for w := range p.words {
				if old.words[w] {
					n++
				}
			}
			if float64(n)/float64(min(len(p.words), len(old.words))) >= .55 {
				return true
			}
		}
	}
	return false
}
func Category(title, body, kind string) (string, int) {
	hay := strings.ToLower(title + " " + body)
	for _, c := range []struct {
		words []string
		label string
		color int
	}{
		{[]string{"maintenance", "compensation", "bug", "known issue", "emergency", "error"}, "🚨 Bảo trì / Lưu ý", 0xE67E22},
		{[]string{"scout", "banner", "trainee", "support card", "ssr", "gacha", "pick up"}, "🎰 Banner / Scout", 0xD71920},
		{[]string{"story event", "champions meeting", "cup", "campaign", "login bonus", "carats", "anniversary", "event"}, "🎉 Sự kiện", 0xD71920},
	} {
		for _, w := range c.words {
			if strings.Contains(hay, w) {
				return c.label, c.color
			}
		}
	}
	if kind == "youtube" {
		return "🎬 Video / Shorts", 0xFF0033
	}
	return "📰 Tin mới", 0xD71920
}
