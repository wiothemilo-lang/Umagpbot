package news

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"

	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
	"golang.org/x/net/html"
	"golang.org/x/text/unicode/norm"
)

var urlText = regexp.MustCompile(`https?://\S+`)
var tags = regexp.MustCompile(`[#@][\p{L}\p{N}_]+`)

func ID(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func Normalize(s string) string {
	// NFKC folds compatibility forms and recomposes accents before case
	// folding, so canonically equivalent text (composed vs decomposed
	// Vietnamese, halfwidth vs fullwidth kana) yields one stable key.
	s = norm.NFKC.String(s)
	s = strings.ToLower(s)
	s = urlText.ReplaceAllString(s, "")
	s = tags.ReplaceAllString(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || unicode.Is(unicode.Mn, r) || unicode.IsSpace(r) {
			return r
		}
		return ' '
	}, s)
	return strings.Join(strings.Fields(norm.NFKC.String(s)), " ")
}
func Clean(s string) string {
	n, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return s
	}
	var parts []string
	// Iterative walk: deeply nested markup (thousands of divs) must not
	// overflow the stack via recursion.
	type frame struct {
		node *html.Node
		next *html.Node
	}
	stack := []frame{{node: n, next: n.FirstChild}}
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		cur := top.node
		if cur.Type == html.ElementNode && (cur.Data == "script" || cur.Data == "style" || cur.Data == "noscript" || cur.Data == "template") {
			stack = stack[:len(stack)-1]
			continue
		}
		if cur.Type == html.TextNode {
			parts = append(parts, cur.Data)
		}
		if top.next != nil {
			child := top.next
			top.next = child.NextSibling
			stack = append(stack, frame{node: child, next: child.FirstChild})
			continue
		}
		stack = stack[:len(stack)-1]
	}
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
		if p.text == old.text {
			return true
		}
		// Similarity is only meaningful at comparable lengths: a short
		// fragment fully contained in a long entry (or vice versa) is a
		// different announcement, not a repost. Without this gate the
		// short side's words are all "matched" and every brief follow-up
		// to recent news is silently dropped as a duplicate. Identical
		// text (handled above) is exempt: a short repost is a repost.
		// Ratio: .58 itself needs comparable lengths (a 40-char fragment
		// of an 81-char entry scores .66), so require the shorter side
		// to be at least half the longer; true reposts are near-equal.
		shorter, longer := len([]rune(p.text)), len([]rune(old.text))
		if shorter > longer {
			shorter, longer = longer, shorter
		}
		if float64(shorter)/float64(longer) < .5 {
			continue
		}
		if remote.Ratio(p.text, old.text) >= .58 {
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
	// Normalize the same way as IDs/dedup so decomposed-accent titles match
	// the ASCII patterns, and match whole words/phrases so "debug" does not
	// fire "bug" or "occupy" fire "cup".
	hay := " " + Normalize(title+" "+body) + " "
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
			nw := Normalize(w)
			// Match whole words while still accepting English plurals
			// ("events", "campaigns", "bugs"); substring matching would
			// also fire on "debug" or "occupy".
			if strings.Contains(hay, " "+nw+" ") || strings.Contains(hay, " "+nw+"s ") || strings.Contains(hay, " "+nw+"es ") {
				return c.label, c.color
			}
		}
	}
	if kind == "youtube" {
		return "🎬 Video / Shorts", 0xFF0033
	}
	return "📰 Tin mới", 0xD71920
}
