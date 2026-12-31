package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/game"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
)

func TestTeamMenuAndPrivatePanels(t *testing.T) {
	b := testBot(t)
	uid := "12345678901234567890"
	out := capturePanel(t, b)
	if err := b.command(request(b, "new", uid), "uma-team"); err != nil || !strings.Contains(out.embed.Description, "/uma-gacha") {
		t.Fatal(err, out.embed)
	}
	p := domain.NewProfile()
	p.Owned = append([]string{}, domain.Pool1[:11]...)
	p.Owned = append(p.Owned, strings.Repeat("🐴", 100)+"@everyone")
	seedRunner(t, b, uid, p)
	if err := b.command(request(b, "choose", uid), "uma-home"); err != nil {
		t.Fatal(err)
	}
	if err := b.component(choose(b, "team", uid, out.controls["team"].ID)); err != nil {
		t.Fatal(err)
	}
	if len(out.controls["pick"].Options) != 8 || out.controls["team"].Label != "Trang sau" {
		t.Fatal(out.controls)
	}
	if err := b.component(choose(b, "next", uid, out.controls["team"].ID)); err != nil || len(out.controls["pick"].Options) != 4 {
		t.Fatal(err, out.controls)
	}
	var selected [3]string
	for i := range 3 {
		menu := out.controls["pick"]
		id := menu.Options[0].Value
		for _, n := range p.Owned {
			if characterID(n) == id {
				selected[i] = n
			}
		}
		if i == 1 {
			if err := b.component(choose(b, "dup", uid, menu.ID, characterID(selected[0]))); err == nil {
				t.Fatal("duplicate selected")
			}
		}
		if err := b.component(choose(b, fmt.Sprintf("pick%d", i), uid, menu.ID, id)); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	if _, err := b.Game.Team(ctx, uid); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("draft saved before confirmation", err)
	}
	save := out.controls["save"].ID
	if save == "" || len(save) > 100 || strings.Contains(out.embed.Fields[0].Value, "@everyone") {
		t.Fatal(save, out.embed)
	}
	if err := b.component(choose(b, "intruder", "eve", save)); err == nil {
		t.Fatal("wrong owner")
	}
	if err := b.component(choose(b, "store", uid, save)); err != nil || !strings.Contains(out.embed.Description, "Đã lưu") {
		t.Fatal(err, out.embed)
	}
	team, err := b.Game.Team(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range selected {
		if team[i].Name != n {
			t.Fatal(i, n, team)
		}
	}
	if err := b.component(choose(b, "store", uid, save)); !errors.Is(err, domain.ErrDuplicate) {
		t.Fatal(err)
	}
	if err := b.component(choose(b, "league", uid, out.controls["league"].ID)); err != nil || !strings.Contains(out.embed.Fields[0].Value, "/uma-pvp") {
		t.Fatal(err, out.embed)
	}
	for _, group := range []string{"web", "league"} {
		if err := b.help(request(b, group, uid), group, 0, time.Now().Add(panelLifetime).Unix()); err != nil {
			t.Fatal(err)
		}
	}
}

func pvpRequest(b *Bot, id, user string) *Request {
	r := request(b, id, "alice")
	r.options["thanh_vien"] = strOption(user)
	r.I.Data = discordgo.ApplicationCommandInteractionData{Name: "uma-pvp", Resolved: &discordgo.ApplicationCommandInteractionDataResolved{Users: map[string]*discordgo.User{user: {ID: user, Bot: user == "bot"}}, Members: map[string]*discordgo.Member{user: {GuildID: "guild"}}}}
	return r
}

func setupTeams(t *testing.T, b *Bot) {
	t.Helper()
	for _, user := range []string{"alice", "bob"} {
		p := domain.NewProfile()
		p.Owned = domain.Pool1[:3]
		seedRunner(t, b, user, p)
		r := request(b, "team-"+user, user)
		for i, k := range []string{"nuoc_rut", "trung_binh", "duong_dai"} {
			r.options[k] = strOption(p.Owned[i])
		}
		if err := b.command(r, "uma-team"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPvPInvitationDiscordBoundaries(t *testing.T) {
	b := testBot(t)
	setupTeams(t, b)
	for _, user := range []string{"bot", "alice"} {
		if err := b.command(pvpRequest(b, "invalid", user), "uma-pvp"); err == nil {
			t.Fatal(user)
		}
	}
	if err := b.command(request(b, "missing", "alice"), "uma-pvp"); err == nil {
		t.Fatal("missing resolved member")
	}
	if err := b.command(pvpRequest(b, "invite", "bob"), "uma-pvp"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s, err := b.Store.Session(ctx, "invite")
	if err != nil || s.Message != "message" || s.State != "active" {
		t.Fatal(s, err)
	}
	const action = "pvp:invite:0"
	for _, r := range []*Request{click(b, "1", "bob", action, "wrong"), click(b, "2", "eve", action, "message"), click(b, "3", "alice", action, "message"), click(b, "4", "bob", "pvp:invite:2", "message"), click(b, "5", "bob", "pvp:invite:7", "message")} {
		if err = b.component(r); err == nil {
			t.Fatal("invalid click accepted", r.I.ID)
		}
	}
	r := click(b, "6", "bob", action, "message")
	r.I.GuildID = "elsewhere"
	if err = b.component(r); err == nil {
		t.Fatal("wrong guild accepted")
	}
	var edits int
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "/channels/") {
			edits++
			var response struct {
				Embeds   []*discordgo.MessageEmbed         `json:"embeds"`
				Rows     []json.RawMessage                 `json:"components"`
				Mentions *discordgo.MessageAllowedMentions `json:"allowed_mentions"`
			}
			if err := json.NewDecoder(req.Body).Decode(&response); err != nil || len(response.Embeds) != 1 || !strings.Contains(response.Embeds[0].Title, "Kết quả PvP") || len(response.Embeds[0].Fields) != 3 || response.Rows == nil || len(response.Rows) != 0 || len(response.Mentions.Parse) != 0 {
				t.Fatal("invalid result edit", err, response)
			}
		}
		return interactionHTTP(200, `{"id":"message"}`), nil
	})
	if err = b.component(click(b, "accept", "bob", action, "message")); err != nil || edits != 1 {
		t.Fatal(err, edits)
	}
	if err = b.component(click(b, "accept2", "bob", action, "message")); err == nil {
		t.Fatal("accepted twice")
	}
	out := capturePanel(t, b)
	if err = b.command(request(b, "board", "bob"), "uma-league"); err != nil || len(out.embed.Fields) != 2 || !strings.Contains(out.embed.Fields[1].Value, "<@alice>") {
		t.Fatal(err, out.embed)
	}
	prev := request(b, "prev", "bob")
	prev.options["tuan"] = strOption("trước")
	if err = b.command(prev, "uma-league"); err != nil || !strings.Contains(out.embed.Fields[0].Value, "Tuần trước") {
		t.Fatal(err, out.embed)
	}
}

func TestPvPExpiresAndDoesNotCreditOnDiscordFailure(t *testing.T) {
	b := testBot(t)
	setupTeams(t, b)
	ctx := context.Background()
	if err := b.command(pvpRequest(b, "pending", "bob"), "uma-pvp"); err != nil {
		t.Fatal(err)
	}
	s, err := b.Store.Session(ctx, "pending")
	if err != nil {
		t.Fatal(err)
	}
	s.Expires = time.Now().Add(-time.Second).Unix()
	if err = b.Store.SaveSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err = b.component(click(b, "late", "bob", "pvp:pending:0", "message")); err == nil {
		t.Fatal("accepted expired")
	}
	closed, err := b.finishSession(ctx, s.ID)
	if err != nil || closed.State != "closed" {
		t.Fatal(closed, err)
	}
	d, _ := store.Decode[game.Duel](closed.Payload)
	if e, links := duelMessage(closed, d); len(links) != 0 || !strings.Contains(e.Description, "hết hạn") {
		t.Fatal(e, links)
	}
	b.pruneCooldowns(time.Now().Add(time.Minute))
	b.Session.Client.Transport = fakeTransport(func(*http.Request) (*http.Response, error) { return interactionHTTP(403, `{"code":50013}`), nil })
	if err = b.command(pvpRequest(b, "failed", "bob"), "uma-pvp"); err == nil {
		t.Fatal("sent without permission")
	}
	if failed, err := b.Store.Session(ctx, "failed"); err != nil || failed.State != "cancelled" {
		t.Fatal(failed, err)
	}
	if board, err := b.Game.League(ctx, "guild", "alice", false); err != nil || len(board.Top) != 0 {
		t.Fatal(board, err)
	}
}

func TestPvPResultSurvivesFailedMessageEdit(t *testing.T) {
	b := testBot(t)
	setupTeams(t, b)
	if err := b.command(pvpRequest(b, "invite", "bob"), "uma-pvp"); err != nil {
		t.Fatal(err)
	}
	var edits, replies int
	b.Session.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "/channels/") {
			edits++
			return interactionHTTP(403, `{"code":50013}`), nil
		}
		replies++
		var reply struct{ Content string }
		if err := json.NewDecoder(req.Body).Decode(&reply); err != nil || !strings.Contains(reply.Content, "Dữ liệu đã lưu") || !strings.Contains(reply.Content, "/uma-league") {
			t.Fatal("missing recovery instructions", err, reply)
		}
		return interactionHTTP(200, `{"id":"receipt"}`), nil
	})
	accept := func(id string) error { return b.component(click(b, id, "bob", "pvp:invite:0", "message")) }
	if err := accept("first"); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(accept("first"), domain.ErrDuplicate) || accept("another-click") == nil || edits != 1 || replies != 1 || b.Failures.Load() != 1 {
		t.Fatal("failed edit caused a replay", edits, replies, b.Failures.Load())
	}
	ctx := context.Background()
	s, err := b.Store.Session(ctx, "invite")
	if err != nil || s.State != "completed" {
		t.Fatal(s.State, err)
	}
	d, err := store.Decode[game.Duel](s.Payload)
	if err != nil {
		t.Fatal(err)
	}
	for side, id := range []string{"alice", "bob"} {
		l, err := b.Game.League(ctx, "guild", id, false)
		if err != nil || len(l.Top) != 2 || len(l.Recent) != 1 || l.Recent[0].Won != d.Wins[side] || l.Recent[0].Lost != d.Wins[1-side] || l.Personal.Won+l.Personal.Drawn+l.Personal.Lost != 1 {
			t.Fatal("persisted league result did not match the race", l, err)
		}
	}
}
