package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
	"github.com/wiothemilo-lang/Umagpbot/internal/search"
)

type webReply struct {
	Embeds []*discordgo.MessageEmbed `json:"embeds"`
	Rows   []struct {
		Links []discordgo.Button `json:"components"`
	} `json:"components"`
	Mentions *discordgo.MessageAllowedMentions `json:"allowed_mentions"`
}

func captureWeb(t *testing.T, b *Bot) *webReply {
	t.Helper()
	var result webReply
	b.Session.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			var deferReply discordgo.InteractionResponse
			if err := json.NewDecoder(r.Body).Decode(&deferReply); err != nil || deferReply.Type != discordgo.InteractionResponseDeferredChannelMessageWithSource || deferReply.Data.Flags&discordgo.MessageFlagsEphemeral == 0 {
				t.Fatal("web command was not privately deferred", err)
			}
			return interactionHTTP(204, ""), nil
		}
		result = webReply{}
		if err := json.NewDecoder(r.Body).Decode(&result); err != nil || result.Mentions == nil || len(result.Mentions.Parse) != 0 || len(result.Embeds) != 1 {
			t.Fatal("invalid Discord response", err)
		}
		if len(result.Rows) > 1 {
			t.Fatal("too many link rows")
		}
		if len(result.Rows) == 1 {
			if len(result.Rows[0].Links) > 5 || len(result.Rows[0].Links) != len(result.Embeds[0].Fields) {
				t.Fatal(result.Rows[0])
			}
			for _, link := range result.Rows[0].Links {
				if _, err := remote.PublicPage(link.URL); err != nil || link.Style != discordgo.LinkButton || link.CustomID != "" {
					t.Fatal(link, err)
				}
			}
		}
		return interactionHTTP(200, `{"id":"message"}`), nil
	})
	return &result
}

func TestAskWebFromInteractionToCitedReply(t *testing.T) {
	b := testBot(t)
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	out := captureWeb(t, b)
	b.AI.Key = "placeholder"
	b.AI.Model = "model"
	b.AI.UserHourlyLimit = 1
	var calls atomic.Int64
	b.Remote.HTTP.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if req.URL.Host != "generativelanguage.googleapis.com" && (req.URL.Query().Get("q") != "Umamusume" || req.Header.Get("x-goog-api-key") != "") {
			t.Error("sent question or Gemini header to search index")
		}
		switch req.URL.Host {
		case "api.mwmbl.org":
			return interactionHTTP(200, `{"results":[{"title":"Umamusume @everyone **title**","url":"https://example.com/game","content":"A racing game."}]}`), nil
		case "en.wikipedia.org":
			return interactionHTTP(200, `{"pages":[{"key":"Game","title":"Uma","excerpt":"Umamusume is a game."}]}`), nil
		case "generativelanguage.googleapis.com":
			body, _ := io.ReadAll(req.Body)
			if !strings.Contains(string(body), "Thể loại nào?") || !strings.Contains(string(body), "racing game") {
				t.Error("missing question or snippets")
			}
			return interactionHTTP(200, `{"candidates":[{"content":{"parts":[{"text":"{\"points\":[{\"text\":\"Đây là trò chơi đua.\",\"source\":1,\"quote\":\"racing game\"}]}"}]}}]}`), nil
		}
		t.Error("unexpected target")
		return nil, errors.New("unexpected host")
	})
	i := slashCommand(b, "ask-web", "test-web")
	i.Data = discordgo.ApplicationCommandInteractionData{Name: "ask-web", Options: []*discordgo.ApplicationCommandInteractionDataOption{{Name: "cau_hoi", Value: "Thể loại nào?"}, {Name: "tu_khoa", Value: "Umamusume"}}}
	b.handle(nil, i)
	if b.webCited.Load() != 1 || b.webFallbacks.Load() != 0 || !strings.Contains(logs.String(), "first cited Gemini reply delivered") {
		t.Fatal("cited reply not recorded")
	}
	for _, text := range []string{"Thể loại", "Umamusume", "example.com", "test-web", "placeholder", "alice"} {
		if strings.Contains(logs.String(), text) {
			t.Fatal("unexpected content in web log")
		}
	}
	if calls.Load() != 3 || b.AI.Status("alice").Used != 1 || len(out.Embeds) != 1 {
		t.Fatal(calls.Load(), out)
	}
	e := out.Embeds[0]
	if len(e.Fields) != 2 || !strings.Contains(e.Fields[0].Value, "Mwmbl · example.com · CC BY-NC-SA 4.0") || !strings.Contains(e.Fields[1].Value, "Wikipedia EN · en.wikipedia.org · CC BY-SA 4.0") {
		t.Fatal("missing search attribution")
	}
	if !strings.Contains(e.Description, "**[1]**") || !strings.Contains(e.Fields[0].Value, "racing game") || strings.Contains(e.Fields[0].Name, "@everyone") || !strings.Contains(e.Footer.Text, "UTC+7") || out.Rows[0].Links[0].URL != "https://example.com/game" {
		t.Fatal(e)
	}
	r := request(b, "search", "alice")
	r.options["tu_khoa"] = strOption("Umamusume")
	if err := b.command(r, "web-search"); err != nil || calls.Load() != 3 || b.Search.Hits.Load() != 1 || out.Embeds[0].Title != "Kết quả tìm kiếm" {
		t.Fatal(err, calls.Load())
	}
	if err := b.command(r, "web-search"); err == nil {
		t.Error("missing per-user search cooldown")
	}
}

func TestAskWebFallbackAndGameRouting(t *testing.T) {
	for _, tc := range []struct{ name, mode, want string }{
		{"ask", "no key", "chưa được cấu hình"}, {"ask-web", "invalid", "Chưa đủ căn cứ"}, {"ask-web", "quota", "429"}, {"ask-web", "offline", "chưa thể tổng hợp"}, {"uma-event", "no key", "ngày mở"},
	} {
		t.Run(tc.name+tc.mode, func(t *testing.T) {
			b := testBot(t)
			out := captureWeb(t, b)
			if tc.mode != "no key" {
				b.AI.Key = "placeholder"
			}
			b.Remote.HTTP.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "umapyoi.net" && r.URL.Path == "/api/v1/en/news/latest/32" && r.URL.RawQuery == "" {
					return interactionHTTP(200, `[{"announce_id":42,"title":"Story Event","message":"Event notice","post_at":1700000000}]`), nil
				}
				if r.URL.Host != "generativelanguage.googleapis.com" {
					t.Errorf("unexpected lookup: %s", r.URL.Host)
				}
				switch tc.mode {
				case "invalid":
					return interactionHTTP(200, `{"candidates":[{"content":{"parts":[{"text":"{\"points\":[]}"}]}}]}`), nil
				case "quota":
					return interactionHTTP(429, "do not display"), nil
				default:
					return nil, errors.New("do not display")
				}
			})
			r := request(b, "fallback", "alice")
			r.options["cau_hoi"] = strOption("Sự kiện Global mới nhất?")
			if err := b.command(r, tc.name); err != nil {
				t.Fatal(err)
			}
			if tc.name != "uma-event" && (b.webFallbacks.Load() != 1 || b.webCited.Load() != 0) {
				t.Fatal("incorrect fallback tally")
			}
			e := out.Embeds[0]
			if !strings.Contains(e.Description, tc.want) || strings.Contains(e.Description, "do not display") || !strings.Contains(e.Description, "được đăng ngày 15/11/2023") || !strings.Contains(e.Fields[0].Value, "Đăng 15/11/2023 05:13") || !strings.Contains(e.Fields[0].Value, "Event notice") || out.Rows[0].Links[0].URL != "https://umapyoi.net/en/news/42" {
				t.Fatal(e, e.Fields[0])
			}
		})
	}
}

func TestAskWebCurrentIndexWithoutDates(t *testing.T) {
	b := testBot(t)
	out := captureWeb(t, b)
	b.AI.Key = "placeholder"
	b.Remote.HTTP.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.mwmbl.org":
			return interactionHTTP(200, `{"results":[]}`), nil
		case "vi.wikipedia.org":
			if r.URL.Query().Get("q") != "Hà Nội" {
				t.Error("unexpected generated keywords")
			}
			return interactionHTTP(200, `{"pages":[{"key":"Hà_Nội","title":"Hà Nội","excerpt":"Hà Nội là thủ đô."}]}`), nil
		case "generativelanguage.googleapis.com":
			return interactionHTTP(200, `{"candidates":[{"content":{"parts":[{"text":"{\"points\":[{\"text\":\"Đây là thủ đô.\",\"source\":1,\"quote\":\"Hà Nội là thủ đô\"}]}"}]}}]}`), nil
		}
		return nil, errors.New("unexpected provider")
	})
	r := request(b, "current-web", "alice")
	r.options["cau_hoi"] = strOption("Hà Nội hôm nay?")
	if err := b.command(r, "ask-web"); err != nil || len(out.Embeds) != 1 || !strings.Contains(out.Embeds[0].Description, "không cung cấp ngày đăng") || !strings.Contains(out.Embeds[0].Description, "[1]") {
		t.Fatal(err, out)
	}
}

func TestAskWebPagePrivacyAndLimits(t *testing.T) {
	b := testBot(t)
	out := captureWeb(t, b)
	b.AI.Key = "placeholder"
	var calls atomic.Int64
	b.Remote.HTTP.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if req.URL.Host != "generativelanguage.googleapis.com" {
			t.Error("bot dialed a user URL")
		}
		return interactionHTTP(200, `{"candidates":[{"content":{"parts":[{"text":"Tóm tắt bài viết."}]},"urlContextMetadata":{"urlMetadata":[{"retrievedUrl":"https://example.com/article","urlRetrievalStatus":"URL_RETRIEVAL_STATUS_SUCCESS"}]}}]}`), nil
	})
	for i, options := range []map[string]string{{"cau_hoi": "@everyone"}, {"cau_hoi": "Tóm tắt", "link": "https://example.com/?secret=1"}, {"cau_hoi": "Tóm tắt", "link": "https://example.com/article", "nguon": "web"}, {"cau_hoi": "Tóm tắt", "tu_khoa": "token=private"}} {
		r := request(b, fmt.Sprint(i), "alice")
		for k, v := range options {
			r.options[k] = strOption(v)
		}
		if err := b.command(r, "ask-web"); err == nil || calls.Load() != 0 {
			t.Fatal("invalid arguments reached network", i)
		}
	}
	r := request(b, "page", "alice")
	r.options["cau_hoi"] = strOption("Tóm tắt")
	r.options["link"] = strOption("https://example.com/article")
	if err := b.command(r, "ask-web"); err != nil || calls.Load() != 1 || b.webPages.Load() != 1 || out.Rows[0].Links[0].URL != "https://example.com/article" {
		t.Fatal(err, calls.Load())
	}
	if err := b.command(request(b, "status", "alice"), "bot-health"); err != nil || !strings.Contains(out.Embeds[0].Description, "Đọc link: 1") || strings.Contains(out.Embeds[0].Description, "example.com") {
		t.Fatal("wrong web health summary", err)
	}
	r = request(b, "general", "bob")
	r.options["cau_hoi"] = strOption("Hà Nội hôm nay thế nào?")
	if err := b.command(r, "ask"); err != nil || calls.Load() != 1 || !strings.Contains(out.Embeds[0].Description, "/ask-web") {
		t.Fatal(err)
	}
	if v := webKeywords("Cho mình biết Umamusume là gì?"); v != "Umamusume" {
		t.Fatal(v)
	}
	if !b.defs["web-search"].Private || !b.defs["ask-web"].Private || b.defs["ask"].Private {
		t.Fatal("wrong visibility")
	}
}

func TestSourceDiscordBudget(t *testing.T) {
	b := testBot(t)
	out := captureWeb(t, b)
	r := request(b, "budget", "alice")
	r.Ctx = remote.WithAIUser(context.Background(), "alice")
	long := strings.Repeat("🌐*", 2000)
	report := search.Report{Checked: time.Now(), Unavailable: []string{"Wikipedia"}}
	for i := range search.MaxResults {
		report.Results = append(report.Results, search.Result{URL: fmt.Sprintf("https://example.com/%d", i), Title: long, Excerpt: long, Provider: "Mwmbl"})
	}
	if err := replySources(r, "Test", long, report, true); err != nil {
		t.Fatal(err)
	}
	e := out.Embeds[0]
	text := e.Title + e.Description + e.Footer.Text
	for _, f := range e.Fields {
		text += f.Name + f.Value
	}
	if domain.ClipUTF16(text, 6000) != text {
		t.Fatal("exceeded Discord embed limit")
	}
	report.Results[0].URL = "https://localhost/"
	if err := replySources(r, "Test", "", report, true); !errors.Is(err, search.ErrUnavailable) {
		t.Fatal(err)
	}
}
