package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/local/rsreu-schedule/internal/catalog"
	"github.com/local/rsreu-schedule/internal/config"
	"github.com/local/rsreu-schedule/internal/model"
	"github.com/local/rsreu-schedule/internal/store"
	"github.com/local/rsreu-schedule/internal/syncer"
	"github.com/local/rsreu-schedule/internal/web"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("")

	// подкоманды для эксплуатации/healthcheck
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "healthcheck":
			os.Exit(healthcheck())
		case "backup":
			backup()
			return
		case "sync":
			runOnce()
			return
		case "mirror":
			mirrorCLI()
			return
		case "version":
			fmt.Println("rsreu-schedule 1.0.0")
			return
		}
	}

	env := config.Load()
	st, err := store.Open(env.DataDir)
	must(err)
	defer st.Close()

	must(st.InitSettings(model.DefaultSettings()))
	cat := catalog.New(st, env.SourceURL, env.UserAgent)

	svc := syncer.New(env, st, cat)
	svc.Start()
	defer svc.Stop()

	srv := &http.Server{
		Addr:              env.Listen,
		Handler:           web.New(env, st, svc, cat).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		log.Printf("слушаю %s, префикс=%q, публичный адрес=%s",
			env.Listen, or(env.BasePath, "/"), env.PublicBaseURL)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http: %v", err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Println("останавливаюсь…")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
}

func healthcheck() int {
	env := config.Env{Listen: getenv("LISTEN", ":8080")}
	port := env.Port()
	c := &http.Client{Timeout: 4 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 1
	}
	return 0
}

func backup() {
	env := config.Load()
	st, err := store.Open(env.DataDir)
	must(err)
	defer st.Close()
	dir := filepath.Join(env.DataDir, "backups")
	must(os.MkdirAll(dir, 0o755))
	dst := filepath.Join(dir, "schedule-"+time.Now().Format("20060102-150405")+".db")
	if len(os.Args) > 2 {
		dst = os.Args[2]
	}
	must(st.Backup(dst))
	fmt.Println("бэкап:", dst)
}

func runOnce() {
	env := config.Load()
	st, err := store.Open(env.DataDir)
	must(err)
	defer st.Close()
	must(st.InitSettings(model.DefaultSettings()))
	cat := catalog.New(st, env.SourceURL, env.UserAgent)
	syncer.New(env, st, cat).Run("cli")
}

func mirrorCLI() {
	env := config.Load()
	st, err := store.Open(env.DataDir)
	must(err)
	defer st.Close()
	must(st.InitSettings(model.DefaultSettings()))
	cat := catalog.New(st, env.SourceURL, env.UserAgent)
	var faculties []string
	if len(os.Args) > 2 {
		faculties = os.Args[2:]
	}
	syncer.New(env, st, cat).MirrorPass("cli", faculties)
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func getenv(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func or(a, b string) string {
	if a == "" {
		return b
	}
	return a
}
