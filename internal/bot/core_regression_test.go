package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

// TestCorePanelOwnershipRejected verifies a panel button click from a member
// other than the owner is rejected before any state change.
func TestCorePanelOwnershipRejected(t *testing.T) {
	b := testBot(t)
	expires := time.Now().Add(panelLifetime).Unix()
	custom := panelID("alice", "home", 0, "all", expires)
	r := click(b, "panel-bob", "bob", custom, "message")
	r.I.User = r.User
	err := b.component(r)
	if err == nil {
		t.Fatal("expected ownership rejection")
	}
	if !strings.Contains(err.Error(), "thành viên khác") {
		t.Fatalf("unexpected rejection message: %v", err)
	}
}

// TestCorePanelExpiredRejected verifies an expired panel custom ID is rejected.
func TestCorePanelExpiredRejected(t *testing.T) {
	b := testBot(t)
	expired := time.Now().Add(-time.Minute).Unix()
	custom := panelID("alice", "home", 0, "all", expired)
	r := click(b, "panel-expired", "alice", custom, "message")
	r.I.User = r.User
	if err := b.component(r); err == nil {
		t.Fatal("expected expiry rejection")
	}
}

// TestCorePanelFutureExpiryRejected verifies a panel whose expiry is too far in
// the future is rejected by validation.
func TestCorePanelFutureExpiryRejected(t *testing.T) {
	b := testBot(t)
	tooFar := time.Now().Add(panelLifetime + time.Hour).Unix()
	custom := panelID("alice", "home", 0, "all", tooFar)
	r := click(b, "panel-future", "alice", custom, "message")
	r.I.User = r.User
	if err := b.component(r); err == nil {
		t.Fatal("expected future-expiry rejection")
	}
}

// TestCoreSlashCommandAck verifies a slash command is acknowledged with a
// deferred callback before the handler runs.
func TestCoreSlashCommandAck(t *testing.T) {
	b := testBot(t)
	var methods []string
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		methods = append(methods, req.Method)
		io.ReadAll(req.Body)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
	})
	b.handle(b.Session, slashCommand(b, "bot-health", "token"))
	if len(methods) == 0 || methods[0] != http.MethodPost {
		t.Fatalf("expected initial callback POST, got %v", methods)
	}
}

// TestCoreComponentAck verifies a component click is acknowledged before the
// component handler runs.
func TestCoreComponentAck(t *testing.T) {
	b := testBot(t)
	expires := time.Now().Add(panelLifetime).Unix()
	var posts int
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost {
			posts++
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
	})
	custom := panelID("alice", "home", 0, "all", expires)
	r := click(b, "panel-ack", "alice", custom, "message")
	r.I.User = r.User
	b.handle(b.Session, r.I)
	if posts == 0 {
		t.Fatal("expected an acknowledgement POST for component click")
	}
}

// TestCoreValidatePanelRejectsNonBotMessage verifies validatePanel rejects
// components not on a bot message.
func TestCoreValidatePanelRejectsNonBotMessage(t *testing.T) {
	b := testBot(t)
	expires := time.Now().Add(panelLifetime).Unix()
	custom := panelID("alice", "home", 0, "all", expires)
	i := &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID:        "x",
		AppID:     "a",
		Token:     "t",
		GuildID:   "g",
		ChannelID: "c",
		Type:      discordgo.InteractionMessageComponent,
		Data:      discordgo.MessageComponentInteractionData{CustomID: custom},
		Message:   &discordgo.Message{ID: "m", Author: &discordgo.User{ID: "someone-else"}},
		Member:    &discordgo.Member{User: &discordgo.User{ID: "alice"}},
	}}
	if err := b.validatePanel(i, "alice"); err == nil {
		t.Fatal("expected rejection for non-bot message")
	}
}

// TestCoreDefinitionsPreserved verifies the command registry size and feature
// contract are unchanged.
func TestCoreDefinitionsPreserved(t *testing.T) {
	defs := Definitions()
	if len(defs) != 40+NewFeatureCount {
		t.Fatalf("expected %d commands, got %d", 40+NewFeatureCount, len(defs))
	}
	features := map[int]bool{}
	for _, d := range defs {
		if d.Feature > 0 {
			features[d.Feature] = true
		}
	}
	if len(features) != NewFeatureCount {
		t.Fatalf("expected %d features, got %d", NewFeatureCount, len(features))
	}
}

// TestCoreCloseDoesNotDeadlockWithInflightHandler verifies shutdown waits for
// in-flight handlers and returns without deadlocking.
func TestCoreCloseDoesNotDeadlockWithInflightHandler(t *testing.T) {
	b := testBot(t)
	var wg sync.WaitGroup
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		select {
		case <-time.After(30 * time.Millisecond):
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
		}
	})
	started := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		close(started)
		b.handle(b.Session, slashCommand(b, "daily", "token"))
	}()
	<-started
	done := make(chan error, 1)
	go func() { done <- b.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close deadlocked with in-flight handler")
	}
	wg.Wait()
}

// TestCoreRateLimitSanitizesSecrets verifies safeMessage redacts token-bearing
// URLs from network errors.
func TestCoreRateLimitSanitizesSecrets(t *testing.T) {
	err := &url.Error{Op: "POST", URL: "https://discord.com/api/webhooks/secret-token", Err: errors.New("network down")}
	if got := safeMessage(err); strings.Contains(got, "secret-token") || strings.Contains(got, "discord.com") {
		t.Fatal("secret URL exposed in safeMessage")
	}
}

// TestCorePagerNavigation verifies clicking a panel pager button advances the
// rendered page and the next render reflects it.
func TestCorePagerNavigation(t *testing.T) {
	b := testBot(t)
	if err := b.Store.Transact(context.Background(), "", func(tx *store.Tx) error {
		p := domain.NewProfile()
		for n := 0; n < 25; n++ {
			p.Owned = append(p.Owned, fmt.Sprintf("Character %02d", n))
		}
		return tx.SaveUser("alice", p)
	}); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(panelLifetime).Unix()
	var footers []string
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		var payload struct {
			Embeds []*discordgo.MessageEmbed `json:"embeds"`
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if len(payload.Embeds) == 1 && payload.Embeds[0].Footer != nil {
			footers = append(footers, payload.Embeds[0].Footer.Text)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
	})
	r := request(b, "pager-page0", "alice")
	if err := b.collectionList(r, "all", 0, expires); err != nil {
		t.Fatal(err)
	}
	if len(footers) != 1 || !strings.Contains(footers[0], "Trang 1/") {
		t.Fatalf("first render footer=%q", footers)
	}
	footers = nil
	custom := panelID("alice", "collection", 1, "all", expires)
	click := click(b, "pager-page1", "alice", custom, "message")
	click.I.User = click.User
	b.handle(b.Session, click.I)
	if len(footers) != 1 || !strings.Contains(footers[0], "Trang 2/") {
		t.Fatalf("pager click footer=%q (expected page 2)", footers)
	}
}
