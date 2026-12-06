package main

import (
	"context"
	"flag"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	cfgPath := flag.String("config", envOr("BELEGE_CONFIG", "/config/config.json"), "Pfad zur config.json")
	once := flag.Bool("import-once", false, "Eingang einmal verarbeiten und beenden")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		log.Error("Konfiguration", "err", err)
		os.Exit(1)
	}
	store, err := newStore(cfg.DataDir, cfg)
	if err != nil {
		log.Error("Datenablage", "err", err)
		os.Exit(1)
	}
	im := &Importer{cfg: cfg, store: store, log: log}
	if err := im.ensureDirs(); err != nil {
		log.Error("Verzeichnisse", "err", err)
		os.Exit(1)
	}
	if *once {
		im.ScanAll()
		return
	}

	tpl := template.Must(template.ParseFS(webFS, "web/index.html"))
	srv := &Server{cfg: cfg, store: store, log: log, index: tpl, pdfjsDir: envOr("PDFJS_DIR", "/app/pdfjs")}
	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	stop := make(chan struct{})
	go im.Run(stop)

	go func() {
		log.Info("eegfaktura-belege läuft", "listen", cfg.Listen, "eegs", len(cfg.EEGs))
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("http", "err", err)
			os.Exit(1)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	close(stop)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	httpSrv.Shutdown(ctx)
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
