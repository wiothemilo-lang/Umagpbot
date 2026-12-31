package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/game"
	"github.com/wiothemilo-lang/Umagpbot/internal/search"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func strOption(value string) *discordgo.ApplicationCommandInteractionDataOption {
	return &discordgo.ApplicationCommandInteractionDataOption{Value: value}
}

func TestProductivityCommands(t *testing.T) {
	b := testBot(t)
	for _, name := range []string{"uma-home", "uma-help", "uma-cooldowns", "uma-collection-list", "uma-goal", "uma-search"} {
		r := request(b, name, "alice")
		r.options["tu_khoa"] = strOption("Gold")
		if err := b.command(r, name); err != nil {
			t.Fatal(name, err)
		}
	}
	if _, err := b.Game.Daily(context.Background(), "daily", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := b.command(request(b, "all", "alice"), "uma-claim-all"); err != nil {
		t.Fatal(err)
	}
	r := request(b, "goal", "alice")
	r.options["carats"] = &discordgo.ApplicationCommandInteractionDataOption{Value: int64(30000)}
	if err := b.command(r, "uma-goal"); err != nil {
		t.Fatal(err)
	}
	r = request(b, "empty-search", "alice")
	if err := b.command(r, "uma-search"); err == nil {
		t.Fatal("accepted empty search")
	}
}

func TestPanelOwnershipExpiryAndNavigation(t *testing.T) {
	b := testBot(t)
	expires := time.Now().Add(panelLifetime).Unix()
	for _, tc := range []struct{ user, id string }{
		{"bob", panelID("alice", "daily", 0, "all", expires)},
		{"alice", panelID("alice", "daily", 0, "all", time.Now().Unix()-1)},
		{"alice", "panel:alice:bad:home:0:all"},
		{"alice", panelID("alice", "home", -1, "all", expires)},
	} {
		if err := b.component(click(b, "bad", tc.user, tc.id, "message")); err == nil {
			t.Fatal("accepted invalid panel", tc)
		}
	}
	for i, view := range []string{"home", "cooldowns", "collection", "help", "daily", "work", "claim", "daily"} {
		filter := "all"
		if view == "help" {
			filter = "start"
		}
		if err := b.component(click(b, fmt.Sprint("nav", i), "alice", panelID("alice", view, 0, filter, expires), "message")); err != nil {
			t.Fatal(view, err)
		}
	}
	p, _ := b.Store.User(context.Background(), "alice")
	if p.Carats < 18750 || p.Carats > 19150 {
		t.Fatal("daily/work/claim double credit", p.Carats)
	}
	r := click(b, "filter", "alice", panelID("alice", "collection-filter", 0, "all", expires), "message")
	r.I.Data = discordgo.MessageComponentInteractionData{CustomID: panelID("alice", "collection-filter", 0, "all", expires), Values: []string{"favorite"}}
	if err := b.component(r); err != nil {
		t.Fatal(err)
	}
	if err := b.help(request(b, "admin-help", "alice"), "admin", 0, expires); err == nil {
		t.Fatal("exposed admin group")
	}
}

func TestPanelUpdatesOriginalMessage(t *testing.T) {
	b := testBot(t)
	var callback discordgo.InteractionResponse
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/callback") {
			if err := json.NewDecoder(req.Body).Decode(&callback); err != nil {
				t.Fatal(err)
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
	})
	r := click(b, "update", "alice", panelID("alice", "home", 0, "all", time.Now().Add(panelLifetime).Unix()), "message")
	r.I.User = r.User
	b.handle(b.Session, r.I)
	if callback.Type != discordgo.InteractionResponseDeferredMessageUpdate {
		t.Fatal(callback.Type)
	}
}

func TestCollectionPaginationAndDayBoundary(t *testing.T) {
	p := domain.NewProfile()
	p.Owned = append(p.Owned, domain.Pool1...)
	p.Owned = append(p.Owned, domain.Pool2...)
	names, err := collectionNames(p, "1")
	if err != nil || len(names) != len(domain.Pool1) {
		t.Fatal(names, err)
	}
	for _, n := range names {
		if domain.BaseStars(n) != 1 {
			t.Fatal(n)
		}
	}
	if _, err = collectionNames(p, "invalid"); err == nil {
		t.Fatal("invalid filter")
	}
	start, end, page, pages := pageRange(17, 99)
	if start != 16 || end != 17 || page != 2 || pages != 3 {
		t.Fatal(start, end, page, pages)
	}
	now := time.Date(2026, 12, 30, 16, 59, 0, 0, time.UTC)
	if nextDay(now).Sub(now) != time.Minute {
		t.Fatal(nextDay(now))
	}
}

func TestReminderEditAndStaleDelivery(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	s := domain.Session{ID: "edit", Kind: "reminder", Owner: "alice", State: "active", Expires: time.Now().Add(time.Minute).Unix(), Payload: store.Encode(Reminder{Text: "old"})}
	if err := b.Store.SaveSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	minutes, body := int64(30), "new text"
	if _, err := b.editReminder(ctx, "wrong", "bob", s.ID, &minutes, &body); err == nil {
		t.Fatal("ownership bypass")
	}
	if _, err := b.editReminder(ctx, "nothing", "alice", s.ID, nil, nil); err == nil {
		t.Fatal("accepted no changes")
	}
	updated, err := b.editReminder(ctx, "edit", "alice", s.ID, &minutes, &body)
	if err != nil || updated.Expires < time.Now().Add(29*time.Minute).Unix() {
		t.Fatal(updated, err)
	}
	b.deliverReminder(ctx, s) // stale scheduler snapshot must not send the rescheduled item.
	got, _ := b.Store.Session(ctx, s.ID)
	p, _ := store.Decode[Reminder](got.Payload)
	if got.State != "active" || p.Text != body {
		t.Fatal(got, p)
	}
	_, _ = b.Store.DB.Exec("UPDATE sessions SET state='delivering' WHERE id=?", s.ID)
	if _, err = b.editReminder(ctx, "sending", "alice", s.ID, &minutes, nil); err == nil {
		t.Fatal("edited in-flight delivery")
	}
}

func TestPollCloseAndRetract(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	s := domain.Session{ID: "manage", Kind: "poll", Owner: "owner", Guild: "guild", Channel: "channel", Message: "message", State: "active", Expires: time.Now().Add(time.Hour).Unix(), Payload: store.Encode(Poll{Question: "Q", Options: []string{"A", "B"}, Votes: map[string]int{"alice": 1}})}
	if err := b.Store.SaveSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	if _, err := b.managePoll(ctx, "bad", "alice", "guild", "other", s.ID, false, false); err == nil {
		t.Fatal("channel bypass")
	}
	updated, err := b.managePoll(ctx, "retract", "alice", "guild", "channel", s.ID, false, false)
	p, _ := store.Decode[Poll](updated.Payload)
	if err != nil || len(p.Votes) != 0 {
		t.Fatal(p, err)
	}
	if _, err = b.managePoll(ctx, "forged", "alice", "guild", "channel", s.ID, true, false); err == nil {
		t.Fatal("close ownership bypass")
	}
	updated, err = b.managePoll(ctx, "close", "moderator", "guild", "channel", s.ID, true, true)
	if err != nil || updated.State != "closed" {
		t.Fatal(updated, err)
	}
	if err = b.component(click(b, "late", "alice", "poll:manage:0", "message")); err == nil {
		t.Fatal("voted on closed poll")
	}
}

func TestPollVoteUpdatesVisibleCountsAndKeepsButtons(t *testing.T) {
	b := testBot(t)
	s := domain.Session{ID: "live", Kind: "poll", Owner: "owner", Guild: "guild", Channel: "channel", Message: "message", State: "active", Expires: time.Now().Add(time.Hour).Unix(), Payload: store.Encode(Poll{Question: "Q", Options: []string{"A", "B"}, Votes: map[string]int{}})}
	if err := b.Store.SaveSession(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	var updated bool
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "/channels/") && req.Method == "PATCH" {
			var payload struct {
				Embeds     []*discordgo.MessageEmbed `json:"embeds"`
				Components []json.RawMessage         `json:"components"`
			}
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if len(payload.Components) == 0 || len(payload.Embeds) != 1 || !strings.Contains(payload.Embeds[0].Description, "**A** • 1 phiếu") {
				t.Fatal("stale poll message or removed buttons", payload)
			}
			updated = true
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
	})
	if err := b.component(click(b, "live-vote", "alice", "poll:live:0", "message")); err != nil {
		t.Fatal(err)
	}
	if !updated {
		t.Fatal("poll message never updated")
	}
}

func TestPollEditFailureReportsPersistedResult(t *testing.T) {
	b := testBot(t)
	s := domain.Session{ID: "failed-edit", Kind: "poll", Owner: "alice", Guild: "guild", Channel: "channel", Message: "message", State: "active", Expires: time.Now().Add(time.Hour).Unix(), Payload: store.Encode(Poll{Question: "Q", Options: []string{"A", "B"}, Votes: map[string]int{}})}
	if err := b.Store.SaveSession(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	var text string
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "/channels/") {
			return &http.Response{StatusCode: 403, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"message":"Missing Permissions","code":50013}`))}, nil
		}
		var payload struct {
			Content string `json:"content"`
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		text = payload.Content
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
	})
	r := request(b, "close-failed-edit", "alice")
	r.options["ma"] = strOption(s.ID)
	if err := b.command(r, "poll-close"); err != nil {
		t.Fatal(err)
	}
	got, _ := b.Store.Session(context.Background(), s.ID)
	if got.State != "closed" || !strings.Contains(text, "Chưa cập nhật được tin gốc") || !strings.Contains(text, "/poll-results") {
		t.Fatal(got.State, text)
	}
}

func bucketCount(b *Bot) int {
	b.Session.Ratelimiter.Lock()
	defer b.Session.Ratelimiter.Unlock()
	return reflect.ValueOf(b.Session.Ratelimiter).Elem().FieldByName("buckets").Len()
}

func TestInteractionBucketsStayBounded(t *testing.T) {
	b := testBot(t)
	const requests = 2000
	for i := 0; i < requests; i++ {
		i := &discordgo.Interaction{ID: fmt.Sprint(i), AppID: "app", Token: fmt.Sprint("private-token-", i)}
		if err := b.respond(i, &discordgo.InteractionResponse{Type: discordgo.InteractionResponseDeferredChannelMessageWithSource}); err != nil {
			t.Fatal(err)
		}
		if _, err := b.editResponse(context.Background(), i, &discordgo.WebhookEdit{Files: []*discordgo.File{file("fixture.txt", []byte("fixture"))}}); err != nil {
			t.Fatal(err)
		}
	}
	if count := bucketCount(b); count > 128 {
		t.Fatal("unbounded interaction buckets", count)
	} else {
		t.Logf("%d callbacks + %d multipart edits: %d retained buckets (limit 128)", requests, requests, count)
	}
}

func TestLegacyInteractionBucketGrowthReproduction(t *testing.T) {
	b := testBot(t)
	for n := 0; n < 512; n++ {
		i := &discordgo.Interaction{ID: fmt.Sprint(n), Token: fmt.Sprint("fixture-token-", n)}
		if err := b.Session.InteractionRespond(i, &discordgo.InteractionResponse{Type: discordgo.InteractionResponseDeferredChannelMessageWithSource}); err != nil {
			t.Fatal(err)
		}
	}
	if count := bucketCount(b); count != 512 {
		t.Fatal(count)
	} else {
		t.Logf("Upstream callback path: 512 unique interactions retain %d buckets; regression reproduced with fake HTTP", count)
	}
}

func TestInteractionBucketWaitCancels(t *testing.T) {
	b := testBot(t)
	key := interactionBucket("response", "token")
	bucket := b.Session.Ratelimiter.GetBucket(key)
	bucket.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := b.editResponse(ctx, &discordgo.Interaction{AppID: "app", Token: "token"}, &discordgo.WebhookEdit{})
	bucket.Unlock()
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatal(err, time.Since(start))
	}
	bucket.Lock()
	if err = bucket.Release(http.Header{"X-Ratelimit-Remaining": []string{"0"}, "X-Ratelimit-Reset-After": []string{"60"}}); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel2()
	start = time.Now()
	_, err = b.editResponse(ctx2, &discordgo.Interaction{AppID: "app", Token: "token"}, &discordgo.WebhookEdit{})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatal("rate-limit wait did not cancel", err)
	}
}

func TestInteractionRateLimitReturnsWithoutAutomaticRetry(t *testing.T) {
	b := testBot(t)
	requests := 0
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"retry_after":60,"global":false}`))}, nil
	})
	err := b.respond(&discordgo.Interaction{ID: "limited", Token: "private-token"}, &discordgo.InteractionResponse{Type: discordgo.InteractionResponseDeferredChannelMessageWithSource})
	var rateLimit *discordgo.RateLimitError
	if !errors.As(err, &rateLimit) || requests != 1 {
		t.Fatal("interaction did not return its rate limit immediately", requests, err)
	}
}

func TestChannelSendPreservesAutomaticRateLimitRetry(t *testing.T) {
	b := testBot(t)
	requests := 0
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"retry_after":0.001,"global":false}`))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	message, err := b.Session.ChannelMessageSendComplex("channel", &discordgo.MessageSend{Content: "News"}, discordgo.WithContext(ctx))
	if err != nil || message.ID != "message" || requests != 2 {
		t.Fatal("channel send lost retry after a definite 429 rejection", requests, err)
	}
}

func TestManagementCommandsRespond(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	s := domain.Session{ID: "reminder-edit-command", Kind: "reminder", Owner: "alice", Guild: "guild", Channel: "channel", State: "active", Expires: time.Now().Add(time.Hour).Unix(), Payload: store.Encode(Reminder{Text: "old"})}
	if err := b.Store.SaveSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	r := request(b, "edit-command", "alice")
	r.options["ma"], r.options["noi_dung"] = strOption(s.ID), strOption("new")
	if err := b.command(r, "remind-edit"); err != nil {
		t.Fatal(err)
	}
	s.ID, s.Kind, s.Message = "poll-command", "poll", "message"
	s.Payload = store.Encode(Poll{Question: "Q", Options: []string{"A", "B"}, Votes: map[string]int{"alice": 0}})
	if err := b.Store.SaveSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"poll-retract", "poll-close"} {
		r = request(b, name, "alice")
		r.options["ma"] = strOption(s.ID)
		if err := b.command(r, name); err != nil {
			t.Fatal(name, err)
		}
	}
}

func TestCooldownStorageReclaimed(t *testing.T) {
	b := testBot(t)
	for i := 0; i < 4096; i++ {
		b.cooldown[fmt.Sprint(i)] = time.Now().Add(-time.Second)
	}
	b.pruneCooldowns(time.Now())
	if len(b.cooldown) != 0 {
		t.Fatal(len(b.cooldown))
	}
	for i := 0; i < 4096; i++ {
		b.cooldown[fmt.Sprint(i)] = time.Now().Add(time.Hour)
	}
	if err := b.limited("extra", "scout", time.Second); err == nil {
		t.Fatal("exceeded hard cap")
	}
	if len(b.cooldown) != 4096 {
		t.Fatal(len(b.cooldown))
	}
}

func TestPanelPayloadFixtures(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	name := domain.Pool1[1]
	b.Game.Now = func() time.Time { return time.Date(2026, 12, 31, 10, 0, 0, 0, domain.VN) }
	if err := b.Store.Transact(ctx, "", func(tx *store.Tx) error {
		p := domain.NewProfile()
		p.Carats, p.SavingsGoal = 18250, 30000
		p.LastDaily = domain.Date(b.Game.Now())
		p.Owned = append(p.Owned, domain.Pool1[:3]...)
		p.Owned = append(p.Owned, domain.Pool2[:3]...)
		p.Owned = append(p.Owned, domain.Pool3[:3]...)
		p.Favorites = []string{name}
		p.StarLevels[domain.Pool3[0]], p.StarLevels[domain.Pool3[1]] = 4, 5
		p.Training[name], p.Shards[name], p.Pity = 23, 7, 42
		p.Pulls, p.SSRCount = 450, 17
		p.Progress(b.Game.Now(), "daily", 1)
		return tx.SaveUser("alice", p)
	}); err != nil {
		t.Fatal(err)
	}
	initial, err := b.Store.User(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]json.RawMessage{}
	// Keep the exported controls stable across runs, independent of the wall
	// clock used by Discord. The original payload is still validated below.
	panelTime := regexp.MustCompile(`"custom_id":"panel:(alice|bob):[0-9]+:`)
	var current string
	var mu sync.Mutex
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method == "PATCH" {
			raw, err := io.ReadAll(req.Body)
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			fixtures[current] = panelTime.ReplaceAll(raw, []byte(`"custom_id":"panel:$1:1798686900:`))
			mu.Unlock()
			var data struct {
				Embeds     []*discordgo.MessageEmbed `json:"embeds"`
				Components []json.RawMessage         `json:"components"`
			}
			if err = json.Unmarshal(raw, &data); err != nil {
				t.Error(err)
			}
			if len(data.Embeds) != 1 || len(data.Components) > 5 {
				t.Error("invalid Discord payload")
			}
			assertPanelComponentIDsUnique(t, data.Components)
			for _, e := range data.Embeds {
				if len([]rune(e.Description)) > 4096 || len(e.Fields) > 25 {
					t.Error("embed overflow")
				}
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
	})
	expires := time.Now().Add(panelLifetime).Unix()
	for _, fixture := range []struct {
		name string
		draw func() error
	}{
		{"home", func() error { return b.home(request(b, "home", "alice"), "") }},
		{"success", func() error {
			reward, _, err := b.Game.ClaimAll(ctx, "fixture-claim", "alice")
			if err != nil {
				return err
			}
			defer seedRunner(t, b, "alice", initial)
			return b.home(request(b, "success", "alice"), fmt.Sprintf("Đã nhận thưởng nhiệm vụ: +%d Carats.", reward))
		}},
		{"work", func() error {
			worked := initial
			worked.Quest = maps.Clone(initial.Quest)
			worked.LastWork = b.Game.Now().Unix()
			worked.Carats += 600
			worked.Progress(b.Game.Now(), "work", 1)
			seedRunner(t, b, "alice", worked)
			defer seedRunner(t, b, "alice", initial)
			return b.home(request(b, "work", "alice"), "Đã làm việc: +600 Carats.")
		}},
		{"error", func() error {
			return b.home(request(b, "error", "alice"), "Chưa hoàn tất: Discord đang giới hạn tốc độ. Chờ một lúc rồi thử lại.")
		}},
		{"cooldowns", func() error { return b.cooldowns(request(b, "cooldowns", "alice")) }},
		{"collection", func() error { return b.collectionList(request(b, "collection", "alice"), "all", 0, expires) }},
		{"collection-next", func() error { return b.collectionList(request(b, "next", "alice"), "all", 1, expires) }},
		{"pity", func() error { return b.pityPanel(request(b, "pity", "alice"), expires) }},
		{"empty", func() error { return b.collectionList(request(b, "empty", "bob"), "all", 0, expires) }},
		{"help", func() error { return b.help(request(b, "help", "alice"), "start", 0, expires) }},
	} {
		current = fixture.name
		if err := fixture.draw(); err != nil {
			t.Fatal(err)
		}
	}
	groups := map[string]int{}
	for _, d := range Definitions() {
		if !d.Admin {
			groups[helpGroup(d)]++
		}
	}
	for group, count := range groups {
		for page := 0; page*pageSize < count; page++ {
			current = "help-" + group
			if page > 0 {
				current += fmt.Sprintf("-%d", page)
			}
			if err := b.help(request(b, current, "alice"), group, page, expires); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, filter := range collectionFilters[1:] {
		current = "filter-" + filter.value
		if err := b.collectionList(request(b, current, "alice"), filter.value, 0, expires); err != nil {
			t.Fatal(err)
		}
	}
	// Every visible character has a card, including the last page. Use a
	// fixed six-point gain so the preview is reproducible. Real button charges
	// and random gains are covered in characters_test.go and game tests.
	drawCards := func(p domain.Profile, runner, prefix, notice string) {
		t.Helper()
		draw := func(route string, profile domain.Profile, focus, message string) {
			t.Helper()
			current = prefix + route
			if runner != name {
				// Use the sample name in the preview index for readable diffs.
				// The controls inside the payload keep their real Discord IDs.
				current += ": " + runner
			}
			v := characterView{filter: "all", expires: expires, focus: focus, notice: message}
			if err := b.characterCard(request(b, current, "alice"), profile, runner, v); err != nil {
				t.Fatal(err)
			}
		}
		draw("runner", p, "", notice)
		for _, focus := range domain.TrainingFocus {
			draw("focus-"+focus, p, focus, "")
			trained := p
			trained.Training = maps.Clone(p.Training)
			trained.Attributes = maps.Clone(p.Attributes)
			stats := domain.TrainingStats{}
			maps.Copy(stats, p.Attributes[runner])
			stats[focus] += 6
			trained.Attributes[runner] = stats
			trained.Training[runner] += 6
			trained.LastTrain = domain.Date(b.Game.Now())
			trained.Carats -= domain.TrainingCost
			result := game.TrainingResult{Profile: trained, Name: runner, Focus: focus, Points: 6}
			draw("trained-"+focus, trained, "", trainingNotice(result))
			if prefix != "" {
				draw("after-"+focus, trained, "", notice)
			}
		}
	}
	for _, runner := range initial.Owned {
		drawCards(initial, runner, "", "")
	}
	raised, err := b.Game.Upgrade(ctx, "fixture-upgrade", "alice", name, 1)
	if err != nil {
		t.Fatal(err)
	}
	drawCards(raised, name, "raised-", upgradeNotice(1))
	// A small roster lets the offline UI exercise every possible order without
	// duplicating the game's ownership or scoring logic in JavaScript.
	roster := []string{domain.Pool1[0], domain.Pool2[0], domain.Pool3[0]}
	profile := domain.NewProfile()
	profile.Owned = roster
	profile.Training[roster[0]] = 20
	seedRunner(t, b, "bob", profile)
	var draft func([]string)
	draft = func(names []string) {
		current = "team-" + draftID(names)
		if err := b.teamPanel(request(b, current, "bob"), 0, expires, names, ""); err != nil {
			t.Fatal(err)
		}
		for _, n := range roster {
			if !slices.Contains(names, n) {
				draft(append(slices.Clone(names), n))
			}
		}
	}
	draft(nil)
	for i, a := range roster {
		for j, c := range roster {
			if i == j {
				continue
			}
			names := [3]string{a, roster[3-i-j], c}
			current = "saved-" + draftID(names[:])
			if err := b.saveTeam(request(b, current, "bob"), names, expires); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := b.Game.SaveTeam(ctx, "fixture-alice", "alice", [3]string(roster)); err != nil {
		t.Fatal(err)
	}
	duel, err := b.Game.Challenge(ctx, "guild", "alice", "bob")
	if err != nil {
		t.Fatal(err)
	}
	duel.Wins = [2]int{2, 1}
	for i := range game.Stages {
		duel.Scores[0][i] = duel.Teams[0][i].Power + []int{16, 3, 18}[i]
		duel.Scores[1][i] = duel.Teams[1][i].Power + []int{3, 19, 1}[i]
	}
	for _, state := range []string{"active", "completed", "declined", "cancelled", "closed"} {
		current = "pvp-" + state
		e, components := duelMessage(domain.Session{ID: "sample", Owner: "alice", State: state, Expires: b.Game.Now().Add(2 * time.Minute).Unix()}, duel)
		if _, err := request(b, current, "alice").Reply("", e, components); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.Store.DB.Exec(`INSERT INTO league_matches VALUES('sample','guild','2026-12-28','2026-12-31','alice','bob',2,1,?)`, b.Game.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"current", "previous"} {
		current = "league-" + key
		if err := b.leaguePanel(request(b, current, "alice"), key == "previous", expires); err != nil {
			t.Fatal(err)
		}
	}
	report := search.Report{Checked: b.Game.Now(), Results: []search.Result{
		{Title: "Umamusume: Pretty Derby", Excerpt: "Umamusume: Pretty Derby is a sports simulation game.", URL: "https://en.wikipedia.org/wiki/Umamusume:_Pretty_Derby", Provider: "Wikipedia EN"},
		{Title: "Umamusume: Pretty Derby Official Website", Excerpt: "Official website for Umamusume: Pretty Derby.", URL: "https://umamusume.com/", Provider: "Mwmbl"},
	}}
	current = "web-search"
	if err = replySources(request(b, current, "alice"), "Kết quả tìm kiếm", "Mở nguồn theo số bên dưới. Dùng `/ask-web` để hỏi Gemini về một trang.", report, true); err != nil {
		t.Fatal(err)
	}
	current = "ask-web"
	report.Results[0].Excerpt = "“sports simulation game”"
	report.Results[1].Excerpt = ""
	if err = replySources(request(b, current, "alice"), "Gemini · Tra cứu có nguồn", "Umamusume: Pretty Derby là trò chơi mô phỏng thể thao. **[1]**", report, true); err != nil {
		t.Fatal(err)
	}
	if path := os.Getenv("UMAGP_UI_PREVIEW"); path != "" {
		// One payload per line makes changes to individual cards reviewable.
		var raw bytes.Buffer
		raw.WriteString("{\n")
		for i, key := range slices.Sorted(maps.Keys(fixtures)) {
			if i > 0 {
				raw.WriteString(",\n")
			}
			fmt.Fprintf(&raw, "  %q: %s", key, fixtures[key])
		}
		raw.WriteString("\n}\n")
		if err = os.WriteFile(path, raw.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		t.Log("Wrote sanitized Discord payload fixtures:", path)
	}
}
