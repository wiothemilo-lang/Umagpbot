package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWebInputs(t *testing.T) {
	for _, v := range []string{"", "file:///page", "http://example.com", "https://localhost", "https://127.0.0.1/", "https://[::1]/", "https://example.com:443/", "https://a:b@example.com/", "https://one.local/", "https://one.internal/", "https://example.com/a?key=some", "https://example.com#intro", "https://example.com/api/webhooks/one", "https://example.com/%0a", "https://example.com/%3F", "https://example.com/%5c", "https://example.com/../home", "https://example.com/" + strings.Repeat("á", 200)} {
		if url, err := PublicPage(v); err == nil || url != "" {
			t.Fatalf("accepted invalid public page %q", v)
		}
	}
	for input, want := range map[string]string{" https://Example.COM ": "https://example.com/", "https://example.com/a%20b": "https://example.com/a%20b", "https://example.com/hà": "https://example.com/h%C3%A0"} {
		if got, err := PublicPage(input); err != nil || got != want {
			t.Error(got, want, err)
		}
	}
	for _, input := range []string{"", "   ", "@everyone", "name@example.com", "<@123456789012345>", "www.example.com", "https://example.com/", "discord.gg/invite", "a\u200bb", "token: private", "mật khẩu=private", strings.Repeat("x", 36), strings.Repeat("à", 81)} {
		if err := ValidateWebText(input, 80); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("unsafe input: %q", input)
		}
	}
	if err := ValidateWebText("Tin Global hôm nay?", 80); err != nil {
		t.Fatal(err)
	}
}

func webEvidence() []Evidence {
	return []Evidence{{ID: 1, Title: "Lịch đua", Site: "Nguồn A", Excerpt: "Mở ngày 20 tháng 11."}, {ID: 2, Title: "Tin thứ hai", Site: "Nguồn B", Excerpt: "Bảo trì tới 9 giờ."}}
}

func TestWebGeminiCitationsAndQuota(t *testing.T) {
	now := time.Date(2026, 12, 30, 17, 1, 0, 0, time.UTC)
	var calls int
	a := NewAI(client(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "generativelanguage.googleapis.com" || r.URL.RawQuery != "" || r.Header.Get("x-goog-api-key") != "placeholder" {
			t.Error("invalid Gemini target")
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		for _, part := range []string{"2026-12-31T00:01:00+07:00", `"responseMimeType":"application/json"`, `"responseSchema"`, `"systemInstruction"`, "Bảo trì tới 9 giờ.", `"quote"`} {
			if !strings.Contains(string(raw), part) {
				t.Error("missing web request field", part)
			}
		}
		if strings.Contains(string(raw), `"tools"`) || strings.Contains(string(raw), "placeholder") {
			t.Error("unexpected tool or key in request body")
		}
		return response(`{"candidates":[{"finishReason":"STOP","content":{"parts":[{"thought":true,"text":"hidden"},{"text":"{\"points\":["},{"text":"{\"text\":\"  Đang  bảo trì. \",\"source\":2,\"quote\":\"Bảo trì tới 9 giờ\"}]}"}]}}]}`, "application/json", 200), nil
	}), "placeholder", "model", 1)
	a.UserHourlyLimit = 2
	ctx := WithAIUser(context.Background(), "alice")
	for range 2 {
		points, err := a.SummarizeWeb(ctx, "Tin mới", now, webEvidence())
		if err != nil || len(points) != 1 || points[0].Text != "Đang bảo trì." || points[0].Source != 2 {
			t.Fatal(points, err)
		}
	}
	if _, err := a.UserText(ctx, "ordinary"); err == nil || calls != 2 || a.Status("alice").Used != 2 || a.Status("alice").Hits != 0 {
		t.Fatal("web quota or cache not shared correctly", err, calls)
	}
}

func TestWebRejectsBadCitations(t *testing.T) {
	ctx := context.Background()
	for _, text := range []string{`not json`, `{"points":[]}`, `{"points":[{"text":"OK","source":0,"quote":"Lịch đua"}]}`, `{"points":[{"text":"OK","source":3,"quote":"Lịch đua"}]}`, `{"points":[{"text":"OK","source":2,"quote":"Lịch đua"}]}`, `{"points":[{"text":"OK","source":1}]}`, `{"points":[{"text":"OK [2]","source":1,"quote":"Lịch đua"}]}`, `{"points":[{"text":"https://example.com/","source":1,"quote":"Lịch đua"}]}`, `{"points":[{"text":"@everyone","source":1,"quote":"Lịch đua"}]}`} {
		a := NewAI(client(func(*http.Request) (*http.Response, error) { return aiReply(text), nil }), "placeholder", "model", 1)
		if out, err := a.SummarizeWeb(ctx, "Tin mới", time.Now(), webEvidence()); !errors.Is(err, ErrNoEvidence) || out != nil {
			t.Fatal(text, err)
		}
	}
	a := NewAI(client(func(*http.Request) (*http.Response, error) { t.Fatal("sent invalid input"); return nil, nil }), "placeholder", "model", 1)
	for _, sources := range [][]Evidence{nil, make([]Evidence, 6), webEvidence()[1:], {{ID: 1, Title: "A"}}} {
		if _, err := a.SummarizeWeb(ctx, "Tin", time.Now(), sources); !errors.Is(err, ErrNoEvidence) {
			t.Fatal(err)
		}
	}
}

func TestWebReadPageRequiresMatchingMetadata(t *testing.T) {
	const url = "https://example.com/news"
	const entry = `{"retrievedUrl":"https://example.com/news","urlRetrievalStatus":"URL_RETRIEVAL_STATUS_SUCCESS"}`
	const metadata = `"urlContextMetadata":{"urlMetadata":[` + entry + `]}`
	for _, tc := range []struct {
		name, fields string
		ok           bool
	}{
		{"camelCase", metadata, true},
		{"protobuf", `"url_context_metadata":{"url_metadata":[{"retrieved_url":"https://example.com/news","url_retrieval_status":"URL_RETRIEVAL_STATUS_SUCCESS"}]}`, true},
		{"wrong url", strings.Replace(metadata, "/news", "/other", 1), false},
		{"no confirmation", `"urlContextMetadata":{}`, false},
		{"failed", strings.Replace(metadata, "SUCCESS", "ERROR", 1), false},
		{"multiple pages", strings.Replace(metadata, entry, entry+","+entry, 1), false},
		{"partial", metadata + `,"finishReason":"MAX_TOKENS"`, false},
		{"blocked", metadata + `,"finish_reason":"SAFETY"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewAI(client(func(r *http.Request) (*http.Response, error) {
				var body struct {
					Tools    []map[string]any `json:"tools"`
					Contents []struct{ Parts []struct{ Text string } }
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Tools) != 1 || len(body.Tools[0]) != 1 || body.Tools[0]["url_context"] == nil || !strings.Contains(body.Contents[0].Parts[0].Text, url) {
					t.Fatal("URL Context missing")
				}
				return response(fmt.Sprintf(`{"candidates":[{%s,"content":{"parts":[{"text":"Bài viết đã đăng."}]}}]}`, tc.fields), "application/json", 200), nil
			}), "placeholder", "model", 1)
			got, err := a.ReadPage(context.Background(), "Tóm tắt", url)
			if (err == nil) != tc.ok || (got == "Bài viết đã đăng.") != tc.ok {
				t.Fatal(got, err)
			}
		})
	}
}

func TestWebRedirectQuotaAndCancellation(t *testing.T) {
	for _, code := range []int{307, 429} {
		var calls atomic.Int64
		a := NewAI(client(func(r *http.Request) (*http.Response, error) {
			if calls.Add(1) != 1 || r.URL.Host != "generativelanguage.googleapis.com" {
				t.Fatal("unexpected second call")
			}
			res := response("", "application/json", code)
			res.Header.Set("Location", "https://example.com/")
			res.Header.Set("Retry-After", "80")
			return res, nil
		}), "placeholder", "model", 1)
		ctx, cancel := context.WithCancel(context.Background())
		if _, err := a.ReadPage(ctx, "Tóm tắt", "https://example.com/a"); err == nil {
			t.Fatal(code)
		}
		if code == 429 {
			if _, err := a.SummarizeWeb(ctx, "Tóm tắt", time.Now(), webEvidence()); err == nil || a.Status("").Limits != 1 {
				t.Fatal(err)
			}
		}
		cancel()
		if _, err := a.ReadPage(ctx, "Tóm tắt", "https://example.com/a"); !errors.Is(err, context.Canceled) || calls.Load() != 1 {
			t.Fatal(err)
		}
	}
}

func TestGeminiDeadlineAndOrigin(t *testing.T) {
	c := New()
	defer c.HTTP.CloseIdleConnections()
	tr := c.HTTP.Transport.(*serviceTransport)
	if tr.gemini == tr.Transport || tr.gemini.ResponseHeaderTimeout != generationTimeout || tr.ResponseHeaderTimeout != 10*time.Second {
		t.Fatal("wrong response header timeouts")
	}
	calls := 0
	c.HTTP.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) < generationTimeout-time.Second || time.Until(deadline) > generationTimeout {
			t.Error("generation does not have its full time budget", deadline)
		}
		return aiReply("ok"), nil
	})
	ctx := context.Background()
	for _, u := range []string{"https://example.com/", "http://generativelanguage.googleapis.com/"} {
		if _, _, err := c.Do(ctx, http.MethodPost, u, nil, map[string]string{"x-goog-api-key": "placeholder"}, 1024); err == nil || calls != 0 {
			t.Fatal("unexpected origin accepted")
		}
	}
	a := NewAI(c, "placeholder", "model", 1)
	if answer, err := a.Text(ctx, "test", false); err != nil || answer != "ok" || calls != 1 || c.HTTP.Timeout != 20*time.Second {
		t.Fatal(answer, err, calls, c.HTTP.Timeout)
	}
}

func TestWebSchemaUsesProtoEnumTypes(t *testing.T) {
	// generateContent's responseSchema is google.ai.generativelanguage Schema,
	// whose Type enum names are uppercase (STRING, OBJECT, ARRAY, ...).
	// responseJsonSchema is the lowercase JSON Schema field; this code uses
	// responseSchema.
	raw, err := json.Marshal(webSchema())
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{`"type":"OBJECT"`, `"type":"ARRAY"`, `"type":"STRING"`, `"type":"INTEGER"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("schema missing %s: %s", want, s)
		}
	}
	for _, bad := range []string{`"type":"object"`, `"type":"array"`, `"type":"string"`, `"type":"integer"`} {
		if strings.Contains(s, bad) {
			t.Fatalf("schema has non-enum type %s: %s", bad, s)
		}
	}
}

func webPointsMock(points string) *Client {
	return client(func(r *http.Request) (*http.Response, error) {
		quoted, err := json.Marshal(points)
		if err != nil {
			return nil, err
		}
		payload := `{"candidates":[{"content":{"parts":[{"text":` + string(quoted) + `}]}}]}`
		return response(payload, "application/json", 200), nil
	})
}

func TestSummarizeWebPointLimits(t *testing.T) {
	cases := []struct {
		name    string
		sources []Evidence
		points  string
		wantErr bool
	}{
		{"minimal", webEvidence(), `{"points":[{"text":"ok","source":1,"quote":"Lịch đua"}]}`, false},
		{"text under 300", []Evidence{{ID: 1, Title: "abcdefghij", Site: "Site", Excerpt: "abcdefghij"}}, `{"points":[{"text":"` + strings.Repeat("a", 299) + `","source":1,"quote":"abcdefghij"}]}`, false},
		{"text over 300", []Evidence{{ID: 1, Title: "abcdefghij", Site: "Site", Excerpt: "abcdefghij"}}, `{"points":[{"text":"` + strings.Repeat("a", 300) + `","source":1,"quote":"abcdefghij"}]}`, true},
		{"quote at 120", []Evidence{{ID: 1, Title: strings.Repeat("q", 120), Site: "Site", Excerpt: strings.Repeat("q", 120)}}, `{"points":[{"text":"ok","source":1,"quote":"` + strings.Repeat("q", 120) + `"}]}`, false},
		{"quote over 120", []Evidence{{ID: 1, Title: strings.Repeat("q", 121), Site: "Site", Excerpt: strings.Repeat("q", 121)}}, `{"points":[{"text":"ok","source":1,"quote":"` + strings.Repeat("q", 121) + `"}]}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := NewAI(webPointsMock(tc.points), "placeholder", "model", 1)
			_, err := a.SummarizeWeb(context.Background(), "Tin mới", time.Now(), tc.sources)
			if (err != nil) != tc.wantErr {
				t.Fatal(err)
			}
		})
	}
}

func TestReadPageClipsTo1500(t *testing.T) {
	const page = "https://example.com/news"
	long := strings.Repeat("a", 1600)
	quoted, err := json.Marshal(long)
	if err != nil {
		t.Fatal(err)
	}
	urlJSON, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	meta := fmt.Sprintf(`"urlContextMetadata":{"urlMetadata":[{"retrievedUrl":%s,"urlRetrievalStatus":"URL_RETRIEVAL_STATUS_SUCCESS"}]}`, urlJSON)
	payload := `{"candidates":[{` + meta + `,"content":{"parts":[{"text":` + string(quoted) + `}]}}]}`
	c := client(func(r *http.Request) (*http.Response, error) { return response(payload, "application/json", 200), nil })
	a := NewAI(c, "placeholder", "model", 1)
	got, err := a.ReadPage(context.Background(), "Tóm tắt", page)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1500 {
		t.Fatalf("ReadPage clip: got %d runes", len(got))
	}
}
