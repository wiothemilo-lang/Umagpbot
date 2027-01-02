package config

import "testing"

func TestLoad(t *testing.T) {
	t.Setenv("POLL_MINUTES", "10")
	t.Setenv("MAX_POSTS_PER_CYCLE", "3")
	t.Setenv("IMAGE_WORKERS", "2")
	t.Setenv("AI_WORKERS", "2")
	t.Setenv("GUILD_ID", "123456789012345678")
	cfg, err := Load()
	if err != nil || cfg.ImageWorkers != 2 {
		t.Fatal(cfg, err)
	}
	t.Setenv("POLL_MINUTES", "0")
	if _, err = Load(); err == nil {
		t.Fatal("invalid polling period accepted")
	}
}

func TestLimits(t *testing.T) {
	for _, key := range []string{"BACKUP_KEEP", "AI_USER_HOURLY_LIMIT"} {
		t.Setenv(key, "0")
		if _, err := Load(); err != nil {
			t.Fatal(err)
		}
		for _, v := range []string{"-1", "1001", "abc"} {
			t.Setenv(key, v)
			if _, err := Load(); err == nil {
				t.Fatal(key, v)
			}
		}
		t.Setenv(key, "7")
	}
	c, err := Load()
	if err != nil || c.BackupKeep != 7 || c.AIUserHourlyLimit != 7 {
		t.Fatal(err)
	}
	t.Setenv("BACKUP_KEEP", "31")
	if _, err := Load(); err == nil {
		t.Fatal("excessive retention accepted")
	}
}

func TestEmptyValuesUseSafeDefaults(t *testing.T) {
	t.Setenv("DB_PATH", "")
	t.Setenv("GEMINI_MODEL", "")
	t.Setenv("HEALTH_ADDR", "")
	t.Setenv("DISCORD_TOKEN", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("POLL_MINUTES", "10")
	t.Setenv("MAX_POSTS_PER_CYCLE", "3")
	t.Setenv("IMAGE_WORKERS", "2")
	t.Setenv("AI_WORKERS", "2")
	t.Setenv("BACKUP_KEEP", "7")
	t.Setenv("AI_USER_HOURLY_LIMIT", "20")
	t.Setenv("GUILD_ID", "")
	t.Setenv("NEWS_CHANNEL_ID", "")
	t.Setenv("PING_ROLE_ID", "")
	t.Setenv("X_ENG_RSS_URL", "")
	t.Setenv("X_JP_RSS_URL", "")
	t.Setenv("FB_RSS_URL", "")
	t.Setenv("FALLBACK_BANNER", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBPath != "data/umagp.db" {
		t.Fatalf("DB_PATH default lost: %q", cfg.DBPath)
	}
	if cfg.GeminiModel != "gemini-3.5-flash-lite" {
		t.Fatalf("GEMINI_MODEL default lost: %q", cfg.GeminiModel)
	}
	if cfg.HealthAddr != "" {
		t.Fatalf("explicit empty HEALTH_ADDR should disable health server: %q", cfg.HealthAddr)
	}
}

func TestInvalidURLNamesField(t *testing.T) {
	t.Setenv("POLL_MINUTES", "10")
	t.Setenv("MAX_POSTS_PER_CYCLE", "3")
	t.Setenv("IMAGE_WORKERS", "2")
	t.Setenv("AI_WORKERS", "2")
	t.Setenv("BACKUP_KEEP", "7")
	t.Setenv("AI_USER_HOURLY_LIMIT", "20")
	t.Setenv("DB_PATH", "data/umagp.db")
	t.Setenv("GEMINI_MODEL", "gemini-3.5-flash-lite")
	t.Setenv("X_ENG_RSS_URL", "ftp://example.com/feed")
	t.Setenv("X_JP_RSS_URL", "")
	t.Setenv("FB_RSS_URL", "")
	t.Setenv("FALLBACK_BANNER", "https://shared.fastly.steamstatic.com/store_item_assets/steam/apps/3224770/header.jpg")
	_, err := Load()
	if err == nil {
		t.Fatal("invalid URL accepted")
	}
	if got := err.Error(); got != "X_ENG_RSS_URL phải là URL http/https hợp lệ" {
		t.Fatalf("unexpected error: %v", err)
	}
}
