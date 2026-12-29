package validation

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"

	_ "modernc.org/sqlite"
)

type MigrationResult struct {
	Integrity              string `json:"integrity_check"`
	Profiles               int    `json:"profiles_verified"`
	ProfileFieldsPreserved bool   `json:"profile_fields_preserved"`
	Seen                   int    `json:"seen_verified"`
	Likes                  int    `json:"likes_verified"`
	Archive                int    `json:"archive_verified"`
	SettingsPreserved      bool   `json:"settings_preserved"`
}

type sourceNews struct {
	Initialized bool                `json:"initialized"`
	Seen        []string            `json:"seen"`
	Recent      []string            `json:"recent_texts"`
	Likes       map[string][]string `json:"likes"`
	Archive     []map[string]any    `json:"archive"`
	Settings    map[string]any      `json:"settings"`
}

func decodeJSON(raw []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber() // Preserve integer IDs and amounts larger than float64's exact range.
	if err := d.Decode(dst); err != nil {
		return errors.New("invalid JSON in migration data")
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return errors.New("trailing data in migration JSON")
	}
	return nil
}

func readSource(path string, dst any) error {
	f, err := os.Open(path)
	if err != nil {
		return errors.New("cannot open migration source JSON")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (64<<20)+1))
	if err != nil || len(raw) > 64<<20 {
		return errors.New("cannot read migration JSON within the 64 MiB limit")
	}
	return decodeJSON(raw, dst)
}

func fieldsPreserved(want, got map[string]any) bool {
	for k, v := range want {
		actual, exists := got[k]
		if !exists || !reflect.DeepEqual(v, actual) {
			return false
		}
	}
	return true
}

func jsonRows(ctx context.Context, tx *sql.Tx, query string) (map[string]map[string]any, error) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]any{}
	for rows.Next() {
		var id, raw string
		if err = rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var value map[string]any
		if err = decodeJSON([]byte(raw), &value); err != nil {
			return nil, err
		}
		out[id] = value
	}
	return out, rows.Err()
}

func stringRows(ctx context.Context, tx *sql.Tx, query string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var value string
		if err = rows.Scan(&value); err != nil {
			return nil, err
		}
		out[value] = true
	}
	return out, rows.Err()
}

// VerifyMigration opens SQLite in read-only mode and compares all supplied fields.
// It never prints user identifiers, reminder text, or other profile contents.
func VerifyMigration(ctx context.Context, source, database string) (MigrationResult, error) {
	result := MigrationResult{}
	var users map[string]map[string]any
	var news *sourceNews
	if err := readSource(filepath.Join(source, "user_data.json"), &users); err != nil {
		return result, err
	}
	if users == nil {
		return result, errors.New("profile JSON must be an object")
	}
	if err := readSource(filepath.Join(source, "seen_news.json"), &news); err != nil {
		return result, err
	}
	if news == nil {
		return result, errors.New("news JSON must be an object")
	}
	abs, err := filepath.Abs(database)
	if err != nil {
		return result, err
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "mode=ro"}
	if filepath.VolumeName(abs) != "" {
		uri.Path = "/" + uri.Path
	}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return result, errors.New("cannot open SQLite read-only")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "PRAGMA query_only=ON"); err != nil {
		return result, errors.New("cannot access SQLite read-only")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return result, errors.New("cannot begin read-only verification")
	}
	defer tx.Rollback()
	var integrity string
	if err = tx.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		return result, errors.New("SQLite integrity_check failed")
	}
	profiles, err := jsonRows(ctx, tx, "SELECT id,profile FROM users")
	if err != nil {
		return result, errors.New("cannot read imported profiles")
	}
	if len(users) != len(profiles) {
		return result, errors.New("profile count differs")
	}
	for id, profile := range users {
		got, exists := profiles[id]
		if !exists || profile == nil || !fieldsPreserved(profile, got) {
			return result, errors.New("imported profile fields differ")
		}
	}
	seen, err := stringRows(ctx, tx, "SELECT id FROM news WHERE state='seen'")
	if err != nil {
		return result, errors.New("cannot read seen articles")
	}
	wantSeen := map[string]bool{}
	for _, id := range news.Seen {
		wantSeen[id] = true
	}
	if !reflect.DeepEqual(seen, wantSeen) {
		return result, errors.New("seen articles differ")
	}
	wantLikes := map[[2]string]bool{}
	for message, ids := range news.Likes {
		for _, id := range ids {
			wantLikes[[2]string{message, id}] = true
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT message_id,user_id FROM likes")
	if err != nil {
		return result, errors.New("cannot read likes")
	}
	gotLikes := map[[2]string]bool{}
	for rows.Next() {
		var message, id string
		if err = rows.Scan(&message, &id); err != nil {
			rows.Close()
			return result, errors.New("cannot read like row")
		}
		gotLikes[[2]string{message, id}] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, errors.New("cannot finish reading likes")
	}
	if !reflect.DeepEqual(wantLikes, gotLikes) {
		return result, errors.New("likes differ")
	}
	settingsRows, err := tx.QueryContext(ctx, "SELECT key,value FROM settings")
	if err != nil {
		return result, errors.New("cannot read settings")
	}
	settings := map[string]any{}
	for settingsRows.Next() {
		var key, raw string
		if err = settingsRows.Scan(&key, &raw); err != nil {
			settingsRows.Close()
			return result, errors.New("cannot read setting row")
		}
		var value any
		if err = decodeJSON([]byte(raw), &value); err != nil {
			settingsRows.Close()
			return result, err
		}
		settings[key] = value
	}
	err = settingsRows.Err()
	settingsRows.Close()
	if err != nil {
		return result, errors.New("cannot finish reading settings")
	}
	if !fieldsPreserved(news.Settings, settings) || settings["initialized"] != news.Initialized {
		return result, errors.New("settings differ")
	}
	archive, err := jsonRows(ctx, tx, "SELECT id,payload FROM news WHERE state='archive'")
	if err != nil {
		return result, errors.New("cannot read archive")
	}
	if len(archive) != len(news.Archive) {
		return result, errors.New("archive count differs")
	}
	archiveCount := len(archive)
	for _, article := range news.Archive {
		if article == nil {
			return result, errors.New("archive article must be an object")
		}
		found := false
		for id, saved := range archive {
			if fieldsPreserved(article, saved) {
				found = true
				delete(archive, id) // Each imported row must match exactly one source article.
				break
			}
		}
		if !found {
			return result, errors.New("archive fields differ")
		}
	}
	recentRows, err := tx.QueryContext(ctx, "SELECT text FROM recent ORDER BY id")
	if err != nil {
		return result, errors.New("cannot read recent texts")
	}
	defer recentRows.Close()
	recentIndex := 0
	for recentRows.Next() {
		var text string
		if err = recentRows.Scan(&text); err != nil {
			return result, errors.New("cannot read recent text row")
		}
		if recentIndex >= len(news.Recent) || text != news.Recent[recentIndex] {
			return result, errors.New("recent texts differ")
		}
		recentIndex++
	}
	if err = recentRows.Err(); err != nil {
		return result, errors.New("cannot finish reading recent texts")
	}
	if recentIndex != len(news.Recent) {
		return result, errors.New("recent texts differ")
	}
	return MigrationResult{"ok", len(profiles), true, len(seen), len(gotLikes), archiveCount, true}, nil
}
