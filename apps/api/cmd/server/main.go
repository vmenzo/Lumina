package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/redis/go-redis/v9"

	"lumina-imagehost/docs"
	"lumina-imagehost/internal/cdn"
	"lumina-imagehost/internal/config"
	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/db/sqlc"
	"lumina-imagehost/internal/handlers"
	"lumina-imagehost/internal/imaging"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/moderation"
	"lumina-imagehost/internal/storage"
	"lumina-imagehost/internal/version"
	"lumina-imagehost/internal/worker"
)

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("invalid configuration: %v", err)
	}
	imaging.InitDecodeLimiter(cfg.ImageDecodeMemoryMB)

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("failed to connect postgres: %v", err)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		log.Fatalf("database migration failed: %v", err)
	}
	if err := db.BootstrapAdmin(ctx, pool, cfg); err != nil {
		log.Fatalf("failed to bootstrap admin: %v", err)
	}

	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisAddr,
		Password: cfg.RedisPassword,
	})
	defer rdb.Close()
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Printf("[warn] redis ping failed (%v); rate-limited endpoints will return 503", err)
	}

	storageRouter, err := storage.NewRouter(ctx, cfg)
	if err != nil {
		log.Fatalf("failed to init storage router: %v", err)
	}
	storageRouter.ReloadProfiles(ctx, pool)
	var rawStorageCfg []byte
	if err := pool.QueryRow(ctx, `SELECT value FROM site_settings WHERE key = 'storage'`).Scan(&rawStorageCfg); err == nil {
		var m map[string]any
		if json.Unmarshal(rawStorageCfg, &m) == nil {
			storageRouter.ApplySettings(m)
		}
	}

	purger := cdn.NewPurger(cfg)
	mod := moderation.NewWebhookModerator(cfg.ModerationWebhookURL, cfg.ModerationSecret)
	authMW := middleware.NewAuthenticator(cfg, pool, rdb)
	bgWorker := worker.New(cfg, pool, storageRouter, purger, mod)

	srv := &handlers.Server{
		Cfg:     cfg,
		Pool:    pool,
		Queries: sqlc.New(pool),
		Redis:   rdb,
		Router:  storageRouter,
		Auth:    authMW,
		Purger:  purger,
		Worker:  bgWorker,
	}

	chi.RegisterMethod("PROPFIND")
	chi.RegisterMethod("MKCOL")
	chi.RegisterMethod("PROPPATCH")
	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	// Preserve the socket peer so ClientIP can decide whether forwarded headers
	// came through a trusted proxy before using them for guest upload quotas.
	r.Use(chimw.Recoverer)
	r.Use(chimw.Logger)
	r.Use(srv.MetricsMiddleware)
	r.Use(chimw.Compress(5))
	r.Use(middleware.SecurityHeaders)
	r.Use(srv.RefreshStorage)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"*"},
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-API-Token", "X-Share-Password"},
		ExposedHeaders:   []string{"Link", "ETag", "Retry-After", "X-RateLimit-Limit", "X-RateLimit-Remaining", "X-RateLimit-Reset"},
		AllowCredentials: false,
		MaxAge:           300,
	}))

	// Health & Direct Raw Image Serving (with Referer Anti-Hotlink, IP Blacklist & Private/Signed URL check)
	r.Get("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"lumina-api","version":"` + version.Version + `","queue":"asynq"}`))
	})
	r.Get("/api/ready", srv.Readiness)
	// Prometheus scrape endpoint. Deliberately NOT public: RequireAdmin
	// (admin JWT or an API token with the "admin" scope) plus a rate limit.
	// Prometheus scrapes it with `Authorization: Bearer <admin token>`.
	r.With(authMW.RequireAdmin, authMW.RateLimit("metrics", 30, time.Minute)).Get("/metrics", srv.MetricsHandler)
	// API documentation: OpenAPI spec + offline Swagger UI viewer.
	// Public (no auth), like /api/health and /api/v1/site/info: the spec
	// describes the API surface but contains no secrets. The /api/* mounts
	// exist because Caddy only proxies /api/* to the API; the bare paths
	// work when talking to the API directly.
	r.Get("/openapi.json", docs.ServeOpenAPI)
	r.Get("/api/openapi.json", docs.ServeOpenAPI)
	r.HandleFunc("/docs", docs.ServeDocs)
	r.HandleFunc("/docs/*", docs.ServeDocs)
	r.HandleFunc("/api/docs", docs.ServeDocs)
	r.HandleFunc("/api/docs/*", docs.ServeDocs)
	r.With(authMW.OptionalAuth).Get("/raw/{code}", srv.ServeRawImage)
	r.With(authMW.OptionalAuth).Get("/raw/{code}/watermark", srv.ServeWatermarkedImage)
	r.Mount("/webdav", http.HandlerFunc(srv.ServeWebDAV))

	// API v1
	r.Route("/api/v1", func(api chi.Router) {
		// Auth, OAuth & HttpOnly Refresh Token
		api.With(authMW.RateLimit("auth", 20, time.Minute)).Post("/auth/register", srv.Register)
		api.With(authMW.RateLimit("auth", 20, time.Minute)).Post("/auth/login", srv.Login)
		api.With(authMW.RateLimit("auth_recovery", 10, time.Minute)).Post("/auth/forgot-password", srv.ForgotPassword)
		api.With(authMW.RateLimit("auth_recovery", 10, time.Minute)).Post("/auth/reset-password", srv.ResetPassword)
		api.With(authMW.RateLimit("auth_recovery", 10, time.Minute)).Post("/auth/verify-email/send", srv.SendEmailVerification)
		api.With(authMW.RateLimit("auth_recovery", 10, time.Minute)).Post("/auth/verify-email", srv.VerifyEmail)
		api.With(authMW.RateLimit("auth_refresh", 60, time.Minute)).Post("/auth/refresh", srv.RefreshSession)
		api.With(authMW.OptionalAuth).Post("/auth/logout", srv.Logout)
		api.Get("/auth/oauth/{provider}", srv.OAuthRedirect)
		api.Get("/auth/oauth/{provider}/callback", srv.OAuthCallback)

		// Public Explore, Share Landing Pages, Random Image API & Public User Profile
		api.With(authMW.OptionalAuth).Get("/explore", srv.ExplorePublic)
		api.With(authMW.OptionalAuth).Get("/share/i/{code}", srv.ShareImage)
		api.With(authMW.OptionalAuth).Get("/share/a/{slug}", srv.ShareAlbum)
		api.Get("/site/info", srv.PublicSiteInfo)
		api.With(authMW.OptionalAuth).Get("/storage/options", srv.StorageOptions)
		api.With(authMW.RateLimit("like", 30, time.Minute)).Post("/share/i/{code}/like", srv.LikeShareImage)
		api.Get("/random", srv.RandomImage)
		api.Get("/users/{username}", srv.PublicUserProfile)

		// Direct Upload, Resumable Chunked Upload & Lsky Pro v2 Compatible Endpoint
		api.With(authMW.OptionalAuth).Post("/upload/precheck", srv.UploadPrecheck)
		api.With(authMW.OptionalAuth).Post("/upload/complete", srv.UploadComplete)
		api.Put("/upload/local/{token}", srv.LocalDirectPut)
		api.With(authMW.OptionalAuth).Post("/upload", srv.MultipartUpload)
		api.With(authMW.OptionalAuth).Post("/lsky/upload", srv.LskyCompatUpload)
		api.With(authMW.OptionalAuth).Post("/upload/remote", srv.RemoteFetchUpload)
		api.With(authMW.OptionalAuth).Post("/upload/chunked/init", srv.ChunkedInit)
		api.With(authMW.OptionalAuth).Put("/upload/chunked/{id}/part/{partNum}", srv.ChunkedPart)
		api.With(authMW.OptionalAuth).Post("/upload/chunked/{id}/complete", srv.ChunkedComplete)

		// Authenticated User Workspace
		api.Group(func(authed chi.Router) {
			authed.Use(authMW.RequireAuth)

			// Read-scoped routes are available to API tokens that explicitly have read.
			authed.Group(func(read chi.Router) {
				read.Use(authMW.RequireScope("read"))
				read.Get("/me", srv.GetMe)
				read.Get("/me/analytics", srv.MyAnalytics)
				read.Get("/assets", srv.ListMyAssets)
				read.Get("/assets/{id}/similar", srv.FindSimilarAssets)
				read.Post("/assets/{id}/signed-url", srv.CreateSignedURL)
				read.Post("/assets/{id}/transform", srv.BuildTransformURL)
				read.Get("/albums", srv.ListAlbums)
				read.Get("/tokens", srv.ListAPITokens)
				read.Get("/watermarks", srv.ListWatermarks)
			})

			// Upload-scoped routes expose only the asset replacement operation.
			authed.With(authMW.RequireScope("upload")).Post("/assets/{id}/replace", srv.ReplaceAssetFile)

			// The remaining workspace actions have no API-token scope and require a browser session.
			authed.Group(func(session chi.Router) {
				session.Use(authMW.RequireBrowserSession)
				session.Patch("/me/profile", srv.UpdateProfile)
				session.Post("/me/password", srv.ChangePassword)
				session.Get("/me/telegram-binding", srv.GetMyTelegramBinding)
				session.With(authMW.RateLimit("telegram_bind_code", 10, time.Minute)).Post("/me/telegram-bind-code", srv.CreateTelegramBindCode)
				session.Delete("/me/telegram-binding", srv.UnbindMyTelegram)
				session.With(authMW.RateLimit("2fa", 10, time.Minute)).Post("/me/2fa/setup", srv.Setup2FA)
				session.With(authMW.RateLimit("2fa", 10, time.Minute)).Post("/me/2fa/verify", srv.Verify2FA)
				session.Get("/me/sessions", srv.ListSessions)
				session.Delete("/me/sessions/{id}", srv.RevokeSession)
				session.Patch("/assets/{id}", srv.UpdateAsset)
				session.Delete("/assets/{id}", srv.DeleteAsset)
				session.Post("/assets/{id}/restore", srv.RestoreAsset)
				session.Post("/assets/{id}/migrate", srv.MigrateAsset)
				session.Post("/assets/{id}/ai-analyze", srv.AnalyzeAssetAI)
				session.Post("/assets/{id}/favorite", srv.ToggleFavorite)
				session.Delete("/assets/trash/empty", srv.EmptyTrash)
				session.Post("/assets/batch", srv.BatchAssets)
				session.Post("/assets/download-zip", srv.BatchDownloadZip)
				session.Post("/albums", srv.CreateAlbum)
				session.Patch("/albums/{id}", srv.UpdateAlbum)
				session.Delete("/albums/{id}", srv.DeleteAlbum)
				session.Post("/tokens", srv.CreateAPIToken)
				session.Delete("/tokens/{id}", srv.DeleteAPIToken)
				session.Post("/watermarks", srv.SaveWatermark)
				session.Patch("/watermarks/{id}/default", srv.SetDefaultWatermark)
				session.Delete("/watermarks/{id}", srv.DeleteWatermark)
			})
		})

		// Admin Console
		api.Route("/admin", func(adm chi.Router) {
			adm.Use(authMW.RequireAdmin)

			adm.Get("/dashboard", srv.AdminDashboard)
			adm.Get("/analytics", srv.AdminAnalytics)
			adm.Get("/metrics/summary", srv.AdminMetricsSummary)
			adm.Post("/storage/test", srv.AdminTestStorage)
			adm.Get("/mail", srv.AdminGetMailSettings)
			adm.Put("/mail", srv.AdminSaveMailSettings)
			adm.With(authMW.RateLimit("mail_test", 5, time.Minute)).Post("/mail/test", srv.AdminTestMail)
			adm.Get("/ai", srv.AdminGetAISettings)
			adm.Put("/ai", srv.AdminSaveAISettings)
			adm.With(authMW.RateLimit("ai_test", 10, time.Minute)).Post("/ai/test", srv.AdminTestAI)
			adm.With(authMW.RateLimit("telegram_bot_test", 5, time.Minute)).Post("/telegram-bot/test", srv.AdminTestTelegramBot)
			adm.Get("/telegram-bindings", srv.AdminListTelegramBindings)
			adm.Delete("/telegram-bindings/{chatId}", srv.AdminUnbindTelegram)
			adm.Get("/storage-profiles", srv.AdminListStorageProfiles)
			adm.With(authMW.RateLimit("storage_test", 10, time.Minute)).Post("/storage-profiles/test", srv.AdminTestStorageProfile)
			adm.Post("/storage-profiles", srv.AdminSaveStorageProfile)
			adm.Delete("/storage-profiles/{id}", srv.AdminDeleteStorageProfile)
			adm.Get("/users", srv.AdminListUsers)
			adm.Patch("/users/{id}", srv.AdminUpdateUser)
			adm.With(authMW.RateLimit("admin_delete_user", 10, time.Minute)).Delete("/users/{id}", srv.AdminDeleteUser)
			adm.Get("/policies", srv.AdminListPolicies)
			adm.Put("/policies/{role}", srv.AdminUpdatePolicy)
			adm.Get("/moderation", srv.AdminModerationQueue)
			adm.Post("/moderation/{objectId}", srv.AdminModerationAction)
			adm.Get("/invites", srv.AdminListInvites)
			adm.Post("/invites", srv.AdminCreateInvites)
			adm.Get("/settings", srv.AdminGetSettings)
			adm.Put("/settings/{key}", srv.AdminSaveSetting)
			adm.Get("/logs", srv.AdminAuditLogs)
			adm.Post("/gc", srv.AdminRunGC)
			adm.Get("/duplicates", srv.AdminListDuplicates)
			adm.With(authMW.RateLimit("admin_duplicates_cleanup", 10, time.Minute)).Post("/duplicates/cleanup", srv.AdminCleanupDuplicates)
		})
	})

	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 15 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		log.Printf("[lumina-api %s] listening on :%s (local=%v, r2=%v, queue=asynq)", version.Version, cfg.Port, cfg.LocalEnabled, cfg.R2Enabled)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server error: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	log.Println("[lumina-api] shutting down gracefully...")
	cancel()
	bgWorker.Shutdown()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	_ = httpServer.Shutdown(shutdownCtx)
}
