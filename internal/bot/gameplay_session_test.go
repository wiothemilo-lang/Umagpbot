package bot

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func TestPublishSessionCancelsWhenReplyFails(t *testing.T) {
	b := testBot(t)
	b.Session.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 500, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"message":"boom"}`))}, nil
	})
	r := request(b, "sess-fail", "alice")
	s := domain.Session{ID: r.I.ID, Kind: "quiz", Owner: r.User.ID, Guild: r.I.GuildID, Channel: r.I.ChannelID, Expires: time.Now().Add(time.Minute).Unix(), State: "active", Payload: store.Encode(Quiz{Question: "Q", Options: []string{"A", "B", "C", "D"}, Correct: 0})}
	err := b.publishSession(r, s, embed("Q", "A"), nil, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	got, e := b.Store.Session(context.Background(), s.ID)
	if e != nil {
		t.Fatal(e)
	}
	if got.State != "cancelled" {
		t.Fatal(got.State)
	}
}

func TestPublishSessionCancelsWhenMessageIDMissing(t *testing.T) {
	b := testBot(t)
	b.Session.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"channel_id":"channel"}`))}, nil
	})
	r := request(b, "sess-noid", "alice")
	s := domain.Session{ID: r.I.ID, Kind: "reminder", Owner: r.User.ID, Guild: r.I.GuildID, Channel: r.I.ChannelID, Expires: time.Now().Add(time.Minute).Unix(), State: "active", Payload: store.Encode(Reminder{Text: "hi"})}
	err := b.publishSession(r, s, embed("R", "hi"), nil, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	got, e := b.Store.Session(context.Background(), s.ID)
	if e != nil {
		t.Fatal(e)
	}
	if got.State != "cancelled" {
		t.Fatal(got.State)
	}
}

func TestPublishSessionBindsMessageOnSuccess(t *testing.T) {
	b := testBot(t)
	b.Session.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"msg-1","channel_id":"channel"}`))}, nil
	})
	r := request(b, "sess-ok", "alice")
	s := domain.Session{ID: r.I.ID, Kind: "poll", Owner: r.User.ID, Guild: r.I.GuildID, Channel: r.I.ChannelID, Expires: time.Now().Add(time.Minute).Unix(), State: "active", Payload: store.Encode(Poll{Question: "Q", Options: []string{"A", "B"}, Votes: map[string]int{}})}
	if err := b.publishSession(r, s, embed("Q", "x"), nil, nil); err != nil {
		t.Fatal(err)
	}
	got, e := b.Store.Session(context.Background(), s.ID)
	if e != nil {
		t.Fatal(e)
	}
	if got.State != "active" || got.Message != "msg-1" {
		t.Fatalf("state=%s message=%s", got.State, got.Message)
	}
}
