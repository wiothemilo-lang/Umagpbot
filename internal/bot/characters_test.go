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
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

type panelControl struct {
	ID       string                       `json:"custom_id"`
	Disabled bool                         `json:"disabled"`
	Label    string                       `json:"label"`
	Options  []discordgo.SelectMenuOption `json:"options"`
}

type panelCapture struct {
	embed    *discordgo.MessageEmbed
	controls map[string]panelControl
	callback discordgo.InteractionResponse
}

func capturePanel(t *testing.T, b *Bot) *panelCapture {
	t.Helper()
	var result panelCapture
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost {
			result.callback = discordgo.InteractionResponse{}
			if err := json.NewDecoder(req.Body).Decode(&result.callback); err != nil {
				t.Fatal(err)
			}
			return interactionHTTP(204, ""), nil
		}
		var payload struct {
			Embeds   []*discordgo.MessageEmbed         `json:"embeds"`
			Rows     []json.RawMessage                 `json:"components"`
			Mentions *discordgo.MessageAllowedMentions `json:"allowed_mentions"`
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if len(payload.Embeds) != 1 || len(payload.Rows) > 5 || payload.Mentions == nil || len(payload.Mentions.Parse) > 0 {
			t.Fatal("invalid panel", payload)
		}
		result.embed = payload.Embeds[0]
		result.controls = map[string]panelControl{}
		assertPanelComponentIDsUnique(t, payload.Rows)
		for _, raw := range payload.Rows {
			var row struct {
				Items []panelControl `json:"components"`
			}
			if err := json.Unmarshal(raw, &row); err != nil || len(row.Items) < 1 || len(row.Items) > 5 {
				t.Fatal(err, string(raw))
			}
			for _, c := range row.Items {
				p, err := parsePanel(c.ID)
				if err != nil || len(c.ID) > 100 || len(c.Options) > 25 || len(c.Options) > 0 && len(row.Items) != 1 || domain.ClipUTF16(c.Label, 80) != c.Label {
					t.Fatal(c, err)
				}
				seen := map[string]bool{}
				for _, o := range c.Options {
					if seen[o.Value] || o.Value == "" || len(o.Value) > 100 || o.Label == "" || domain.ClipUTF16(o.Label, 100) != o.Label || domain.ClipUTF16(o.Description, 100) != o.Description {
						t.Fatal(o)
					}
					seen[o.Value] = true
				}
				result.controls[p.view] = c
			}
		}
		return interactionHTTP(200, `{"id":"message"}`), nil
	})
	return &result
}

func choose(b *Bot, key, uid, custom string, values ...string) *Request {
	r := click(b, key, uid, custom, "message")
	r.I.User = r.User
	if len(values) > 0 {
		r.I.Data = discordgo.MessageComponentInteractionData{CustomID: custom, ComponentType: discordgo.SelectMenuComponent, Values: values}
	}
	return r
}

func seedRunner(t *testing.T, b *Bot, uid string, p domain.Profile) {
	t.Helper()
	if err := b.Store.Transact(context.Background(), "", func(tx *store.Tx) error { return tx.SaveUser(uid, p) }); err != nil {
		t.Fatal(err)
	}
}

func TestCharacterButtonsUseShownLevelNameAndDay(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	uid := "12345678901234567890"
	now := time.Date(2026, 12, 31, 23, 59, 59, 0, domain.VN)
	b.Game.Now = func() time.Time { return now }
	name := "Runner:.@everyone*" + strings.Repeat("🏇", 80)
	p := domain.NewProfile()
	p.Owned = []string{name}
	p.Shards[name] = 90
	p.Training[name] = 16
	seedRunner(t, b, uid, p)
	out := capturePanel(t, b)
	if err := b.command(request(b, "preview", uid), "uma-upgrade"); err != nil {
		t.Fatal(err)
	}
	menu := out.controls["runner"]
	if len(menu.Options) != 1 || menu.Options[0].Value != characterID(name) {
		t.Fatal(menu)
	}
	// A later Scout has changed the menu order before the older menu is used.
	p.Owned = []string{"A", name}
	seedRunner(t, b, uid, p)
	b.handle(b.Session, choose(b, "select", uid, menu.ID, menu.Options[0].Value).I)
	if out.callback.Type != discordgo.InteractionResponseDeferredMessageUpdate || !strings.Contains(out.embed.Title, "3★ Runner") || strings.Contains(out.embed.Title, "@everyone") {
		t.Fatal(out.embed, out.callback)
	}
	up := out.controls["raise"]
	if up.Disabled || up.Label != "Nâng 4★ · 30 mảnh" || out.controls["practice"].ID != "" {
		t.Fatal(out.controls)
	}
	if err := b.component(choose(b, "intruder", "someone", up.ID)); err == nil {
		t.Fatal("another user spent shards")
	}
	if err := b.component(choose(b, "focus", uid, out.controls["focus"].ID, "Stamina")); err != nil {
		t.Fatal(err)
	}
	training := out.controls["practice"]
	if training.Label != "Tập Stamina · 100 Carats" || len(out.controls["focus"].Options) != 5 {
		t.Fatal(out.controls)
	}
	before, err := b.Store.User(ctx, uid)
	if err != nil || before.Carats != 15000 || before.Shards[name] != 90 || before.LastTrain != "" {
		t.Fatal(before, err)
	}
	if err := b.component(choose(b, "upgrade", uid, up.ID)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.embed.Description, "Đã nâng 3★ → 4★") || out.controls["raise"].Label != "Nâng 5★ · 60 mảnh" {
		t.Fatal(out.embed, out.controls)
	}
	if err := b.component(choose(b, "upgrade", uid, up.ID)); !errors.Is(err, domain.ErrDuplicate) {
		t.Fatal(err)
	}
	if err := b.component(choose(b, "again", uid, up.ID)); err == nil {
		t.Fatal("stale preview upgraded twice")
	}
	now = now.Add(time.Second)
	if err := b.component(choose(b, "stale", uid, training.ID)); err == nil {
		t.Fatal("previous day's training charged")
	}
	if err := b.component(choose(b, "new-focus", uid, out.controls["focus"].ID, "Stamina")); err != nil {
		t.Fatal(err)
	}
	training = out.controls["practice"]
	if err := b.component(choose(b, "charge", uid, training.ID)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.embed.Description, "Stamina +") || out.controls["focus"].ID != "" || out.controls["practice"].ID != "" {
		t.Fatal(out.embed, out.controls)
	}
	if err := b.component(choose(b, "repeat", uid, training.ID)); err == nil {
		t.Fatal("second training accepted")
	}
	got, err := b.Store.User(ctx, uid)
	if err != nil || got.Carats != 14900 || got.Stars(name) != 4 || got.Shards[name] != 60 || got.Training["A"] != 0 || got.Attributes[name]["Stamina"] <= before.Attributes[name]["Stamina"] || got.LastTrain != "2027-01-01" {
		t.Fatal(got, err)
	}
	if err := b.component(choose(b, "max", uid, out.controls["raise"].ID)); err != nil {
		t.Fatal(err)
	}
	if out.controls["raise"].ID != "" || !strings.Contains(out.embed.Title, "5★") {
		t.Fatal(out.controls, out.embed)
	}
	if err := b.component(choose(b, "back", uid, out.controls["collection"].ID)); err != nil || out.controls["runner"].ID != "" || !strings.Contains(out.embed.Title, "đủ mảnh") {
		t.Fatal(err, out.embed)
	}
}

func TestCharacterCommandsFiltersAndPrivateReplies(t *testing.T) {
	b := testBot(t)
	out := capturePanel(t, b)
	p := domain.NewProfile()
	a, beta, c := domain.Pool1[0], domain.Pool2[0], domain.Pool3[0]
	p.Owned = []string{a, beta, c}
	p.StarLevels[a], p.StarLevels[beta] = 5, 4
	p.Shards[a], p.Shards[beta], p.Shards[c] = 60, 59, 30
	p.Pity = 59
	seedRunner(t, b, "alice", p)
	for filter, want := range map[string][]string{"1": {}, "2": {}, "3": {c}, "4": {beta}, "5": {a}, "upgrade": {c}, "shards": {beta, a, c}} {
		names, err := collectionNames(p, filter)
		if err != nil || !slices.Equal(names, want) {
			t.Fatal(filter, names, err)
		}
	}
	for _, cmd := range []string{"uma-pity", "uma-shards", "uma-upgrade", "uma-stats"} {
		b.handle(b.Session, slashCommand(b, cmd, "panel-test"))
		if out.callback.Type != discordgo.InteractionResponseDeferredChannelMessageWithSource || out.callback.Data == nil || out.callback.Data.Flags&discordgo.MessageFlagsEphemeral == 0 {
			t.Fatal(cmd, out.callback)
		}
		switch cmd {
		case "uma-pity":
			if !strings.Contains(out.embed.Description, "Lượt tiếp theo") {
				t.Fatal(out.embed)
			}
		case "uma-upgrade":
			if len(out.controls["runner"].Options) != 1 {
				t.Fatal(out.controls)
			}
		case "uma-shards":
			if len(out.controls["runner"].Options) != 3 {
				t.Fatal(out.controls)
			}
		case "uma-stats":
			if !strings.Contains(out.embed.Description, "4★: 1 • 5★: 1") {
				t.Fatal(out.embed)
			}
		}
	}
	for _, cmd := range []string{"uma-shards", "uma-upgrade", "uma-stats"} {
		r := request(b, cmd, "alice")
		r.options["ten_nhan_vat"] = strOption("gold ship")
		if err := b.command(r, cmd); err != nil || !out.controls["raise"].Disabled || !strings.Contains(out.embed.Fields[0].Value, "Còn thiếu 1.") {
			t.Fatal(cmd, err, out.embed)
		}
		r.options["ten_nhan_vat"] = strOption("absent")
		if err := b.command(r, cmd); err == nil {
			t.Fatal("unowned runner")
		}
	}
	r := request(b, "focused", "alice")
	r.options["ten_nhan_vat"] = strOption(c)
	r.options["chi_so"] = strOption("Wisdom")
	if err := b.command(r, "uma-train"); err != nil || !strings.Contains(out.embed.Description, "Wisdom +") {
		t.Fatal(err, out.embed)
	}
	if err := b.command(request(b, "new", "bob"), "uma-pity"); err != nil || !strings.Contains(out.embed.Description, "60 lượt") {
		t.Fatal(err, out.embed)
	}
}

func TestMalformedCharacterControlsCannotSpend(t *testing.T) {
	b := testBot(t)
	p := domain.NewProfile()
	p.Owned = []string{"Runner"}
	p.Shards["Runner"] = 100
	seedRunner(t, b, "alice", p)
	expires := time.Now().Add(panelLifetime).Unix()
	key := "favorite." + characterID("Runner")
	for i, tc := range []struct {
		view, data string
		values     []string
	}{
		{"runner", "all", nil}, {"runner", "invalid", []string{characterID("Runner")}},
		{"focus", key, []string{"Power", "Speed"}}, {"focus", key, []string{"Other"}},
		{"practice", key + ".Speed.", nil}, {"practice", key + ".Speed", nil},
		{"raise", key + ".3", []string{"extra"}}, {"raise", key + ".0", nil}, {"raise", key + ".5", nil},
		{"raise", "all." + characterID("missing") + ".3", nil}, {"raise", "other." + characterID("Runner") + ".3", nil},
	} {
		if err := b.component(choose(b, fmt.Sprint(i), "alice", panelID("alice", tc.view, 10000, tc.data, expires), tc.values...)); err == nil {
			t.Fatal(tc)
		}
	}
	if err := b.component(choose(b, "expired", "alice", panelID("alice", "raise", 0, key+".3", time.Now().Unix()-1))); err == nil {
		t.Fatal("expired upgrade")
	}
	got, err := b.Store.User(context.Background(), "alice")
	if err != nil || !reflect.DeepEqual(got, p) {
		t.Fatal(got, err)
	}
	out := capturePanel(t, b)
	p.Carats = 99
	if err := b.characterCard(request(b, "low", "12345678901234567890"), p, "Runner", characterView{filter: "favorite", page: 10000, expires: expires}); err != nil || out.controls["focus"].ID != "" {
		t.Fatal(err, out.controls)
	}
	p.Carats = 100
	if err := b.characterCard(request(b, "limit", "12345678901234567890"), p, "Runner", characterView{filter: "favorite", page: 10000, expires: expires, focus: "Stamina"}); err != nil || out.controls["practice"].ID == "" {
		t.Fatal(err, out.controls)
	}
}

func TestScoutHistoryAndExportUseCommittedProgression(t *testing.T) {
	b := testBot(t)
	p := domain.NewProfile()
	p.Owned = slices.Clone(domain.Pool3)
	p.Pity = 59
	seedRunner(t, b, "alice", p)
	b.Remote.HTTP.Transport = fakeTransport(func(*http.Request) (*http.Response, error) { return interactionHTTP(200, `[]`), nil })
	var payload []byte
	b.Session.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		var err error
		payload, err = io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		return interactionHTTP(200, `{"id":"message"}`), nil
	})
	r := request(b, "pull", "alice")
	r.options["so_luot"] = &discordgo.ApplicationCommandInteractionDataOption{Value: int64(1)}
	if err := b.command(r, "uma-gacha"); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"gacha_result.png", "+10 mảnh", "Bảo đảm 3★", "60 lượt"} {
		if !bytes.Contains(payload, []byte(s)) {
			t.Fatal("missing Scout result:", s)
		}
	}
	if err := b.command(request(b, "history", "alice"), "uma-pulls"); err != nil || !bytes.Contains(payload, []byte("+10 mảnh • Bảo đảm 3★")) {
		t.Fatal(err, string(payload))
	}
	if err := b.command(request(b, "export", "alice"), "my-data"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"progression":`, `"pity": 0`, `"shards": 10`, `"guaranteed": true`, `"carats": 14850`} {
		if !bytes.Contains(payload, []byte(key)) {
			t.Fatal("missing export key:", key)
		}
	}
	if _, err := b.Store.DB.Exec(`INSERT INTO pulls(user_id,payload,at) VALUES ('alice','bad-row',1)`); err != nil {
		t.Fatal(err)
	}
	if err := b.command(request(b, "old-history", "alice"), "uma-pulls"); err != nil || !bytes.Contains(payload, []byte("Không đọc được dữ liệu cũ")) || !bytes.Contains(payload, []byte("+10 mảnh")) {
		t.Fatal(err)
	}
	if err := b.command(request(b, "old-export", "alice"), "my-data"); err != nil || bytes.Contains(payload, []byte("bad-row")) || !bytes.Contains(payload, []byte(`"carats": 14850`)) {
		t.Fatal(err)
	}
	if history, err := b.Store.PullHistory(r.Ctx, "alice"); err != nil || string(history[0]) != "bad-row" {
		t.Fatal("raw history changed", err)
	}
}

func TestStartupDiagnosticsReadSettingsWithoutIdentifiers(t *testing.T) {
	b := testBot(t)
	ctx := context.Background()
	b.Config.PingRole = "private-fallback"
	seedRunner(t, b, "private-user", domain.NewProfile())
	for k, v := range map[string]any{"news_channel_id": "private-news", "ping_role_id": "", "auto_thread": false, "auto_digest": true, "digest_hour": 20, "auto_birthday": true} {
		if err := b.Store.Set(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&out, nil))
	b.logStartupState(ctx, logger)
	if strings.Contains(out.String(), "private-") || !strings.Contains(out.String(), "profiles=1 news_channel_set=true ping=false thread=false digest=true hour_vn=20 birthday=true") {
		t.Fatal(out.String())
	}
	out.Reset()
	if err := b.Store.Set(ctx, "digest_hour", "private-wrong"); err != nil {
		t.Fatal(err)
	}
	b.logStartupState(ctx, logger)
	if strings.Contains(out.String(), "private-") || !strings.Contains(out.String(), "settings unavailable") {
		t.Fatal(out.String())
	}
}
