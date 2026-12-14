package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/local/rsreu-schedule/internal/config"
	"github.com/local/rsreu-schedule/internal/store"
	"github.com/local/rsreu-schedule/internal/syncer"
)

func TestPrefixedSPAAndAssetCache(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"index.html": "<html><head></head><body></body></html>", "assets/app-abc.js": "void 0",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := Server{env: config.Env{BasePath: "/schedule", StaticDir: dir}}
	s.loadIndex()
	handler := s.Handler()
	for _, path := range []string{"/schedule/archive", "/schedule/index.html"} {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, path, nil))
		if r.Code != 200 || !strings.Contains(r.Body.String(), `<base href="/schedule/">`) {
			t.Errorf("%s: status=%d body=%s", path, r.Code, r.Body)
		}
	}
	r := httptest.NewRecorder()
	handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/schedule/assets/app-abc.js", nil))
	if r.Code != 200 || !strings.Contains(r.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("asset status=%d cache=%q", r.Code, r.Header().Get("Cache-Control"))
	}
	r = httptest.NewRecorder()
	handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/schedule/assets/missing.js", nil))
	if r.Code != 404 {
		t.Errorf("missing asset status=%d", r.Code)
	}
}

func TestFeedRevalidationAndTokenRotation(t *testing.T) {
	env := config.Env{DataDir: t.TempDir(), Loc: time.UTC}
	st, err := store.Open(env.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sub, _, err := st.EnsureSubscription("4", "882", "447", "old")
	if err != nil {
		t.Fatal(err)
	}
	svc := syncer.New(env, st, nil)
	s := Server{st: st, svc: svc}
	handler := s.Handler()
	get := func(tag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/feed/old.ics", nil)
		req.Header.Set("If-None-Match", tag)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	initial := get("")
	tag := initial.Header().Get("ETag")
	if initial.Code != 200 || tag == "" || !strings.Contains(initial.Body.String(), "BEGIN:VCALENDAR") {
		t.Fatalf("initial feed status=%d ETag=%q body=%s", initial.Code, tag, initial.Body)
	}
	if r := get("W/" + tag); r.Code != 304 {
		t.Errorf("conditional feed status=%d", r.Code)
	}
	if err := st.SetSubscriptionToken(sub.ID, "new"); err != nil {
		t.Fatal(err)
	}
	if r := get(tag); r.Code != 404 {
		t.Errorf("rotated feed status=%d", r.Code)
	}
}
