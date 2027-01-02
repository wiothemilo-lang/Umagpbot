// Command verify-migration compares legacy JSON with SQLite without modifying either.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/validation"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	source := flag.String("source", "", "Directory containing the original user_data.json and seen_news.json")
	db := flag.String("db", "", "SQLite import or snapshot to open read-only")
	flag.Parse()
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %q", flag.Args())
	}
	if *source == "" || *db == "" {
		return errors.New("--source and --db are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	result, err := validation.VerifyMigration(ctx, *source, *db)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
