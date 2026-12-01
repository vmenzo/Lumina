package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"os/signal"
	"syscall"

	"lumina-imagehost/internal/cdn"
	"lumina-imagehost/internal/config"
	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/imaging"
	"lumina-imagehost/internal/moderation"
	"lumina-imagehost/internal/storage"
	"lumina-imagehost/internal/worker"
)

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("[lumina-worker] invalid config: %v", err)
	}
	imaging.InitDecodeLimiter(cfg.ImageDecodeMemoryMB)

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("[lumina-worker] failed to connect postgres: %v", err)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		log.Fatalf("[lumina-worker] database migration failed: %v", err)
	}

	storageRouter, err := storage.NewRouter(ctx, cfg)
	if err != nil {
		log.Fatalf("[lumina-worker] failed to init storage router: %v", err)
	}
	storageRouter.ReloadProfiles(ctx, pool)
	var rawStorage []byte
	if err := pool.QueryRow(ctx, `SELECT value FROM site_settings WHERE key = 'storage'`).Scan(&rawStorage); err == nil {
		var m map[string]any
		if json.Unmarshal(rawStorage, &m) == nil {
			storageRouter.ApplySettings(m)
		}
	}

	purger := cdn.NewPurger(cfg)
	mod := moderation.NewWebhookModerator(cfg.ModerationWebhookURL, cfg.ModerationSecret)
	bgWorker := worker.New(cfg, pool, storageRouter, purger, mod)

	log.Println("[lumina-worker] starting Asynq server & scheduler...")
	done := make(chan struct{})
	go func() {
		defer close(done)
		bgWorker.Start(ctx)
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	log.Println("[lumina-worker] shutting down gracefully...")
	cancel()
	<-done
	log.Println("[lumina-worker] shutdown complete")
}
