package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func assertPanelComponentIDsUnique(t *testing.T, components []json.RawMessage) {
	t.Helper()
	ids := map[string]bool{}
	var visit func([]json.RawMessage)
	visit = func(items []json.RawMessage) {
		for _, raw := range items {
			var component struct {
				CustomID   string            `json:"custom_id"`
				Components []json.RawMessage `json:"components"`
			}
			if err := json.Unmarshal(raw, &component); err != nil {
				t.Fatal(err)
			}
			if component.CustomID != "" {
				if ids[component.CustomID] {
					t.Errorf("duplicate component custom_id, including disabled controls: %s", component.CustomID)
				}
				ids[component.CustomID] = true
			}
			visit(component.Components)
		}
	}
	visit(components)
}

func TestPanelComponentIDsUnique(t *testing.T) {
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
	playCommands := 0
	for _, d := range Definitions() {
		if helpGroup(d) == "play" {
			playCommands++
		}
	}
	_, _, _, helpPages := pageRange(playCommands, 0)
	for _, tc := range []struct {
		name, view, filter string
		page               int
		fromHome           bool
	}{
		{"collection-first", "collection", "all", 0, false},
		{"collection-second", "collection", "all", 1, false},
		{"collection-last", "collection", "all", 3, false},
		{"help-start", "help", "start", 0, false},
		{"help-first", "help", "play", 0, false},
		{"help-second", "help", "play", 1, false},
		{"help-last", "help", "play", helpPages - 1, false},
		{"home-collection", "collection", "all", 0, true},
		{"home-help", "help", "start", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edits := 0
			b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
				var payload struct {
					Components []json.RawMessage `json:"components"`
				}
				if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				assertPanelComponentIDsUnique(t, payload.Components)
				edits++
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
			})
			r := request(b, tc.name, "alice")
			var err error
			if tc.fromHome {
				err = b.component(click(b, tc.name, "alice", panelID("alice", tc.view, tc.page, tc.filter, expires), "message"))
			} else if tc.view == "collection" {
				err = b.collectionList(r, tc.filter, tc.page, expires)
			} else {
				err = b.help(r, tc.filter, tc.page, expires)
			}
			if err != nil || edits != 1 {
				t.Fatal("panel did not render once", edits, err)
			}
		})
	}
}

func TestPanelErrorReplySurvivesDatabaseFailure(t *testing.T) {
	for _, databaseAvailable := range []bool{false, true} {
		t.Run(fmt.Sprint("database-available-", databaseAvailable), func(t *testing.T) {
			b := testBot(t)
			if !databaseAvailable {
				if err := b.Store.DB.Close(); err != nil {
					t.Fatal(err)
				}
			}
			var payload struct {
				Content    string                    `json:"content"`
				Embeds     []*discordgo.MessageEmbed `json:"embeds"`
				Components []json.RawMessage         `json:"components"`
			}
			edits := 0
			b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodPatch {
					if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
						t.Fatal(err)
					}
					edits++
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
			})
			r := click(b, "panel-error", "alice", panelID("alice", "collection", 0, "invalid", time.Now().Add(panelLifetime).Unix()), "message")
			r.I.User = r.User
			b.handle(b.Session, r.I)
			if edits != 1 {
				t.Fatalf("expected one error response edit; got %d", edits)
			}
			if databaseAvailable {
				if len(payload.Embeds) != 1 || len(payload.Components) == 0 || !strings.Contains(payload.Embeds[0].Description, "Chưa hoàn tất:") {
					t.Fatal("home recovery response changed", payload)
				}
			} else if !strings.Contains(payload.Content, "/uma-home") || !strings.Contains(payload.Content, "Chưa hoàn tất:") || len(payload.Embeds) != 0 || len(payload.Components) != 0 {
				t.Fatal("missing database-independent error and recovery instructions", payload)
			}
		})
	}
}

func TestPanelSelectMenusResetPagination(t *testing.T) {
	for _, view := range []string{"collection", "help"} {
		t.Run(view, func(t *testing.T) {
			b := testBot(t)
			if err := b.Store.Transact(context.Background(), "", func(tx *store.Tx) error {
				p := domain.NewProfile()
				for n := 0; n < 25; n++ {
					p.Owned = append(p.Owned, fmt.Sprintf("Character %02d", n))
				}
				p.Favorites = p.Owned[:2]
				return tx.SaveUser("alice", p)
			}); err != nil {
				t.Fatal(err)
			}
			var payload struct {
				Embeds     []*discordgo.MessageEmbed `json:"embeds"`
				Components []struct {
					Components []struct {
						CustomID string                       `json:"custom_id"`
						Options  []discordgo.SelectMenuOption `json:"options"`
					} `json:"components"`
				} `json:"components"`
			}
			b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
				if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"message"}`))}, nil
			})
			expires := time.Now().Add(panelLifetime).Unix()
			r := request(b, "before-filter", "alice")
			var err error
			target := "favorite"
			if view == "collection" {
				err = b.collectionList(r, "all", 2, expires)
			} else {
				err = b.help(r, "play", 2, expires)
				target = "lookup"
			}
			if err != nil {
				t.Fatal(err)
			}
			menuID := payload.Components[0].Components[0].CustomID
			r = click(b, "after-filter", "alice", menuID, "message")
			r.I.Data = discordgo.MessageComponentInteractionData{CustomID: menuID, ComponentType: discordgo.SelectMenuComponent, Values: []string{target}}
			if err := b.component(r); err != nil {
				t.Fatal(err)
			}
			if len(payload.Embeds) != 1 || !strings.Contains(payload.Embeds[0].Footer.Text, "Trang 1/") {
				t.Fatal("filter did not reset pagination", payload)
			}
			selected := ""
			for _, option := range payload.Components[0].Components[0].Options {
				if option.Default {
					selected = option.Value
				}
			}
			if selected != target {
				t.Fatal("menu dispatch did not select requested filter", selected, target)
			}
		})
	}
}
