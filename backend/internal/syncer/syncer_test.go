package syncer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/local/rsreu-schedule/internal/catalog"
	"github.com/local/rsreu-schedule/internal/config"
	"github.com/local/rsreu-schedule/internal/model"
	"github.com/local/rsreu-schedule/internal/store"
)

func TestBackupRotation(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := model.DefaultSettings()
	cfg.BackupKeep = 3
	if err := st.InitSettings(cfg); err != nil {
		t.Fatal(err)
	}
	env := config.Env{DataDir: dir, Loc: time.UTC}
	s := New(env, st, catalog.New(st, "", ""))

	bdir := filepath.Join(dir, "backups")
	os.MkdirAll(bdir, 0o755)
	for i := 1; i <= 5; i++ {
		os.WriteFile(filepath.Join(bdir, "schedule-2026010"+string(rune('0'+i))+"-033000.db"), []byte("x"), 0o644)
	}
	// посторонний файл ротация трогать не должна
	os.WriteFile(filepath.Join(bdir, "pre-migrate-20260101-000000.db"), []byte("x"), 0o644)

	s.backup()

	files, _ := filepath.Glob(filepath.Join(bdir, "schedule-*.db"))
	if len(files) != 3 {
		t.Fatalf("после ротации schedule-файлов %d, хочу 3", len(files))
	}
	if _, err := os.Stat(filepath.Join(bdir, "pre-migrate-20260101-000000.db")); err != nil {
		t.Fatal("pre-migrate бэкап удалён ротацией")
	}
	// свежий бэкап — самый новый по имени
	newest := files[len(files)-1]
	if fi, err := os.Stat(newest); err != nil || fi.Size() == 0 {
		t.Fatalf("новый бэкап пуст: %v", err)
	}
}
