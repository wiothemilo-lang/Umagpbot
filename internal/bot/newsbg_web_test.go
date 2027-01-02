package bot

import (
	"net/http"
	"strings"
	"testing"
)

func TestAskWebSkipsInvalidCitationSource(t *testing.T) {
	b := testBot(t)
	out := captureWeb(t, b)
	b.AI.Key = "placeholder"
	b.AI.Model = "model"
	b.Remote.HTTP.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case "api.mwmbl.org":
			return interactionHTTP(200, `{"results":[{"title":"Uma","url":"https://example.com/game","content":"A racing game."}]}`), nil
		case "en.wikipedia.org":
			return interactionHTTP(200, `{"pages":[{"key":"Game","title":"Uma","excerpt":"Umamusume is a game."}]}`), nil
		case "generativelanguage.googleapis.com":
			return interactionHTTP(200, `{"candidates":[{"content":{"parts":[{"text":"{\"points\":[{\"text\":\"Bad ref\",\"source\":99,\"quote\":\"nope\"}]}"}]}}]}`), nil
		}
		return interactionHTTP(500, ""), nil
	})
	r := request(b, "bad-source", "alice")
	r.options["cau_hoi"] = strOption("Test?")
	r.options["tu_khoa"] = strOption("Umamusume")
	if err := b.command(r, "ask-web"); err != nil {
		t.Fatal(err)
	}
	if len(out.Embeds) != 1 {
		t.Fatalf("embeds=%d", len(out.Embeds))
	}
	if strings.Contains(out.Embeds[0].Description, "**[99]**") {
		t.Fatal("invalid citation leaked into reply")
	}
	if out.Embeds[0].Title != "Nguồn tham khảo" {
		t.Fatalf("title=%q", out.Embeds[0].Title)
	}
}
