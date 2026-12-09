package syncer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/local/rsreu-schedule/internal/catalog"
	"github.com/local/rsreu-schedule/internal/config"
	"github.com/local/rsreu-schedule/internal/rsreu"
	"github.com/local/rsreu-schedule/internal/store"
)

// зеркало коммитит обнаруженные недели: текущая — из первой страницы,
// пустые недели (каникулы) — как пустой коммит, без ошибок источника.
func TestMirrorGroupCommitsDiscoveredWeeks(t *testing.T) {
	page, err := os.ReadFile("../rsreu/testdata/week-2026-12-07.html")
	if err != nil {
		t.Fatal(err)
	}
	empty := []byte(`<html><body><select name="faculty"><option value="4">ФВТ</option></select></body></html>`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("date") == "" {
			w.Write(page)
			return
		}
		w.Write(empty)
	}))
	defer ts.Close()

	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	env := config.Env{DataDir: dir, Loc: time.UTC, SourceURL: ts.URL}
	s := New(env, st, catalog.New(st, ts.URL, "test"))
	client := rsreu.New(ts.URL, "test", 5*time.Second, 0)

	a, u, d, wok, wfail, ok := s.mirrorGroup(context.Background(), client, "4", "882", 0)
	if !ok {
		t.Fatal("группа должна была обработаться")
	}
	if a != 23 || u != 0 || d != 0 {
		t.Fatalf("added=%d updated=%d removed=%d, хочу 23/0/0", a, u, d)
	}
	if wok != 20 || wfail != 0 {
		t.Fatalf("weeks ok=%d fail=%d, хочу 20/0", wok, wfail)
	}
	_, total, err := st.Events(store.Filter{Faculty: "4", Group: "882"})
	if err != nil || total != 23 {
		t.Fatalf("в архиве %d (err %v), хочу 23", total, err)
	}
}
