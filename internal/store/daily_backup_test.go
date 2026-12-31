package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
)

func TestDailySnapshotRestoresWALAndRotatesByVietnamDate(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "dữ liệu #1", "trial.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Transact(ctx, "first", func(tx *Tx) error {
		p := domain.NewProfile()
		p.Owned = []string{"Example"}
		if err := tx.Change("user", &p, -100, "snapshot test"); err != nil {
			return err
		}
		if err := tx.SaveUser("user", p); err != nil {
			return err
		}
		return tx.Set("auto_digest", true)
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 31, 16, 59, 0, 0, time.UTC)
	first, err := s.DailyBackup(ctx, now, 7)
	if err != nil || !first.Created || first.Kept != 1 || first.Date != "2026-12-31" {
		t.Fatal(first, err)
	}
	dir := path + ".backups"
	snap := filepath.Join(dir, "umagp-2026-12-31.db")
	info, err := os.Stat(snap)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatal(info, err)
	}
	if err := s.Set(ctx, "auto_digest", false); err != nil {
		t.Fatal(err)
	}
	if again, err := s.DailyBackup(ctx, now, 7); err != nil || again.Created {
		t.Fatal(again, err)
	}
	backup, err := Open(snap)
	if err != nil {
		t.Fatal(err)
	}
	var digest bool
	if err = backup.Setting(ctx, "auto_digest", &digest); err != nil || !digest {
		t.Fatal("setting changed in snapshot", err)
	}
	p, err := backup.User(ctx, "user")
	if err != nil || p.Carats != 14900 || len(p.Owned) != 1 {
		t.Fatal(p, err)
	}
	if err := backup.Transact(ctx, "first", func(*Tx) error { return nil }); !errors.Is(err, domain.ErrDuplicate) {
		t.Fatal("idempotency key missing from restored database", err)
	}
	if err := backup.Close(); err != nil {
		t.Fatal(err)
	}
	other := []string{"manual.db", "umagp-2026-13-88.db", "umagp-2026-12-30.db.copy", "umagp-2099-01-01.db"}
	for _, f := range other {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for day := 0; day < 9; day++ {
		v, err := s.DailyBackup(ctx, now.Add(time.Minute).AddDate(0, 0, day), 7)
		if err != nil || !v.Created || v.Kept != min(day+2, 7) || (day == 0 && v.Date != "2027-01-01") {
			t.Fatal(day, v, err)
		}
	}
	if _, err := os.Stat(snap); !os.IsNotExist(err) {
		t.Fatal("old file not pruned", err)
	}
	for _, f := range append(other, "umagp-2027-01-03.db", "umagp-2027-01-09.db") {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatal(f, err)
		}
	}
}

func TestSnapshotNoPruneOnFailure(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	now := time.Now()
	if _, err := s.DailyBackup(ctx, now, 1); err != nil {
		t.Fatal(err)
	}
	dir := s.path + ".backups"
	before := filepath.Join(dir, now.In(domain.VN).Format(dailyLayout))
	next := now.AddDate(0, 0, 1)
	bad := filepath.Join(dir, next.In(domain.VN).Format(dailyLayout))
	if err := os.WriteFile(bad, []byte("not sqlite"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DailyBackup(ctx, next, 1); err == nil {
		t.Fatal("invalid snapshot accepted")
	}
	if data, err := os.ReadFile(bad); err != nil || string(data) != "not sqlite" {
		t.Fatal("existing file changed", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.DailyBackup(canceled, next.AddDate(0, 0, 1), 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := s.DailyBackup(ctx, next, 0); err == nil {
		t.Fatal("allowed retention of zero files")
	}
	if err := verifySnapshot(ctx, before); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotConcurrentPublication(t *testing.T) {
	s := testStore(t)
	now := time.Now()
	var wg sync.WaitGroup
	created := make(chan bool, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := s.DailyBackup(context.Background(), now, 7)
			if err != nil {
				t.Error(err)
			}
			created <- v.Created
		}()
	}
	wg.Wait()
	close(created)
	n := 0
	for v := range created {
		if v {
			n++
		}
	}
	if n != 1 {
		t.Fatal("expected one writer", n)
	}
}
