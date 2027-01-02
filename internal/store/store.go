package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	_ "modernc.org/sqlite"
)

type Store struct {
	DB   *sql.DB
	path string
}
type Tx struct {
	tx          *sql.Tx
	ctx         context.Context
	extraFields map[string]map[string]json.RawMessage
}

const schema = `
CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY,value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS users(id TEXT PRIMARY KEY,carats INTEGER NOT NULL CHECK(carats>=0 AND carats<=9000000000000),quiz_score INTEGER NOT NULL,ssr_count INTEGER NOT NULL,training_points INTEGER NOT NULL,profile TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS users_carats ON users(carats DESC);
CREATE INDEX IF NOT EXISTS users_quiz ON users(quiz_score DESC);
CREATE INDEX IF NOT EXISTS users_ssr ON users(ssr_count DESC);
CREATE INDEX IF NOT EXISTS users_training ON users(training_points DESC);
CREATE TABLE IF NOT EXISTS operations(key TEXT PRIMARY KEY,at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS ledger(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id TEXT NOT NULL,delta INTEGER NOT NULL,balance INTEGER NOT NULL,reason TEXT NOT NULL,at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ledger_user ON ledger(user_id,id DESC);
CREATE TABLE IF NOT EXISTS pulls(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id TEXT NOT NULL,payload TEXT NOT NULL,at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS pulls_user ON pulls(user_id,id DESC);
CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY,value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS news(id TEXT PRIMARY KEY,payload TEXT NOT NULL,fingerprint TEXT NOT NULL DEFAULT '',state TEXT NOT NULL DEFAULT 'seen',message_id TEXT NOT NULL DEFAULT '',at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS news_time ON news(at DESC);
CREATE TABLE IF NOT EXISTS recent(id INTEGER PRIMARY KEY AUTOINCREMENT,text TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS likes(message_id TEXT NOT NULL,user_id TEXT NOT NULL,PRIMARY KEY(message_id,user_id));
CREATE TABLE IF NOT EXISTS sessions(id TEXT PRIMARY KEY,kind TEXT NOT NULL,owner TEXT NOT NULL,guild TEXT NOT NULL,channel TEXT NOT NULL,message TEXT NOT NULL,expires INTEGER NOT NULL,state TEXT NOT NULL,payload BLOB NOT NULL);
CREATE INDEX IF NOT EXISTS sessions_due ON sessions(state,expires);
CREATE INDEX IF NOT EXISTS sessions_owner_kind ON sessions(owner,kind,state);
CREATE TABLE IF NOT EXISTS feedback(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id TEXT NOT NULL,guild TEXT NOT NULL,body TEXT NOT NULL,at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS teams(
 user_id TEXT PRIMARY KEY REFERENCES users(id), sprint TEXT NOT NULL, medium TEXT NOT NULL, long_run TEXT NOT NULL,
 CHECK(sprint<>medium AND sprint<>long_run AND medium<>long_run)
);
CREATE TABLE IF NOT EXISTS league_matches(
 id TEXT PRIMARY KEY, guild TEXT NOT NULL, week TEXT NOT NULL, day TEXT NOT NULL,
 player_a TEXT NOT NULL, player_b TEXT NOT NULL, wins_a INTEGER NOT NULL, wins_b INTEGER NOT NULL, at INTEGER NOT NULL,
 CHECK(player_a<player_b AND wins_a>=0 AND wins_b>=0 AND wins_a+wins_b<=3),
 UNIQUE(guild,day,player_a,player_b)
);
CREATE INDEX IF NOT EXISTS league_week ON league_matches(guild,week,at DESC);
`

func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("DB_PATH rỗng")
	}
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA busy_timeout=5000", "PRAGMA foreign_keys=ON", "PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL", schema} {
		if _, err = db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	return &Store{DB: db, path: path}, nil
}
func (s *Store) Close() error { return s.DB.Close() }
func (s *Store) Transact(ctx context.Context, key string, fn func(*Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t := &Tx{tx: tx, ctx: ctx}
	if key != "" {
		r, e := tx.ExecContext(ctx, "INSERT OR IGNORE INTO operations(key,at) VALUES(?,?)", key, time.Now().Unix())
		if e != nil {
			return e
		}
		n, _ := r.RowsAffected()
		if n == 0 {
			return domain.ErrDuplicate
		}
	}
	if err = fn(t); err != nil {
		return err
	}
	return tx.Commit()
}
func (t *Tx) Exec(query string, args ...any) (sql.Result, error) {
	return t.tx.ExecContext(t.ctx, query, args...)
}
func (t *Tx) Row(query string, args ...any) *sql.Row {
	return t.tx.QueryRowContext(t.ctx, query, args...)
}
func (t *Tx) Query(query string, args ...any) (*sql.Rows, error) {
	return t.tx.QueryContext(t.ctx, query, args...)
}
func (t *Tx) User(id string) (domain.Profile, error) {
	var raw string
	err := t.Row("SELECT profile FROM users WHERE id=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		p := domain.NewProfile()
		return p, t.SaveUser(id, p)
	}
	if err != nil {
		return domain.Profile{}, err
	}
	p, err := t.decodeProfile(id, raw, domain.Profile{})
	if err != nil {
		return domain.Profile{}, err
	}
	legacy := p.Progression.Version == 0
	if legacy && (p.Pity != 0 || len(p.Shards) != 0 || len(p.StarLevels) != 0 || len(p.Attributes) != 0) {
		return domain.Profile{}, errors.New("hồ sơ có tiến độ thiếu phiên bản; chưa thay đổi dữ liệu")
	}
	p.Init()
	if p.Progression.Version != domain.ProgressionVersion {
		return domain.Profile{}, errors.New("phiên bản hồ sơ không tương thích")
	}
	if legacy {
		if err := t.creditHistory(id, &p); err != nil {
			return domain.Profile{}, err
		}
	}
	return p, nil
}
func (t *Tx) SaveUser(id string, p domain.Profile) error {
	if p.Carats < 0 {
		return domain.ErrFunds
	}
	if p.Carats > domain.MaxBalance {
		return errors.New("số dư vượt giới hạn")
	}
	p.Init()
	if p.Progression.Version != domain.ProgressionVersion {
		return errors.New("phiên bản hồ sơ không tương thích")
	}
	raw, err := t.encodeProfile(id, p)
	if err != nil {
		return err
	}
	_, err = t.Exec(`INSERT INTO users(id,carats,quiz_score,ssr_count,training_points,profile) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET carats=excluded.carats,quiz_score=excluded.quiz_score,ssr_count=excluded.ssr_count,training_points=excluded.training_points,profile=excluded.profile`, id, p.Carats, p.QuizScore, p.SSRCount, p.TrainingPoints(), string(raw))
	return err
}
func (t *Tx) Change(id string, p *domain.Profile, delta int64, reason string) error {
	if delta > domain.MaxBalance || delta < -domain.MaxBalance || p.Carats+delta < 0 {
		return domain.ErrFunds
	}
	if p.Carats+delta > domain.MaxBalance {
		return errors.New("số dư vượt giới hạn")
	}
	p.Carats += delta
	_, err := t.Exec("INSERT INTO ledger(user_id,delta,balance,reason,at) VALUES(?,?,?,?,?)", id, delta, p.Carats, reason, time.Now().Unix())
	return err
}
func (s *Store) User(ctx context.Context, id string) (p domain.Profile, err error) {
	err = s.Transact(ctx, "", func(t *Tx) error { var e error; p, e = t.User(id); return e })
	return
}
func (s *Store) Ranking(ctx context.Context, field string) ([]domain.Rank, error) {
	if field != "carats" && field != "quiz_score" && field != "ssr_count" && field != "training_points" {
		return nil, errors.New("cột xếp hạng không hợp lệ")
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT id,"+field+" FROM users ORDER BY "+field+" DESC,id LIMIT 10")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Rank
	for rows.Next() {
		var r domain.Rank
		if err = rows.Scan(&r.ID, &r.Value); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Store) Setting(ctx context.Context, key string, dst any) error {
	var raw string
	err := s.DB.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), dst)
}
func (t *Tx) Set(key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = t.Exec("INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, string(raw))
	return err
}
func (s *Store) Set(ctx context.Context, key string, value any) error {
	return s.Transact(ctx, "", func(t *Tx) error { return t.Set(key, value) })
}
func (t *Tx) Session(id string) (domain.Session, error) {
	return scanSession(t.Row("SELECT id,kind,owner,guild,channel,message,expires,state,payload FROM sessions WHERE id=?", id))
}

type scanner interface{ Scan(...any) error }

func scanSession(row scanner) (v domain.Session, err error) {
	err = row.Scan(&v.ID, &v.Kind, &v.Owner, &v.Guild, &v.Channel, &v.Message, &v.Expires, &v.State, &v.Payload)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrNotFound
	}
	return
}
func (t *Tx) SaveSession(v domain.Session) error {
	_, err := t.Exec(`INSERT INTO sessions(id,kind,owner,guild,channel,message,expires,state,payload) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET message=excluded.message,expires=excluded.expires,state=excluded.state,payload=excluded.payload`, v.ID, v.Kind, v.Owner, v.Guild, v.Channel, v.Message, v.Expires, v.State, v.Payload)
	return err
}
func (s *Store) Session(ctx context.Context, id string) (domain.Session, error) {
	return scanSession(s.DB.QueryRowContext(ctx, "SELECT id,kind,owner,guild,channel,message,expires,state,payload FROM sessions WHERE id=?", id))
}
func (s *Store) SaveSession(ctx context.Context, v domain.Session) error {
	return s.Transact(ctx, "", func(t *Tx) error { return t.SaveSession(v) })
}
func (s *Store) Sessions(ctx context.Context, owner, kind string, due bool) ([]domain.Session, error) {
	q := "SELECT id,kind,owner,guild,channel,message,expires,state,payload FROM sessions WHERE state='active'"
	args := []any{}
	if owner != "" {
		q += " AND owner=?"
		args = append(args, owner)
	}
	if kind != "" {
		q += " AND kind=?"
		args = append(args, kind)
	}
	if due {
		q += " AND expires<=?"
		args = append(args, time.Now().Unix())
	}
	q += " ORDER BY expires LIMIT 100"
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Session{}
	for rows.Next() {
		v, e := scanSession(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) Ledger(ctx context.Context, id string) ([]domain.LedgerEntry, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT delta,balance,reason,at FROM ledger WHERE user_id=? ORDER BY id DESC LIMIT 20", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.LedgerEntry{}
	for rows.Next() {
		var v domain.LedgerEntry
		if err = rows.Scan(&v.Delta, &v.Balance, &v.Reason, &v.At); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) PullHistory(ctx context.Context, id string) ([]json.RawMessage, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT payload FROM pulls WHERE user_id=? ORDER BY id DESC LIMIT 10", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []json.RawMessage{}
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		out = append(out, json.RawMessage(raw))
	}
	return out, rows.Err()
}
func (s *Store) Backup(ctx context.Context, path string) error {
	if path == "" {
		return errors.New("đường dẫn backup rỗng")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		return errors.New("đường dẫn backup đã tồn tại hoặc không truy cập được")
	}
	_, err := s.DB.ExecContext(ctx, "VACUUM INTO ?", path)
	return err
}
func (s *Store) Count(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n)
	return n, err
}
func Decode[T any](raw []byte) (T, error) {
	var out T
	err := json.Unmarshal(raw, &out)
	return out, err
}
func Encode(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("encode internal data: %v", err))
	}
	return raw
}
