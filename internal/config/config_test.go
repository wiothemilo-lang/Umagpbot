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
