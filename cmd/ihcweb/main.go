// Command ihcweb runs the controller web server standalone: a dashboard with the
// holiday-calendar management UI (and room for more control-plane features). It
// wires the engine, the holiday controller and the config together — a preview of
// how the native firmware daemon will host its web UI.
//
// Usage:
//
//	ihcweb [-addr :8080] [-storage DIR] [-project file.gz] [-country DK]
//	       [-user admin -pass secret] [-config bridge.conf]
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"flag"

	"ihc-fw/internal/config"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/holiday"
	"ihc-fw/internal/project"
	"ihc-fw/internal/web"
)

const version = "0.2-dev"

func main() {
	addr := flag.String("addr", "", "listen address (default from config or :8080)")
	storage := flag.String("storage", ".", "storage directory for holidays.json etc.")
	projPath := flag.String("project", "", "optional .vis/.gz project to load for status + engine")
	country := flag.String("country", "", "holiday country override (DK/SE/DE/NO)")
	user := flag.String("user", "", "HTTP Basic Auth user (default from config)")
	pass := flag.String("pass", "", "HTTP Basic Auth pass")
	cfgPath := flag.String("config", "", "optional bridge config file")
	flag.Parse()

	cfg := &config.Config{WebAddr: ":8080", HolidayCountry: "DK"}
	if *cfgPath != "" {
		if c, err := config.Load(*cfgPath); err == nil {
			cfg = c
		} else {
			log.Printf("config: %v (using defaults)", err)
		}
	}
	if *addr != "" {
		cfg.WebAddr = *addr
	}
	if *country != "" {
		cfg.HolidayCountry = *country
	}
	if *user != "" {
		cfg.WebUser, cfg.WebPass = *user, *pass
	}

	// Engine: load a project if given, else start empty. Set the wall clock so
	// calendar/holiday logic runs against the real date.
	e := engine.New()
	var projName string
	var nRes, nProg int
	if *projPath != "" {
		p, err := loadProject(*projPath)
		if err != nil {
			log.Fatalf("load project %s: %v", *projPath, err)
		}
		e = engine.BuildFromProject(p)
		projName, nRes, nProg = p.Customer, len(p.Resources), len(p.Programs)
		log.Printf("loaded project %q: %d resources, %d programs", projName, nRes, nProg)
	}
	e.SetWallClock(time.Now())

	// Holiday controller: load cache (if any) and keep the flag current.
	hc := holiday.NewController(e, *storage, cfg.HolidayCountry, nil)
	hc.Start()

	srv := web.New(web.Options{
		Addr:    cfg.WebAddr,
		User:    cfg.WebUser,
		Pass:    cfg.WebPass,
		Version: version,
		Holiday: hc,
		StatusFn: func() web.Status {
			return web.Status{
				WallClock: e.WallClock(),
				Project:   projName,
				Resources: nRes,
				Programs:  nProg,
			}
		},
	})

	go func() {
		log.Printf("controller web server on %s (auth=%v)", cfg.WebAddr, cfg.WebUser != "")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("web server: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Println("shutting down…")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

func loadProject(path string) (*project.Project, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if len(path) > 3 && path[len(path)-3:] == ".gz" {
		return project.ParseGzip(f)
	}
	return project.Parse(f)
}
