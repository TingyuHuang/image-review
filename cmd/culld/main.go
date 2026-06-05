// Command culld is the photo-culling service daemon.
package main

import (
	"context"
	"embed"
	"flag"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/tingyuhuang/image-review/internal/api"
	"github.com/tingyuhuang/image-review/internal/config"
	"github.com/tingyuhuang/image-review/internal/db"
	"github.com/tingyuhuang/image-review/internal/domain"
	"github.com/tingyuhuang/image-review/internal/media"
	"github.com/tingyuhuang/image-review/internal/mover"
	"github.com/tingyuhuang/image-review/internal/scanner"
	"github.com/tingyuhuang/image-review/internal/store"
	"github.com/tingyuhuang/image-review/internal/worker"
)

//go:embed all:web
var webFiles embed.FS

func main() {
	cfgPath := flag.String("config", "", "path to config.yaml")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(1)
	}

	if err := run(cfg, log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(cfg config.Config, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	sqlDB, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	st := store.New(sqlDB)

	// Feature-detect external media tools and report.
	tools := media.DetectTools(cfg.Tools.FFmpeg, cfg.Tools.FFprobe, cfg.Tools.ExifTool)
	log.Info("media tools",
		"ffmpeg", tools.HasFFmpeg, "ffprobe", tools.HasFFprobe, "exiftool", tools.HasExifTool)
	if !tools.HasExifTool {
		log.Warn("exiftool not found: RAW previews will be unsupported")
	}
	if !tools.HasFFmpeg {
		log.Warn("ffmpeg not found: HEIC and video previews will be unsupported")
	}

	thumb := media.NewThumbnailer(cfg.CacheDir, tools)
	pool := worker.NewPool(st, thumb, cfg, log)
	pool.Start(ctx)

	mv, err := mover.New(st, mover.Options{
		RejectedRoot:   cfg.RejectedRoot,
		SameFSRequired: cfg.Move.SameFSRequired,
		MoveSidecars:   cfg.Move.MoveSidecars,
	}, log)
	if err != nil {
		return err
	}

	// Register sources in the DB.
	var sources []domain.Source
	for _, root := range cfg.Sources {
		abs, _ := filepath.Abs(root)
		id, err := st.UpsertSource(filepath.Base(abs), abs, "inbox")
		if err != nil {
			return err
		}
		sources = append(sources, domain.Source{ID: id, Name: filepath.Base(abs), RootPath: abs, Kind: "inbox", Enabled: true})
	}
	if _, err := st.UpsertSource("rejected", cfg.RejectedRoot, "rejected"); err != nil {
		return err
	}

	sc := scanner.New(st, cfg.RejectedRoot, cfg.IgnoreDirs, log, pool.Enqueue)

	// Initial scan, then start watcher + backfill any pending thumbnails.
	go func() {
		for _, src := range sources {
			log.Info("scanning source", "path", src.RootPath)
			if err := sc.ScanSource(src); err != nil {
				log.Warn("initial scan failed", "source", src.RootPath, "err", err)
			}
		}
		pool.Backfill()
		if err := sc.Watch(ctx, sources, cfg.ScanInterval); err != nil && ctx.Err() == nil {
			log.Warn("watcher stopped", "err", err)
		}
	}()

	webFS, err := fs.Sub(webFiles, "web")
	if err != nil {
		return err
	}
	srv := api.New(st, mv, pool, cfg, webFS)

	httpServer := &http.Server{Addr: cfg.ListenAddr, Handler: srv.Handler()}
	go func() {
		log.Info("listening", "addr", cfg.ListenAddr)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("http server", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return httpServer.Shutdown(shutdownCtx)
}
