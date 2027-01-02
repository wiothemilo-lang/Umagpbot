package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Token, GeminiKey, GeminiModel, GuildID, NewsChannel, PingRole, DBPath, HealthAddr string
	XEN, XJP, Facebook, FallbackBanner                                                string
	Poll                                                                              time.Duration
	MaxPosts, ImageWorkers, AIWorkers                                                 int
	BackupKeep, AIUserHourlyLimit                                                     int
}

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		return Config{}, fmt.Errorf("đọc .env: %w", err)
	}
	get := func(k, d string) string {
		if v, ok := os.LookupEnv(k); ok {
			return strings.TrimSpace(v)
		}
		return d
	}
	c := Config{Token: get("DISCORD_TOKEN", ""), GeminiKey: get("GEMINI_API_KEY", ""), GeminiModel: get("GEMINI_MODEL", "gemini-3.5-flash-lite"), GuildID: get("GUILD_ID", ""), NewsChannel: get("NEWS_CHANNEL_ID", ""), PingRole: get("PING_ROLE_ID", ""), DBPath: get("DB_PATH", "data/umagp.db"), HealthAddr: get("HEALTH_ADDR", "127.0.0.1:8080"), XEN: get("X_ENG_RSS_URL", ""), XJP: get("X_JP_RSS_URL", ""), Facebook: get("FB_RSS_URL", ""), FallbackBanner: get("FALLBACK_BANNER", "https://shared.fastly.steamstatic.com/store_item_assets/steam/apps/3224770/header.jpg")}
	if c.DBPath == "" {
		c.DBPath = "data/umagp.db"
	}
	if c.GeminiModel == "" {
		c.GeminiModel = "gemini-3.5-flash-lite"
	}
	for k, v := range map[string]*string{"GUILD_ID": &c.GuildID, "NEWS_CHANNEL_ID": &c.NewsChannel, "PING_ROLE_ID": &c.PingRole} {
		if *v == "0" {
			*v = ""
		}
		if *v != "" {
			if _, err := strconv.ParseUint(*v, 10, 64); err != nil {
				return c, fmt.Errorf("%s phải là Discord ID", k)
			}
		}
	}
	ints := map[string]struct {
		ptr           *int
		fallback, max int
	}{"MAX_POSTS_PER_CYCLE": {&c.MaxPosts, 3, 20}, "IMAGE_WORKERS": {&c.ImageWorkers, 2, 16}, "AI_WORKERS": {&c.AIWorkers, 2, 16}}
	for key, v := range ints {
		n, err := strconv.Atoi(get(key, strconv.Itoa(v.fallback)))
		if err != nil || n < 1 || n > v.max {
			return c, fmt.Errorf("%s phải trong 1..%d", key, v.max)
		}
		*v.ptr = n
	}
	for key, v := range map[string]struct {
		ptr           *int
		fallback, max int
	}{"BACKUP_KEEP": {&c.BackupKeep, 7, 30}, "AI_USER_HOURLY_LIMIT": {&c.AIUserHourlyLimit, 20, 1000}} {
		n, err := strconv.Atoi(get(key, strconv.Itoa(v.fallback)))
		if err != nil || n < 0 || n > v.max {
			return c, fmt.Errorf("%s phải trong 0..%d", key, v.max)
		}
		*v.ptr = n
	}
	minutes, err := strconv.Atoi(get("POLL_MINUTES", "10"))
	if err != nil || minutes < 1 || minutes > 1440 {
		return c, fmt.Errorf("POLL_MINUTES phải trong 1..1440")
	}
	c.Poll = time.Duration(minutes) * time.Minute
	for key, s := range map[string]string{"X_ENG_RSS_URL": c.XEN, "X_JP_RSS_URL": c.XJP, "FB_RSS_URL": c.Facebook, "FALLBACK_BANNER": c.FallbackBanner} {
		if s != "" {
			u, e := url.Parse(s)
			if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return c, fmt.Errorf("%s phải là URL http/https hợp lệ", key)
			}
		}
	}
	return c, nil
}
