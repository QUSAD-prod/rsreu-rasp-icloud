package config

import (
	"log"
	"os"
	"strings"
	"time"
	_ "time/tzdata" // таймзоны внутри бинарника
)

type Env struct {
	Listen        string
	BasePath      string // "" или "/schedule" (без слэша на конце)
	PublicBaseURL string // https://example.com/schedule
	DataDir       string
	StaticDir     string
	TZName        string
	Loc           *time.Location
	AdminPassword string
	FeedToken     string
	Faculty       string
	Group         string
	SourceURL     string
	RunOnStart    bool
	UserAgent     string
}

func get(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

// NormalizeBasePath "/schedule/" -> "/schedule", "/" -> ""
func NormalizeBasePath(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "/")
	if s == "" {
		return ""
	}
	return "/" + s
}

func Load() Env {
	e := Env{
		Listen:        get("LISTEN", ":8080"),
		BasePath:      NormalizeBasePath(os.Getenv("APP_BASE_PATH")),
		DataDir:       get("DATA_DIR", "./data"),
		StaticDir:     get("STATIC_DIR", "./static"),
		TZName:        get("TZ", "Europe/Moscow"),
		AdminPassword: os.Getenv("ADMIN_PASSWORD"),
		FeedToken:     os.Getenv("FEED_TOKEN"),
		Faculty:       get("FACULTY", "4"),
		Group:         get("GROUP", "882"),
		SourceURL:     get("SOURCE_URL", "https://rasp.rsreu.ru/schedule-frame/group"),
		RunOnStart:    get("RUN_ON_START", "true") == "true",
		UserAgent:     get("USER_AGENT", "Mozilla/5.0 (compatible; rsreu-schedule/1.0)"),
	}

	loc, err := time.LoadLocation(e.TZName)
	if err != nil {
		log.Printf("TZ %q не найдена, использую Europe/Moscow", e.TZName)
		loc, _ = time.LoadLocation("Europe/Moscow")
		e.TZName = "Europe/Moscow"
	}
	e.Loc = loc

	e.PublicBaseURL = strings.TrimRight(get("PUBLIC_BASE_URL", "http://localhost"+e.Listen), "/")
	if e.AdminPassword == "" {
		log.Fatal("ADMIN_PASSWORD не задан — панель небезопасна, задайте его в .env")
	}
	if err := os.MkdirAll(e.DataDir, 0o755); err != nil {
		log.Fatalf("не могу создать DATA_DIR: %v", err)
	}
	return e
}

func (e Env) Port() string {
	if i := strings.LastIndex(e.Listen, ":"); i >= 0 {
		return e.Listen[i+1:]
	}
	return "8080"
}
