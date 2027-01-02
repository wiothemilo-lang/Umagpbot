package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
)

type ImportResult struct{ Users, Seen, Archive, Likes int }
type legacyNews struct {
	Initialized bool                       `json:"initialized"`
	Seen        []string                   `json:"seen"`
	Recent      []string                   `json:"recent_texts"`
	Likes       map[string][]string        `json:"likes"`
	Archive     []domain.Article           `json:"archive"`
	Settings    map[string]json.RawMessage `json:"settings"`
}

func readJSON(path string, dst any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64<<20+1))
	if err != nil {
		return err
	}
	if len(data) > 64<<20 {
		return errors.New("file import vượt 64 MiB")
	}
	if err = json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("JSON không hợp lệ (%s): %w", path, err)
	}
	return nil
}

// ImportLegacy refuses to merge into an existing database. No source file is modified.
func (s *Store) ImportLegacy(ctx context.Context, userPath, newsPath string) (ImportResult, error) {
	var result ImportResult
	var rawUsers map[string]json.RawMessage
	var news legacyNews
	if err := readJSON(userPath, &rawUsers); err != nil {
		return result, err
	}
	if rawUsers == nil {
		return result, errors.New("user JSON phải là object")
	}
	if err := readJSON(newsPath, &news); err != nil {
		return result, err
	}
	err := s.Transact(ctx, "legacy-import-v1", func(t *Tx) error {
		var n int
		for _, table := range []string{"users", "news", "settings", "sessions", "ledger", "feedback", "teams", "league_matches"} {
			if err := t.Row("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				return errors.New("chỉ import vào database mới, trống")
			}
		}
		for id, raw := range rawUsers {
			if id == "" || string(raw) == "null" {
				return errors.New("hồ sơ import không hợp lệ")
			}
			p, err := t.decodeProfile(id, string(raw), domain.NewProfile())
			if err != nil {
				return err
			}
			if p.Pulls < 0 || p.SSRCount < 0 || p.QuizScore < 0 || p.QuizPlayed < 0 {
				return errors.New("thống kê import không được âm")
			}
			if err := t.SaveUser(id, p); err != nil {
				return err
			}
			result.Users++
		}
		for k, v := range news.Settings {
			if !json.Valid(v) {
				return errors.New("cài đặt import không hợp lệ")
			}
			if _, err := t.Exec("INSERT INTO settings(key,value) VALUES(?,?)", k, string(v)); err != nil {
				return err
			}
		}
		if err := t.Set("initialized", news.Initialized); err != nil {
			return err
		}
		for _, id := range news.Seen {
			if id == "" {
				return errors.New("seen id import không hợp lệ")
			}
			r, err := t.Exec("INSERT OR IGNORE INTO news(id,payload,state,at) VALUES(?,'{}','seen',?)", id, time.Now().Unix())
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n > 0 {
				result.Seen++
			}
		}
		for _, text := range news.Recent {
			if _, err := t.Exec("INSERT INTO recent(text) VALUES(?)", text); err != nil {
				return err
			}
		}
		for _, art := range news.Archive {
			hash := sha256.Sum256([]byte(art.URL + "\n" + art.Title + "\n" + art.Date))
			art.ID = "archive:" + hex.EncodeToString(hash[:])
			at := time.Now()
			if parsed, err := time.ParseInLocation("02/01/2006 15:04", art.Date, domain.VN); err == nil {
				at = parsed
			}
			r, err := t.Exec("INSERT OR IGNORE INTO news(id,payload,state,at) VALUES(?,?,'archive',?)", art.ID, string(Encode(art)), at.Unix())
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n > 0 {
				result.Archive++
			}
		}
		for message, users := range news.Likes {
			if message == "" {
				return errors.New("like import không hợp lệ")
			}
			for _, id := range users {
				if id == "" {
					return errors.New("like import không hợp lệ")
				}
				r, err := t.Exec("INSERT OR IGNORE INTO likes(message_id,user_id) VALUES(?,?)", message, id)
				if err != nil {
					return err
				}
				if n, _ := r.RowsAffected(); n > 0 {
					result.Likes++
				}
			}
		}
		return t.Set("legacy_imported_at", time.Now().UTC().Format(time.RFC3339))
	})
	if err != nil {
		return ImportResult{}, err
	}
	return result, nil
}

func (s *Store) Seen(ctx context.Context, id string) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM news WHERE id=?", id).Scan(&n)
	return n > 0, err
}
func (s *Store) RecordNews(ctx context.Context, a domain.Article, fingerprint, state, message string) error {
	if a.ID == "" {
		return errors.New("news id rỗng")
	}
	return s.Transact(ctx, "", func(t *Tx) error {
		_, err := t.Exec("INSERT INTO news(id,payload,fingerprint,state,message_id,at) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload,fingerprint=excluded.fingerprint,state=excluded.state,message_id=excluded.message_id", a.ID, string(Encode(a)), fingerprint, state, message, time.Now().Unix())
		if err != nil {
			return err
		}
		if fingerprint != "" {
			if _, err = t.Exec("INSERT INTO recent(text) VALUES(?)", fingerprint); err != nil {
				return err
			}
			_, err = t.Exec("DELETE FROM recent WHERE id NOT IN (SELECT id FROM recent ORDER BY id DESC LIMIT 60)")
		}
		return err
	})
}
func (s *Store) Recent(ctx context.Context) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT text FROM recent ORDER BY id DESC LIMIT 60")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err = rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) Archive(ctx context.Context) ([]domain.Article, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT payload FROM news WHERE state IN ('posted','archive') ORDER BY at DESC LIMIT 60")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Article{}
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var a domain.Article
		if err = json.Unmarshal([]byte(raw), &a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *Store) Like(ctx context.Context, key, message, user string) (count int, err error) {
	if message == "" || user == "" {
		return 0, errors.New("like key rỗng")
	}
	err = s.Transact(ctx, key, func(t *Tx) error {
		var exists int
		if e := t.Row("SELECT COUNT(*) FROM likes WHERE message_id=? AND user_id=?", message, user).Scan(&exists); e != nil {
			return e
		}
		if exists > 0 {
			if _, e := t.Exec("DELETE FROM likes WHERE message_id=? AND user_id=?", message, user); e != nil {
				return e
			}
		} else {
			if _, e := t.Exec("INSERT INTO likes(message_id,user_id) VALUES(?,?)", message, user); e != nil {
				return e
			}
		}
		return t.Row("SELECT COUNT(*) FROM likes WHERE message_id=?", message).Scan(&count)
	})
	return
}
