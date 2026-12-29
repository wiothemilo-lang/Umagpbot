package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pmezard/go-difflib/difflib"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"golang.org/x/sync/singleflight"
)

type Character struct {
	Name, JP, ID, Image string
	Raw                 map[string]any
}
type Uma struct {
	Client     *Client
	mu         sync.RWMutex
	chars      []Character
	pool       []string
	at         time.Time
	lastError  string
	group      singleflight.Group
	thumbs     map[string][]byte
	thumbBytes int
}

func NewUma(c *Client) *Uma {
	return &Uma{Client: c, pool: slices.Clone(domain.Pool3), thumbs: map[string][]byte{}}
}
func Pick(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" {
				return s
			}
		}
	}
	return ""
}
func AsList(v any) []map[string]any {
	if m, ok := v.(map[string]any); ok {
		for _, k := range []string{"data", "items", "results", "characters", "events", "gacha", "news", "supports"} {
			if a, ok := m[k].([]any); ok {
				v = a
				break
			}
		}
		if _, ok := v.(map[string]any); ok {
			return []map[string]any{m}
		}
	}
	var out []map[string]any
	if a, ok := v.([]any); ok {
		for _, v := range a {
			if m, ok := v.(map[string]any); ok {
				out = append(out, m)
			}
		}
	}
	return out
}
func (u *Uma) Get(ctx context.Context, path string) ([]map[string]any, error) {
	raw, _, err := u.Client.Get(ctx, "https://umapyoi.net/api/v1/"+strings.TrimLeft(path, "/"), 8<<20)
	if err != nil {
		return nil, err
	}
	var data any
	if err = json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	return AsList(data), nil
}

var nonName = regexp.MustCompile(`[^a-z0-9]+`)

func NameKey(s string) string { return nonName.ReplaceAllString(strings.ToLower(s), "") }
func ImageURL(v any) string   { return imageURL(v, 0, false) }
func imageURL(v any, depth int, strict bool) string {
	if depth > 8 {
		return ""
	}
	switch x := v.(type) {
	case string:
		if strings.HasPrefix(x, "/") {
			x = "https://umapyoi.net" + x
		}
		low := strings.ToLower(x)
		if !strings.HasPrefix(low, "http") || BadImage(x) {
			return ""
		}
		if strict && !strings.Contains(low, "image") && !strings.Contains(low, "img") && !strings.Contains(low, "portrait") && !strings.Contains(low, "media") && !strings.Contains(low, "gametora") && !strings.Contains(low, ".png") && !strings.Contains(low, ".jpg") && !strings.Contains(low, ".webp") {
			return ""
		}
		return x
	case []any:
		for _, v := range x {
			if s := imageURL(v, depth+1, strict); s != "" {
				return s
			}
		}
	case map[string]any:
		for _, key := range []string{"thumb_img", "image", "image_url", "card_img", "portrait", "banner", "icon", "img", "src"} {
			if s := imageURL(x[key], depth+1, false); s != "" {
				return s
			}
		}
		if s := imageURL(x["url"], depth+1, true); s != "" {
			return s
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if s := imageURL(x[k], depth+1, true); s != "" {
				return s
			}
		}
	}
	return ""
}
func BadImage(s string) bool {
	if s == "" {
		return true
	}
	for _, bad := range []string{"googleusercontent.com", "gstatic.com", "news.google.com", "favicon", "gravatar", "pixel", "emoji", "blank.gif", "profile_images"} {
		if strings.Contains(strings.ToLower(s), bad) {
			return true
		}
	}
	return false
}
func npc(m map[string]any) bool {
	cat := strings.ToLower(Pick(m, "category_label_en", "category_en"))
	jp := Pick(m, "category_label", "category")
	if cat == "umamusume" || jp == "ウマ娘" {
		return false
	}
	for _, s := range []string{"tracen", "staff", "other", "npc", "trainer", "director", "relation"} {
		if strings.Contains(cat, s) {
			return true
		}
	}
	for _, s := range []string{"関係者", "その他", "トレーナー", "学園"} {
		if strings.Contains(jp, s) {
			return true
		}
	}
	if n, e := strconv.Atoi(Pick(m, "game_id")); e == nil && n >= 9000 {
		return true
	}
	name := strings.ToLower(Pick(m, "name_en", "name"))
	for _, s := range []string{"tazuna", "hayakawa", "akikawa", "yayoi", "kiryuin", "kashimoto", "light hello", "mei satake", "ryoka tsurugi", "etsuko otonashi", "sasami anshinzawa", "sugar lights", "tucker bryne", "sonoda", "trainer", "director"} {
		if strings.Contains(name, s) {
			return true
		}
	}
	return false
}
func (u *Uma) Sync(ctx context.Context, force bool) error {
	u.mu.RLock()
	fresh := len(u.chars) > 0 && time.Since(u.at) < 6*time.Hour
	u.mu.RUnlock()
	if fresh && !force {
		return nil
	}
	_, err, _ := u.group.Do("characters", func() (any, error) {
		data, err := u.Get(ctx, "character/list")
		if err != nil {
			u.mu.Lock()
			u.lastError = err.Error()
			u.mu.Unlock()
			return nil, err
		}
		var chars []Character
		pool := []string{}
		seen := map[string]bool{}
		fixed := map[string]bool{}
		for _, s := range append(slices.Clone(domain.Pool1), domain.Pool2...) {
			fixed[NameKey(s)] = true
		}
		for _, m := range data {
			if npc(m) {
				continue
			}
			name := Pick(m, "name_en", "name", "name_en_internal")
			if name == "" {
				continue
			}
			c := Character{Name: name, JP: Pick(m, "name_jp", "jp_name"), ID: Pick(m, "id", "chara_id", "game_id"), Image: ImageURL(m), Raw: m}
			chars = append(chars, c)
			key := NameKey(name)
			if c.Image != "" && !fixed[key] && !seen[key] {
				pool = append(pool, name)
				seen[key] = true
			}
		}
		if len(chars) == 0 {
			return nil, errors.New("API trả danh sách nhân vật rỗng")
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		u.chars = chars
		u.at = time.Now()
		u.lastError = ""
		if len(pool) >= 20 {
			slices.Sort(pool)
			u.pool = pool
		} else {
			u.lastError = "Giữ pool dự phòng: API chưa đủ 20 nhân vật 3★ có ảnh"
		}
		return nil, nil
	})
	return err
}
func (u *Uma) Pool() []string { u.mu.RLock(); defer u.mu.RUnlock(); return slices.Clone(u.pool) }
func (u *Uma) All() []string  { return append(append(u.Pool(), domain.Pool2...), domain.Pool1...) }
func (u *Uma) Status() (int, time.Time, string) {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return len(u.chars), u.at, u.lastError
}
func Ratio(a, b string) float64 {
	ar := make([]string, 0, len(a))
	br := make([]string, 0, len(b))
	for _, r := range a {
		ar = append(ar, string(r))
	}
	for _, r := range b {
		br = append(br, string(r))
	}
	return difflib.NewMatcher(ar, br).Ratio()
}
func (u *Uma) Find(ctx context.Context, q string) (Character, error) {
	err := u.Sync(ctx, false)
	u.mu.RLock()
	chars := slices.Clone(u.chars)
	u.mu.RUnlock()
	if len(chars) == 0 {
		return Character{}, err
	}
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return Character{}, domain.ErrNotFound
	}
	var best Character
	score := .549
	for _, c := range chars {
		for _, name := range []string{c.Name, c.JP, Pick(c.Raw, "name_en_internal")} {
			if name == "" {
				continue
			}
			low := strings.ToLower(name)
			s := Ratio(q, low)
			if strings.Contains(low, q) {
				s = max(s, .85)
			}
			if NameKey(q) != "" && NameKey(q) == NameKey(name) {
				s = 1
			}
			if q == low {
				s = 1
			}
			if s > score {
				best = c
				score = s
			}
		}
	}
	if best.Name == "" {
		return best, domain.ErrNotFound
	}
	return best, nil
}
func (u *Uma) Portrait(ctx context.Context, name string) ([]byte, error) {
	u.mu.RLock()
	cached := u.thumbs[name]
	u.mu.RUnlock()
	if cached != nil {
		return cached, nil
	}
	v, err, _ := u.group.Do("portrait:"+name, func() (any, error) {
		c, err := u.Find(ctx, name)
		if err != nil {
			return nil, err
		}
		image := c.Image
		if image == "" && c.ID != "" {
			items, e := u.Get(ctx, "character/images/"+url.PathEscape(c.ID))
			if e == nil {
				for _, m := range items {
					if image = ImageURL(m); image != "" {
						break
					}
				}
			}
		}
		if image == "" {
			return nil, domain.ErrNotFound
		}
		raw, ct, err := u.Client.Get(ctx, image, 4<<20)
		if err != nil {
			return nil, err
		}
		if !IsImage(ct) {
			return nil, errors.New("phản hồi không phải ảnh")
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		if len(u.thumbs) >= 64 || u.thumbBytes+len(raw) > 32<<20 {
			u.thumbs = map[string][]byte{}
			u.thumbBytes = 0
		}
		u.thumbs[name] = raw
		u.thumbBytes += len(raw)
		return raw, nil
	})
	if err != nil {
		return nil, err
	}
	return v.([]byte), nil
}

var birthdayNumbers = regexp.MustCompile(`(?:\d{4}[-/])?(\d{1,2})[-/](\d{1,2})`)
var birthdayJP = regexp.MustCompile(`(\d{1,2})月(\d{1,2})日`)
var birthdayEN = regexp.MustCompile(`(?i)(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\s+(\d{1,2})`)

func Birthday(m map[string]any, month, day int) (bool, bool) {
	bm, e1 := strconv.Atoi(Pick(m, "birth_month"))
	bd, e2 := strconv.Atoi(Pick(m, "birth_day"))
	if e1 == nil && e2 == nil {
		return true, bm == month && bd == day
	}
	raw := Pick(m, "birthday", "birth_date", "dob")
	if raw == "" {
		return false, false
	}
	for _, re := range []*regexp.Regexp{birthdayJP, birthdayNumbers} {
		if v := re.FindStringSubmatch(raw); len(v) > 2 {
			bm, _ = strconv.Atoi(v[1])
			bd, _ = strconv.Atoi(v[2])
			return true, bm == month && bd == day
		}
	}
	if v := birthdayEN.FindStringSubmatch(raw); len(v) > 2 {
		months := []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}
		bm = slices.Index(months, strings.ToLower(v[1])) + 1
		bd, _ = strconv.Atoi(v[2])
		return true, bm == month && bd == day
	}
	return true, false
}
func (u *Uma) Birthdays(ctx context.Context, month, day int) ([]Character, error) {
	err := u.Sync(ctx, false)
	u.mu.RLock()
	defer u.mu.RUnlock()
	if len(u.chars) == 0 {
		return nil, err
	}
	var out []Character
	has := false
	for _, c := range u.chars {
		known, match := Birthday(c.Raw, month, day)
		has = has || known
		if match {
			out = append(out, c)
		}
	}
	if !has {
		return nil, errors.New("API chưa có trường ngày sinh")
	}
	return out, nil
}
