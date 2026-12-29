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
