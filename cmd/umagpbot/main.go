package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/bot"
	"github.com/wiothemilo-lang/Umagpbot/internal/config"
	"github.com/wiothemilo-lang/Umagpbot/internal/render"
	"github.com/wiothemilo-lang/Umagpbot/internal/store"
	"github.com/wiothemilo-lang/Umagpbot/internal/validation"
)

var version = "dev"

func main() {
	if err := run(); err != nil {
		slog.Error("UmaGP stopped", "error", err)
		os.Exit(1)
	}
}
func run() error {
	check := flag.Bool("check", false, "Validate configuration, SQLite and command registry without connecting to Discord")
	list := flag.Bool("list-commands", false, "Print all command definitions as JSON, without opening the database")
	legacy := flag.String("import-legacy", "", "Import legacy JSON databases from this directory into an empty SQLite database")
	dbPath := flag.String("db", "", "Override DB_PATH")
	backup := flag.String("backup", "", "Write a consistent SQLite snapshot to a new path")
	showVersion := flag.Bool("version", false, "Print version")
	fontLicense := flag.Bool("font-license", false, "Print the embedded Be Vietnam Pro font license")
	flag.Parse()
	if *fontLicense {
		fmt.Print(render.FontLicense)
		return nil
	}
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	if *list {
		return json.NewEncoder(os.Stdout).Encode(bot.Definitions())
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
	}
	s, err := store.Open(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open SQLite: %w", err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	if *legacy != "" {
		defer cancel()
		result, err := s.ImportLegacy(ctx, filepath.Join(*legacy, "user_data.json"), filepath.Join(*legacy, "seen_news.json"))
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	if *backup != "" {
		defer cancel()
		if err = s.Backup(ctx, *backup); err != nil {
			return err
		}
		fmt.Println("SQLite backup created:", *backup)
		return nil
	}
	cancel()
	b, err := bot.New(cfg, s)
	if err != nil {
		return err
	}
	defer b.Close()
	if *check {
		raw, err := json.Marshal(bot.Definitions())
		if err != nil {
			return err
		}
		contract, err := validation.CheckCommands(raw)
		if err != nil {
			return fmt.Errorf("command contract: %w", err)
		}
		users, err := s.Count(context.Background())
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"version": version, "commands": len(bot.Definitions()), "new_features": bot.NewFeatureCount, "original_commands_matched": contract.OriginalCommands, "profiles": users, "discord_token_configured": cfg.Token != "", "gemini_key_configured": cfg.GeminiKey != "", "mode": "offline validation"})
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = b.Open(ctx); err != nil {
		return err
	}
	var server *http.Server
	serverErrors := make(chan error, 1)
	if cfg.HealthAddr != "" {
		mux := http.NewServeMux()
		health := func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), time.Second)
			defer cancel()
			healthy := b.Ready.Load() && s.DB.PingContext(ctx) == nil
			w.Header().Set("Content-Type", "application/json")
			if !healthy {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ready": healthy, "version": version, "commands": len(bot.Definitions())})
		}
		mux.HandleFunc("/healthz", health)
		mux.HandleFunc("/readyz", health)
		server = &http.Server{Addr: cfg.HealthAddr, Handler: mux, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
		go func() { serverErrors <- server.ListenAndServe() }()
	}
	slog.Info("UmaGP ready", "commands", len(bot.Definitions()), "new_features", bot.NewFeatureCount, "version", version)
	select {
	case <-ctx.Done():
	case err = <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
	}
	if server != nil {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = server.Shutdown(shutdown)
		cancel()
	}
	return err
}
