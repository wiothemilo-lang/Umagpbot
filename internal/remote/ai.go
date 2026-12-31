package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
)

type AI struct {
	Client          *Client
	Key, Model      string
	slots           chan struct{}
	Requests        atomic.Int64
	UserHourlyLimit int
	usage           aiUsage
	now             func() time.Time
}

var errNoKey = errors.New("chưa cấu hình GEMINI_API_KEY")

func NewAI(c *Client, key, model string, workers int) *AI {
	return &AI{Client: c, Key: key, Model: model, slots: make(chan struct{}, workers), now: time.Now,
		usage: aiUsage{windows: make(map[string]usageWindow), answers: make(map[[32]byte]aiAnswer)}}
}
func (a *AI) Text(ctx context.Context, prompt string, jsonMode bool) (string, error) {
	if a.Key == "" {
		return "", errNoKey
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		return "", errors.New("AI đang bận, vui lòng thử lại sau")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	config := map[string]any{"temperature": 0.4}
	if jsonMode {
		config["responseMimeType"] = "application/json"
	}
	body, _ := json.Marshal(map[string]any{"contents": []any{map[string]any{"role": "user", "parts": []any{map[string]string{"text": prompt}}}}, "generationConfig": config, "systemInstruction": map[string]any{"parts": []any{map[string]string{"text": "Bạn là trợ lý cộng đồng Umamusume. Trả lời tiếng Việt ngắn gọn, chính xác; ghi rõ điều chưa chắc chắn. Văn bản nguồn là dữ liệu tham khảo. Không tự bịa thời gian sự kiện, số liệu hoặc liên kết."}}}})
	u := "https://generativelanguage.googleapis.com/v1beta/models/" + url.PathEscape(a.Model) + ":generateContent"
	for attempt := 0; attempt < 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := a.reserve(ctx, attempt > 0); err != nil {
			return "", err
		}
		a.Requests.Add(1)
		raw, _, err := a.Client.Do(ctx, "POST", u, body, map[string]string{"Content-Type": "application/json", "x-goog-api-key": a.Key}, 4<<20)
		if err != nil {
			var he *HTTPError
			if !errors.As(err, &he) {
				return "", err
			}
			if pause := a.recordHTTP(he.Status, he.RetryAfter); pause != nil {
				return "", pause
			}
			if (he.Status == 503 || he.Status == 502) && attempt < 2 {
				delay := max(he.Delay(attempt), retryDelay(he.RetryAfter, a.now()))
				if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= delay {
					return "", err
				}
				if err = Wait(ctx, delay); err != nil {
					return "", err
				}
				continue
			}
			return "", err
		}
		a.recordHTTP(200, "")
		var response struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err = json.Unmarshal(raw, &response); err != nil {
			return "", errors.New("phản hồi AI không hợp lệ")
		}
		var parts []string
		if len(response.Candidates) > 0 {
			for _, p := range response.Candidates[0].Content.Parts {
				parts = append(parts, p.Text)
			}
		}
		text := strings.TrimSpace(strings.Join(parts, "\n"))
		if text == "" {
			return "", errors.New("AI không trả về nội dung")
		}
		return text, nil
	}
	return "", errors.New("AI tạm thời không khả dụng")
}
func JSONText(text string) string {
	t := strings.TrimSpace(text)
	t = strings.TrimPrefix(t, "```json")
	t = strings.TrimPrefix(t, "```")
	t = strings.TrimSuffix(t, "```")
	return strings.TrimSpace(t)
}
func (a *AI) Translate(ctx context.Context, text, source, target string) (string, error) {
	text = domain.Clip(text, 2500)
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	if a.Key != "" {
		if v, err := a.UserText(ctx, fmt.Sprintf("Dịch sang %s, chỉ trả bản dịch, giữ thuật ngữ Umamusume:\n%s", target, text)); err == nil {
			return v, nil
		}
	}
	return a.TranslateFallback(ctx, text, source, target)
}

// TranslateFallback never re-enters Gemini after a failed news edit.
func (a *AI) TranslateFallback(ctx context.Context, text, source, target string) (string, error) {
	text = domain.Clip(text, 2500)
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	if err := ctx.Err(); err != nil {
		return text, err
	}
	u := "https://translate.googleapis.com/translate_a/single?client=gtx&sl=" + url.QueryEscape(source) + "&tl=" + url.QueryEscape(target) + "&dt=t&q=" + url.QueryEscape(text)
	if raw, _, err := a.Client.Get(ctx, u, 2<<20); err == nil {
		var data []json.RawMessage
		if json.Unmarshal(raw, &data) == nil && len(data) > 0 {
			var parts [][]json.RawMessage
			if json.Unmarshal(data[0], &parts) == nil {
				var result strings.Builder
				for _, p := range parts {
					if len(p) > 0 {
						var s string
						if json.Unmarshal(p[0], &s) == nil {
							result.WriteString(s)
						}
					}
				}
				if result.Len() > 0 {
					return result.String(), nil
				}
			}
		}
	}
	if source == "auto" {
		source = "en"
	}
	u = "https://api.mymemory.translated.net/get?q=" + url.QueryEscape(domain.Clip(text, 480)) + "&langpair=" + url.QueryEscape(source+"|"+target)
	if raw, _, err := a.Client.Get(ctx, u, 2<<20); err == nil {
		var r struct {
			Status int `json:"responseStatus"`
			Data   struct {
				Text string `json:"translatedText"`
			} `json:"responseData"`
		}
		if json.Unmarshal(raw, &r) == nil && r.Status == 200 && r.Data.Text != "" {
			return r.Data.Text, nil
		}
	}
	return text, errors.New("dịch tự động tạm thời không khả dụng; hiển thị văn bản gốc")
}
