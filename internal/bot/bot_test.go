package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/config"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func testBot(t *testing.T) *Bot {
	t.Helper()
	s, e := store.Open(filepath.Join(t.TempDir(), "bot.db"))
	if e != nil {
		t.Fatal(e)
	}
	b, e := New(config.Config{Token: "test", ImageWorkers: 2, AIWorkers: 2, Poll: 10 * time.Minute}, s)
	if e != nil {
		t.Fatal(e)
	}
	b.Session.State.User = &discordgo.User{ID: "bot", Bot: true}
	b.Session.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"message","channel_id":"channel"}`))}, nil
	})}
	t.Cleanup(func() { b.cancel(); s.Close() })
	return b
}
func request(b *Bot, id, uid string) *Request {
	return &Request{B: b, Ctx: context.Background(), User: &discordgo.User{ID: uid}, I: &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{ID: id, AppID: "application", Token: "token", GuildID: "guild", ChannelID: "channel", Type: discordgo.InteractionApplicationCommand, Data: discordgo.ApplicationCommandInteractionData{Name: "test"}}}, options: map[string]*discordgo.ApplicationCommandInteractionDataOption{}}
}
func click(b *Bot, id, uid, custom, message string) *Request {
	r := request(b, id, uid)
	r.I.Type = discordgo.InteractionMessageComponent
	r.I.Data = discordgo.MessageComponentInteractionData{CustomID: custom}
	r.I.Message = &discordgo.Message{ID: message, Author: b.Session.State.User}
	return r
}
func TestDefinitions(t *testing.T) {
	defs := Definitions()
	if len(defs) != 40+NewFeatureCount {
		t.Fatal(len(defs))
	}
	features := map[int]bool{}
	names := map[string]bool{}
	for _, d := range defs {
		c := d.Command
		if names[c.Name] || len(c.Name) > 32 || len([]rune(c.Description)) > 100 || c.Description == "" {
			t.Fatal(c)
		}
		names[c.Name] = true
		if d.Feature > 0 {
			if features[d.Feature] {
				t.Fatal("duplicate feature", d.Feature)
			}
			features[d.Feature] = true
		}
		optional := false
		for _, o := range c.Options {
			if !o.Required {
				optional = true
			} else if optional {
				t.Fatalf("%s: required option follows optional", c.Name)
			}
			if len([]rune(o.Description)) > 100 || o.Description == "" {
				t.Fatal(o)
			}
		}
		if d.Admin && (c.DefaultMemberPermissions == nil || *c.DefaultMemberPermissions != discordgo.PermissionAdministrator || c.DMPermission == nil || *c.DMPermission) {
			t.Fatal("admin registration", c.Name)
		}
	}
	if len(features) != NewFeatureCount {
		t.Fatal(len(features))
	}
}
func TestQuizRewardsAndOwnership(t *testing.T) {
	b := testBot(t)
	q := Quiz{Question: "Q?", Options: []string{"A", "B", "C", "D"}, Correct: 1, Explanation: "Test"}
	s := domain.Session{ID: "quiz", Kind: "quiz", Owner: "alice", Guild: "guild", Channel: "channel", Message: "message", State: "active", Expires: time.Now().Add(time.Minute).Unix(), Payload: store.Encode(q)}
	if e := b.Store.SaveSession(context.Background(), s); e != nil {
		t.Fatal(e)
	}
	if e := b.component(click(b, "wrong-user", "bob", "quiz:quiz:1", "message")); e == nil {
		t.Fatal("ownership bypass")
	}
	if e := b.component(click(b, "correct", "alice", "quiz:quiz:1", "message")); e != nil {
		t.Fatal(e)
	}
	if e := b.component(click(b, "repeat", "alice", "quiz:quiz:1", "message")); e == nil {
		t.Fatal("repeat reward")
	}
	p, _ := b.Store.User(context.Background(), "alice")
	if p.Carats != 15100 || p.QuizScore != 1 || p.QuizPlayed != 1 {
		t.Fatal(p)
	}
}
func TestGuessSingleWinnerUnderConcurrency(t *testing.T) {
	b := testBot(t)
	q := Quiz{Question: "Q?", Options: []string{"A", "B", "C", "D"}, Correct: 0}
	s := domain.Session{ID: "guess", Kind: "guess", Owner: "owner", Guild: "guild", Channel: "channel", Message: "message", State: "active", Expires: time.Now().Add(time.Minute).Unix(), Payload: store.Encode(q)}
	if e := b.Store.SaveSession(context.Background(), s); e != nil {
		t.Fatal(e)
	}
	var winners atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if b.component(click(b, fmt.Sprint("click", n), fmt.Sprint("user", n), "guess:guess:0", "message")) == nil {
				winners.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatal(winners.Load())
	}
	var total int
	if e := b.Store.DB.QueryRow("SELECT SUM(carats-15000) FROM users").Scan(&total); e != nil || total != 200 {
		t.Fatal(total, e)
	}
}
func TestPollVoteReplacementAndBinding(t *testing.T) {
	b := testBot(t)
	p := Poll{Question: "Q", Options: []string{"A", "B"}, Votes: map[string]int{}}
	s := domain.Session{ID: "poll", Kind: "poll", Owner: "owner", Guild: "guild", Channel: "channel", Message: "message", State: "active", Expires: time.Now().Add(time.Minute).Unix(), Payload: store.Encode(p)}
	if e := b.Store.SaveSession(context.Background(), s); e != nil {
		t.Fatal(e)
	}
	if e := b.component(click(b, "forged", "alice", "poll:poll:0", "another-message")); e == nil {
		t.Fatal("message binding bypass")
	}
	for n := 0; n < 2; n++ {
		if e := b.component(click(b, fmt.Sprint("vote", n), "alice", fmt.Sprint("poll:poll:", n), "message")); e != nil {
			t.Fatal(e)
		}
	}
	updated, _ := b.Store.Session(context.Background(), s.ID)
	p, e := store.Decode[Poll](updated.Payload)
	if e != nil || len(p.Votes) != 1 || p.Votes["alice"] != 1 {
		t.Fatal(p, e)
	}
}
func TestRaceSettlementExactlyOnce(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	race := Race{Runners: []string{"A", "B"}, Bet: 500, Bets: map[string]int{"alice": 0, "bob": 1}, Winner: 0}
	s := domain.Session{ID: "race", Kind: "race", Owner: "owner", Guild: "guild", Channel: "channel", Message: "message", State: "active", Expires: time.Now().Unix() - 1, Payload: store.Encode(race)}
	if e := b.Store.SaveSession(ctx, s); e != nil {
		t.Fatal(e)
	}
	if _, e := b.finishSession(ctx, s.ID); e != nil {
		t.Fatal(e)
	}
	if _, e := b.finishSession(ctx, s.ID); !errors.Is(e, domain.ErrDuplicate) {
		t.Fatal(e)
	}
	p, e := b.Store.User(ctx, "alice")
	if e != nil || p.Carats != 16500 {
		t.Fatal(p, e)
	}
}
func TestGiveawayUniqueWinners(t *testing.T) {
	b := testBot(t)
	g := Giveaway{Prize: "Test", Count: 2, Participants: map[string]bool{"alice": true, "bob": true, "charlie": true}}
	s := domain.Session{ID: "giveaway", Kind: "giveaway", Owner: "owner", Guild: "guild", Channel: "channel", Message: "message", State: "active", Expires: time.Now().Unix() - 1, Payload: store.Encode(g)}
	if e := b.Store.SaveSession(context.Background(), s); e != nil {
		t.Fatal(e)
	}
	updated, e := b.finishSession(context.Background(), s.ID)
	if e != nil {
		t.Fatal(e)
	}
	g, e = store.Decode[Giveaway](updated.Payload)
	if e != nil || len(g.Winners) != 2 || g.Winners[0] == g.Winners[1] {
		t.Fatal(g, e)
	}
}
func TestAnnouncementModalAndQuizValidation(t *testing.T) {
	v := modalValues([]discordgo.MessageComponent{&discordgo.ActionsRow{Components: []discordgo.MessageComponent{&discordgo.TextInput{CustomID: "title", Value: "Hello"}}}})
	if v["title"] != "Hello" {
		t.Fatal(v)
	}
	if validateQuiz(Quiz{Question: "Q", Options: []string{"A", "A", "B", "C"}}) == nil {
		t.Fatal("duplicate choices accepted")
	}
}
func TestReadOnlyFeaturesRespond(t *testing.T) {
	b := testBot(t)
	for _, name := range []string{"bot-health", "uma-wallet", "uma-achievements", "uma-streak", "uma-stats", "uma-shop", "uma-inventory", "uma-quests", "uma-history", "uma-pulls", "uma-missing", "uma-favorite", "uma-wishlist", "reminders", "my-data"} {
		t.Run(name, func(t *testing.T) {
			r := request(b, name, "alice")
			r.I.Data = discordgo.ApplicationCommandInteractionData{Name: name, Resolved: &discordgo.ApplicationCommandInteractionDataResolved{Users: map[string]*discordgo.User{}}}
			if e := b.feature(r, name); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestSettingSnowflakePrecision(t *testing.T) {
	b := testBot(t)
	if e := b.Store.Set(context.Background(), "id", json.RawMessage(`1234567890123456789`)); e != nil {
		t.Fatal(e)
	}
	id, e := b.stringSetting(context.Background(), "id", "")
	if e != nil || id != "1234567890123456789" {
		t.Fatal(id, e)
	}
}

func TestSafeNetworkErrors(t *testing.T) {
	err := &url.Error{Op: "POST", URL: "https://discord.com/api/webhooks/private-token", Err: errors.New("network error")}
	if got := safeMessage(err); strings.Contains(got, "private-token") || strings.Contains(got, "webhooks") {
		t.Fatal("secret URL exposed")
	}
	if got := safeMessage(context.DeadlineExceeded); !strings.Contains(got, "hết thời gian") {
		t.Fatal(got)
	}
}

func TestReminderDeliveryAndFailures(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	s := domain.Session{ID: "reminder", Kind: "reminder", Owner: "alice", Guild: "guild", Channel: "channel", State: "active", Expires: time.Now().Unix() - 1, Payload: store.Encode(Reminder{Text: "private text"})}
	if err := b.Store.SaveSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	b.deliverReminder(ctx, s)
	got, err := b.Store.Session(ctx, s.ID)
	if err != nil || got.State != "closed" {
		t.Fatal(got, err)
	}
	s.ID = "failed-reminder"
	if err = b.Store.SaveSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	b.Session.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 403, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"code":50007,"message":"Cannot send messages to this user"}`))}, nil
	})
	for i := 0; i < 3; i++ {
		_, _ = b.Store.DB.Exec("UPDATE sessions SET expires=? WHERE id=?", time.Now().Unix()-1, s.ID)
		b.deliverReminder(ctx, s)
	}
	got, err = b.Store.Session(ctx, s.ID)
	payload, decodeErr := store.Decode[Reminder](got.Payload)
	if err != nil || decodeErr != nil || got.State != "failed" || payload.Attempts != 3 {
		t.Fatal(got.State, payload, err, decodeErr)
	}
}

func TestReminderRetriesAfterDeliveryContextCanceled(t *testing.T) {
	b := testBot(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := domain.Session{ID: "canceled-reminder", Kind: "reminder", Owner: "alice", State: "active", Expires: time.Now().Unix() - 1, Payload: store.Encode(Reminder{Text: "private text"})}
	if err := b.Store.SaveSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	b.Session.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		cancel()
		return nil, context.Canceled
	})
	b.deliverReminder(ctx, s)
	got, err := b.Store.Session(context.Background(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := store.Decode[Reminder](got.Payload)
	if err != nil || got.State != "active" || payload.Attempts != 1 || got.Expires <= time.Now().Unix() {
		t.Fatal(got.State, payload, got.Expires, err)
	}
}

func TestStoredBirthdayScheduleIsRespected(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	_ = b.Store.Set(ctx, "news_channel_id", "channel")
	_ = b.Store.Set(ctx, "last_birthday_date", domain.Date(time.Now()))
	_ = b.Store.Set(ctx, "auto_digest", false)
	b.Ready.Store(true)
	var calls atomic.Int64
	b.Remote.HTTP.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("unexpected external request")
	})
	b.autoPosts(ctx)
	if calls.Load() != 0 {
		t.Fatal("repeated imported birthday schedule")
	}
}

func TestRaceProgressIsPersisted(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	race := Race{Runners: []string{"A", "B", "C", "D", "E"}, Bet: 500, Bets: map[string]int{}, Winner: -1}
	s := domain.Session{ID: "progress", Kind: "race", Owner: "alice", Guild: "guild", Channel: "channel", Message: "message", State: "active", Expires: time.Now().Unix() - 1, Payload: store.Encode(race)}
	if err := b.Store.SaveSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	first, err := b.finishSession(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	race, err = store.Decode[Race](first.Payload)
	if err != nil || !race.Started || len(race.Positions) != 5 || first.State != "active" || race.Winner != -1 {
		t.Fatal(first.State, race, err)
	}
	race.Positions = []int{20, 15, 10, 5, 1}
	first.Payload = store.Encode(race)
	first.Expires = time.Now().Unix() - 1
	if err = b.Store.SaveSession(ctx, first); err != nil {
		t.Fatal(err)
	}
	last, err := b.finishSession(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	race, err = store.Decode[Race](last.Payload)
	if err != nil || last.State != "closed" || race.Winner != 0 || len(race.Ranking) != 5 {
		t.Fatal(last.State, race, err)
	}
}

func TestNewsSettingsAndPollValidation(t *testing.T) {
	b := testBot(t)
	r := request(b, "source-toggle", "alice")
	r.options["nguon"] = &discordgo.ApplicationCommandInteractionDataOption{Value: "game8-uma"}
	r.options["trang_thai"] = &discordgo.ApplicationCommandInteractionDataOption{Value: "off"}
	if err := b.newsCommand(r, "news-toggle"); err != nil {
		t.Fatal(err)
	}
	disabled, err := b.disabled(r.Ctx)
	if err != nil || len(disabled) != 1 || disabled[0] != "game8-uma" {
		t.Fatal(disabled, err)
	}
	r = request(b, "bad-poll", "alice")
	r.options["cau_hoi"] = &discordgo.ApplicationCommandInteractionDataOption{Value: "Question?"}
	r.options["lua_chon"] = &discordgo.ApplicationCommandInteractionDataOption{Value: "A|a"}
	if err = b.createPoll(r); err == nil {
		t.Fatal("duplicate poll choices accepted")
	}
}

func TestLongReplyPreservesFullText(t *testing.T) {
	b := testBot(t)
	var multipart bool
	b.Session.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		multipart = strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data")
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "umagp-details.txt") {
			t.Fatal("missing full-text attachment")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
	})
	if err := request(b, "long-reply", "alice").Embed("Long list", strings.Repeat("Nội dung 🏇 ", 1000)); err != nil {
		t.Fatal(err)
	}
	if !multipart {
		t.Fatal("expected a multipart response")
	}
}

func TestBusyImagePipelineDoesNotCharge(t *testing.T) {
	b := testBot(t)
	for i := 0; i < cap(b.imageJobs); i++ {
		if err := b.beginImage(); err != nil {
			t.Fatal(err)
		}
	}
	err := b.scout(request(b, "busy-scout", "alice"), 10)
	if err == nil {
		t.Fatal("accepted overloaded image job")
	}
	for len(b.imageJobs) > 0 {
		<-b.imageJobs
	}
	p, err := b.Store.User(context.Background(), "alice")
	if err != nil || p.Carats != 15000 || p.Pulls != 0 {
		t.Fatal(p, err)
	}
}

func TestNewsSettingsCanBeReadWithoutChangingFlags(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	if err := b.Store.Set(ctx, "auto_thread", true); err != nil {
		t.Fatal(err)
	}
	if err := b.newsCommand(request(b, "view-settings", "alice"), "news-settings"); err != nil {
		t.Fatal(err)
	}
	value, err := b.boolSetting(ctx, "auto_thread", false)
	if err != nil || !value {
		t.Fatal(value, err)
	}
}
