package validation_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wiothemilo-lang/Umagpbot/internal/bot"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
	"github.com/wiothemilo-lang/Umagpbot/internal/validation"
)

func TestLegacyCommandContract(t *testing.T) {
	raw, err := json.Marshal(bot.Definitions())
	if err != nil {
		t.Fatal(err)
	}
	result, err := validation.CheckCommands(raw)
	if err != nil || result.OriginalCommands != 40 || result.NewCommands != bot.NewFeatureCount {
		t.Fatal(result, err)
	}
	if err = validation.VerifyLegacySource([]byte("changed source")); err == nil {
		t.Fatal("accepted a different source blob")
	}
}

func TestMigrationRejectsMutations(t *testing.T) {
	const users = `{"101":{"carats":12345,"owned_chars":["Gold Ship"],"bookmarks":[]}}`
	const news = `{"initialized":true,"seen":["id1"],"recent_texts":["first","second","first"],"likes":{"message":["101"]},"archive":[{"title":"A","url":"https://example.com/a"},{"title":"B","url":"https://example.com/b"}],"settings":{"news_channel_id":9007199254740993}}`
	for _, scenario := range []struct {
		name, query, sourceFile, source string
	}{
		{name: "extra-seen", query: `INSERT INTO news(id,payload,state,at) VALUES('extra','{}','seen',0)`},
		{name: "missing-seen", query: `DELETE FROM news WHERE state='seen'`},
		{name: "missing-like", query: `DELETE FROM likes`},
		{name: "changed-archive", query: `UPDATE news SET payload=json_set(payload,'$.title','changed') WHERE state='archive'`},
		{name: "changed-recent-order", query: `UPDATE recent SET text=CASE text WHEN 'first' THEN 'second' ELSE 'first' END`},
		{name: "missing-recent-duplicate", query: `DELETE FROM recent WHERE id=(SELECT MAX(id) FROM recent)`},
		{name: "missing-profile-field", query: `UPDATE users SET profile=json_remove(profile,'$.owned_chars')`},
		{name: "malformed-database-json", query: `UPDATE users SET profile='not JSON'`},
		{name: "null-news", sourceFile: "seen_news.json", source: `null`},
		{name: "trailing-json", sourceFile: "seen_news.json", source: news + `{}`},
		{name: "null-users", sourceFile: "user_data.json", source: `null`},
		{name: "null-profile", sourceFile: "user_data.json", source: `{"101":null}`},
		{name: "reused-archive-row", sourceFile: "seen_news.json", source: strings.Replace(news, `{"title":"B","url":"https://example.com/b"}`, `{"title":"A","url":"https://example.com/a"}`, 1)},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			for name, raw := range map[string]string{"user_data.json": users, "seen_news.json": news} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(raw), 0600); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(dir, "migration.db")
			s, err := store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err = s.ImportLegacy(ctx, filepath.Join(dir, "user_data.json"), filepath.Join(dir, "seen_news.json")); err != nil {
				t.Fatal(err)
			}
			if _, err = validation.VerifyMigration(ctx, dir, path); err != nil {
				t.Fatal("valid fixture failed", err)
			}
			if scenario.query != "" {
				if _, err = s.DB.Exec(scenario.query); err != nil {
					t.Fatal(err)
				}
			}
			if scenario.sourceFile != "" {
				if err = os.WriteFile(filepath.Join(dir, scenario.sourceFile), []byte(scenario.source), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = validation.VerifyMigration(ctx, dir, path); err == nil {
				t.Fatal("altered migration accepted")
			}
		})
	}
}

func TestCommandContractRejectsChanges(t *testing.T) {
	for _, scenario := range []string{"missing", "duplicate", "option", "choices", "permission", "feature", "invalid-json"} {
		t.Run(scenario, func(t *testing.T) {
			defs := bot.Definitions()
			switch scenario {
			case "missing":
				defs = defs[1:]
			case "duplicate":
				defs[1] = defs[0]
			case "option":
				defs[0].Command.Options[0].Required = false
			case "choices":
				for _, d := range defs {
					if d.Command.Name == "uma-gacha" {
						d.Command.Options[0].Choices[0].Value = 2
					}
				}
			case "permission":
				for _, d := range defs {
					if d.Admin {
						d.Command.DefaultMemberPermissions = nil
						break
					}
				}
			case "feature":
				for i := range defs {
					if defs[i].Feature == 30 {
						defs[i].Feature = 29
					}
				}
			}
			raw, err := json.Marshal(defs)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "invalid-json" {
				raw = []byte("invalid")
			}
			if _, err = validation.CheckCommands(raw); err == nil {
				t.Fatal("accepted altered command registry")
			}
		})
	}
}

func TestMigrationVerifier(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	users := []byte(`{"101":{"carats":12345,"owned_chars":["Gold Ship"],"bookmarks":[]}}`)
	news := []byte(`{"initialized":true,"seen":["id1"],"recent_texts":["old"],"likes":{"message":["101"]},"archive":[{"title":"Tiếng Việt","url":"https://example.com/news"}],"settings":{"news_channel_id":9007199254740993}}`)
	for name, raw := range map[string][]byte{"user_data.json": users, "seen_news.json": news} {
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "migration.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.ImportLegacy(ctx, filepath.Join(dir, "user_data.json"), filepath.Join(dir, "seen_news.json")); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		result, err := validation.VerifyMigration(ctx, dir, path)
		if err != nil || result.Profiles != 1 || result.Archive != 1 || result.Seen != 1 || result.Likes != 1 {
			t.Fatal(result, err)
		}
	}
	check()
	// The verifier must not change the database or silently create a missing one.
	if _, err = validation.VerifyMigration(ctx, dir, filepath.Join(dir, "missing.db")); err == nil {
		t.Fatal("missing database accepted")
	}
	if _, err = os.Stat(filepath.Join(dir, "missing.db")); !os.IsNotExist(err) {
		t.Fatal("verifier created database")
	}
	if _, err = s.DB.Exec("UPDATE settings SET value='9007199254740992' WHERE key='news_channel_id'"); err != nil {
		t.Fatal(err)
	}
	if _, err = validation.VerifyMigration(ctx, dir, path); err == nil {
		t.Fatal("lost integer precision was not detected")
	}
	if _, err = s.DB.Exec("UPDATE settings SET value='9007199254740993' WHERE key='news_channel_id'"); err != nil {
		t.Fatal(err)
	}
	check()
	if _, err = s.DB.Exec("UPDATE users SET profile=json_set(profile,'$.carats',1)"); err != nil {
		t.Fatal(err)
	}
	if _, err = validation.VerifyMigration(ctx, dir, path); err == nil {
		t.Fatal("changed profile was not detected")
	}
	got, err := os.ReadFile(filepath.Join(dir, "user_data.json"))
	if err != nil || string(got) != string(users) {
		t.Fatal("source JSON changed", err)
	}
}
