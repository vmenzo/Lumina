package worker

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"

	"lumina-imagehost/internal/cdn"
	"lumina-imagehost/internal/config"
	"lumina-imagehost/internal/imaging"
	"lumina-imagehost/internal/lifecycle"
	"lumina-imagehost/internal/moderation"
	"lumina-imagehost/internal/secretbox"
	"lumina-imagehost/internal/storage"
)

const (
	TypeGCSweep         = "task:gc:sweep"
	TypeCDNPurge        = "task:cdn:purge"
	TypeAssetMigrate    = "task:asset:migrate"
	TypeModerationCheck = "task:moderation:check"
	TypeWebhookNotify   = "task:webhook:notify"
)

type CDNPurgePayload struct {
	URLs []string `json:"urls"`
}

type AssetMigratePayload struct {
	ObjectID     int64  `json:"object_id"`
	ObjectKey    string `json:"object_key"`
	SourceEngine string `json:"source_engine"`
	TargetEngine string `json:"target_engine"`
	MimeType     string `json:"mime_type"`
}

type ModerationPayload struct {
	ObjectID  int64  `json:"object_id"`
	ImageURL  string `json:"image_url"`
	SHA256    string `json:"sha256"`
	Engine    string `json:"engine"`
	ObjectKey string `json:"object_key"`
}

type WebhookPayload struct {
	Event     string `json:"event"`
	ShortCode string `json:"short_code"`
	DirectURL string `json:"direct_url"`
	Filename  string `json:"filename"`
	SizeBytes int64  `json:"size_bytes"`
}

type BackgroundWorker struct {
	cfg       *config.Config
	pool      *pgxpool.Pool
	router    *storage.Router
	purger    *cdn.Purger
	moderator moderation.Moderator
	client    *asynq.Client
	server    *asynq.Server
	scheduler *asynq.Scheduler
	inspector *asynq.Inspector
}

func New(cfg *config.Config, pool *pgxpool.Pool, router *storage.Router, purger *cdn.Purger, mod moderation.Moderator) *BackgroundWorker {
	redisOpt := asynq.RedisClientOpt{
		Addr:     cfg.RedisAddr,
		Password: cfg.RedisPassword,
	}

	return &BackgroundWorker{
		cfg:       cfg,
		pool:      pool,
		router:    router,
		purger:    purger,
		moderator: mod,
		client:    asynq.NewClient(redisOpt),
		inspector: asynq.NewInspector(redisOpt),
		server: asynq.NewServer(redisOpt, asynq.Config{
			Concurrency: 10,
			Queues: map[string]int{
				"critical": 6,
				"default":  3,
				"low":      1,
			},
		}),
		scheduler: asynq.NewScheduler(redisOpt, nil),
	}
}

func (w *BackgroundWorker) Start(ctx context.Context) {
	mux := asynq.NewServeMux()
	mux.HandleFunc(TypeGCSweep, func(tCtx context.Context, _ *asynq.Task) error {
		res := w.RunOnce(tCtx)
		log.Printf("[asynq] gc sweep completed: %+v", res)
		return nil
	})
	mux.HandleFunc(TypeCDNPurge, func(tCtx context.Context, t *asynq.Task) error {
		var p CDNPurgePayload
		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return err
		}
		if len(p.URLs) > 0 && w.purger != nil {
			return w.purger.PurgeURLs(tCtx, p.URLs)
		}
		return nil
	})
	mux.HandleFunc(TypeAssetMigrate, func(tCtx context.Context, t *asynq.Task) error {
		w.router.ReloadProfiles(tCtx, w.pool)
		var p AssetMigratePayload
		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return err
		}
		return w.router.MigrateObject(tCtx, w.pool, p.ObjectID, p.TargetEngine, nil)
	})
	mux.HandleFunc(TypeModerationCheck, func(tCtx context.Context, t *asynq.Task) error {
		if w.moderator == nil {
			return nil
		}
		var p ModerationPayload
		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return err
		}
		verdict, err := w.moderator.CheckImage(tCtx, p.ImageURL, p.SHA256)
		if err != nil {
			return err
		}
		if !verdict.Passed {
			// Only delete the physical blob when this is the last asset
			// referencing the SHA-256: the blob is shared by every asset
			// with the same content, and deleting it destroys all of them
			// (an admin "pass" afterwards could never restore it).
			var refCount int
			_ = w.pool.QueryRow(tCtx, `SELECT ref_count FROM storage_objects WHERE id = $1`, p.ObjectID).Scan(&refCount)
			blobDeletedNow := false
			if refCount <= 1 {
				if drv, err := w.router.GetDriver(p.Engine); err == nil {
					_ = drv.Delete(tCtx, p.ObjectKey)
					blobDeletedNow = true
				}
			}
			_, _ = w.pool.Exec(tCtx, `UPDATE storage_objects SET moderation_status = 'blocked', moderation_reason = $1, blob_deleted = $2, updated_at = NOW() WHERE id = $3`, verdict.Reason, blobDeletedNow, p.ObjectID)
			w.RevokeObject(tCtx, p.ObjectID)
		} else {
			_, _ = w.pool.Exec(tCtx, `UPDATE storage_objects SET moderation_status = 'passed', updated_at = NOW() WHERE id = $1 AND moderation_status = 'pending'`, p.ObjectID)
		}
		return nil
	})
	mux.HandleFunc(TypeWebhookNotify, func(tCtx context.Context, t *asynq.Task) error {
		targetURL := ""
		secret := ""
		provider := "auto"
		chatID := ""
		if w.cfg != nil {
			targetURL = w.cfg.UploadWebhookURL
			secret = w.cfg.UploadWebhookSecret
		}
		var rawNotify []byte
		if w.pool != nil && w.pool.QueryRow(tCtx, `SELECT value FROM site_settings WHERE key = 'notifications'`).Scan(&rawNotify) == nil {
			var keyring *secretbox.Keyring
			if w.cfg != nil {
				keyring = w.cfg.Secrets
			}
			nm, err := DecodeNotificationSettings(rawNotify, keyring)
			if err != nil {
				// Misconfigured key or corrupt record: retrying cannot help.
				log.Printf("[asynq] webhook notify skipped: %v (check DATA_ENCRYPTION_KEY / DATA_ENCRYPTION_KEYS_OLD)", err)
				return fmt.Errorf("load notification settings: %v: %w", err, asynq.SkipRetry)
			}
			if nm.WebhookURL != "" {
				targetURL = nm.WebhookURL
			}
			if nm.WebhookSecret != "" {
				secret = nm.WebhookSecret
			}
			if nm.Provider != "" {
				provider = nm.Provider
			}
			if nm.TelegramChatID != "" {
				chatID = nm.TelegramChatID
			}
		}
		if targetURL == "" {
			return nil
		}
		body := FormatNotificationBody(targetURL, provider, chatID, t.Payload())
		req, err := http.NewRequestWithContext(tCtx, http.MethodPost, targetURL, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if secret != "" {
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write(body)
			req.Header.Set("X-Lumina-Signature", hex.EncodeToString(mac.Sum(nil)))
		}
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode >= 400 {
			return fmt.Errorf("webhook returned status %d", resp.StatusCode)
		}
		return nil
	})

	if _, err := w.scheduler.Register("@every 5m", asynq.NewTask(TypeGCSweep, nil), asynq.Queue("low")); err != nil {
		log.Printf("[asynq] failed registering periodic GC task: %v", err)
	}

	go func() {
		if err := w.server.Run(mux); err != nil {
			log.Printf("[asynq] server stopped: %v", err)
		}
	}()
	go func() {
		if err := w.scheduler.Run(); err != nil {
			log.Printf("[asynq] scheduler stopped: %v", err)
		}
	}()

	<-ctx.Done()
	w.Shutdown()
}

func (w *BackgroundWorker) Shutdown() {
	if w.scheduler != nil {
		w.scheduler.Shutdown()
	}
	if w.server != nil {
		w.server.Shutdown()
	}
	if w.client != nil {
		_ = w.client.Close()
	}
	if w.inspector != nil {
		_ = w.inspector.Close()
	}
}

// cfPurgeBatch is the Cloudflare purge_cache limit on URLs per request.
const cfPurgeBatch = 30

// EnqueueCDNPurge queues CDN cache purges for urls. It is a no-op when no
// CDN purger is configured.
func (w *BackgroundWorker) EnqueueCDNPurge(urls []string) {
	if len(urls) == 0 || w.client == nil || w.purger == nil || !w.purger.Enabled() {
		return
	}
	for start := 0; start < len(urls); start += cfPurgeBatch {
		end := min(start+cfPurgeBatch, len(urls))
		payload, _ := json.Marshal(CDNPurgePayload{URLs: urls[start:end]})
		if _, err := w.client.Enqueue(asynq.NewTask(TypeCDNPurge, payload), asynq.Queue("critical"), asynq.MaxRetry(3), asynq.Timeout(30*time.Second)); err != nil {
			log.Printf("[asynq] enqueue CDN purge failed for %d URLs: %v", end-start, err)
		}
	}
}

// AssetRef identifies an asset by the values its public URLs are built from.
type AssetRef struct {
	ShortCode string
	Engine    string
	ObjectKey string
}

// imgproxyVariants are the processing options of the permanent signed
// imgproxy URLs handed out for public assets (see populateAssetURLs).
var imgproxyVariants = []struct{ opts, ext string }{
	{"rs:fit:720:0/q:82", "webp"},
	{"q:85", "webp"},
	{"q:75", "avif"},
}

// PublicURLs lists the URLs under which a public asset may have been
// cached: the /raw short link and its watermark variant, the bucket's
// public URL, and the imgproxy variants.
func (w *BackgroundWorker) PublicURLs(a AssetRef) []string {
	var urls []string
	seen := map[string]bool{}
	add := func(u string) {
		if u != "" && !seen[u] {
			seen[u] = true
			urls = append(urls, u)
		}
	}
	if w.cfg == nil {
		return nil
	}
	if base := strings.TrimRight(w.cfg.CDNPublicURL, "/"); base != "" && a.ShortCode != "" {
		add(base + "/raw/" + a.ShortCode)
		add(base + "/raw/" + a.ShortCode + "/watermark")
	}
	if a.ObjectKey != "" {
		if w.router != nil {
			if drv, err := w.router.GetDriver(a.Engine); err == nil {
				add(drv.PublicURL(a.ObjectKey))
			}
		}
		if a.Engine == "r2" && w.cfg.R2PublicURL != "" {
			add(strings.TrimRight(w.cfg.R2PublicURL, "/") + "/" + a.ObjectKey)
		}
		for _, v := range imgproxyVariants {
			if u, err := imaging.BuildImgproxyURL(w.cfg, a.Engine, a.ObjectKey, v.opts, v.ext); err == nil {
				add(u)
			}
		}
	}
	return urls
}

// RevokeAssets purges the public URLs of assets that stopped being public
// (made private/password/expiring, trashed, deleted, replaced or blocked)
// from the CDN. It is a no-op when no CDN purger is configured. Copies
// already downloaded by clients cannot be revoked.
func (w *BackgroundWorker) RevokeAssets(refs ...AssetRef) {
	if w == nil || len(refs) == 0 || w.purger == nil || !w.purger.Enabled() {
		return
	}
	var urls []string
	for _, a := range refs {
		urls = append(urls, w.PublicURLs(a)...)
	}
	w.EnqueueCDNPurge(urls)
}

// RevokeObject revokes every asset that references objectID.
func (w *BackgroundWorker) RevokeObject(ctx context.Context, objectID int64) {
	if w == nil || w.purger == nil || !w.purger.Enabled() {
		return
	}
	rows, err := w.pool.Query(ctx, `
		SELECT ua.short_code, so.storage_engine, so.object_key
		FROM storage_objects so LEFT JOIN user_assets ua ON ua.object_id = so.id
		WHERE so.id = $1`, objectID)
	if err != nil {
		log.Printf("[asynq] revoke object %d: %v", objectID, err)
		return
	}
	var refs []AssetRef
	for rows.Next() {
		var code *string
		var a AssetRef
		if rows.Scan(&code, &a.Engine, &a.ObjectKey) == nil {
			if code != nil {
				a.ShortCode = *code
			}
			refs = append(refs, a)
		}
	}
	rows.Close()
	w.RevokeAssets(refs...)
}

// EnqueueModeration queues a moderation check and reports enqueue
// failures: a dropped enqueue would leave the image pending with no
// trace. Callers cannot fail the
// upload retroactively, so they must log the returned error loudly; the
// stale-pending requeue sweep in RunOnce is the recovery path.
func (w *BackgroundWorker) EnqueueModeration(p ModerationPayload) error {
	if w.client == nil {
		err := fmt.Errorf("asynq client is nil, cannot enqueue moderation check for object %d", p.ObjectID)
		log.Printf("[asynq] %v", err)
		return err
	}
	// Do not skip when no webhook is configured: the NoopModerator is the
	// path that marks pending images "passed", and /raw refuses pending
	// images, so skipping would leave guest / require-moderation uploads
	// permanently unviewable.
	payload, _ := json.Marshal(p)
	if _, err := w.client.Enqueue(asynq.NewTask(TypeModerationCheck, payload), asynq.Queue("default"), asynq.MaxRetry(3)); err != nil {
		log.Printf("[asynq] failed to enqueue moderation check for object %d: %v", p.ObjectID, err)
		return fmt.Errorf("enqueue moderation check for object %d: %w", p.ObjectID, err)
	}
	return nil
}

func (w *BackgroundWorker) EnqueueWebhook(p WebhookPayload) {
	if w.client == nil {
		return
	}
	payload, _ := json.Marshal(p)
	if _, err := w.client.Enqueue(asynq.NewTask(TypeWebhookNotify, payload), asynq.Queue("low"), asynq.MaxRetry(3)); err != nil {
		log.Printf("[asynq] enqueue webhook notify failed for %s: %v", p.ShortCode, err)
	}
}

func (w *BackgroundWorker) QueueStats() map[string]any {
	res := map[string]any{"engine": "asynq-redis"}
	if w.inspector == nil {
		return res
	}
	queues := []string{"critical", "default", "low"}
	details := map[string]any{}
	for _, q := range queues {
		if info, err := w.inspector.GetQueueInfo(q); err == nil {
			details[q] = map[string]any{
				"pending":   info.Pending,
				"active":    info.Active,
				"scheduled": info.Scheduled,
				"retry":     info.Retry,
				"completed": info.Completed,
			}
		}
	}
	res["queues"] = details
	return res
}

func (w *BackgroundWorker) RunOnce(ctx context.Context) map[string]int {
	w.router.ReloadProfiles(ctx, w.pool)
	stats := map[string]int{"expired_assets": 0, "purged_trash": 0, "gc_objects": 0, "expired_chunks": 0}

	stats["expired_assets"] = w.purgeAssetsWhere(ctx, `ua.expires_at IS NOT NULL AND ua.expires_at < NOW()`)
	stats["purged_trash"] = w.purgeAssetsWhere(ctx, `ua.deleted_at IS NOT NULL AND ua.deleted_at < NOW() - INTERVAL '30 days'`)

	stats["expired_staging"] = w.cleanupExpiredIntents(ctx)
	_, _ = w.pool.Exec(ctx, `DELETE FROM password_reset_tokens WHERE expires_at < NOW() - INTERVAL '1 day'`)

	// Clean up expired multipart uploads AND their temporary chunk directories on disk
	mpRows, err := w.pool.Query(ctx, `DELETE FROM multipart_uploads WHERE expires_at < NOW() RETURNING id::text`)
	if err == nil {
		defer mpRows.Close()
		for mpRows.Next() {
			var mpID string
			if mpRows.Scan(&mpID) == nil && mpID != "" {
				_ = os.RemoveAll(filepath.Join(os.TempDir(), "lumina_chunks", mpID))
				stats["expired_chunks"]++
			}
		}
	}

	gcRows, err := w.pool.Query(ctx, `
		SELECT id FROM storage_objects
		WHERE ref_count<=0 AND blob_deleted=FALSE AND updated_at<NOW()-INTERVAL '1 minute'
		LIMIT 100
	`)
	if err == nil {
		// Release the candidate-query connection before acquiring transactions.
		var ids []int64
		for gcRows.Next() {
			var id int64
			if gcRows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		err = gcRows.Err()
		gcRows.Close()
		if err == nil {
			for _, id := range ids {
				if w.collectGarbageObject(ctx, id) {
					stats["gc_objects"]++
				}
			}
		}
	}
	// Stale-pending requeue sweep: moderation advances only while the
	// separate worker container is up, and a task whose asynq retries
	// are exhausted dead-letters, leaving its image pending forever.
	// Re-enqueue objects still pending after ~10 minutes of silence so
	// a Redis/worker stall self-heals on the next 5-minute GC pass
	// instead of stranding uploads. Bounded to 50 per pass; updated_at
	// is bumped on re-enqueue so the same object is not picked up again
	// for another 10 minutes (the moderation verdict itself also bumps
	// updated_at). The admin moderation queue remains the manual
	// backstop for anything this cannot advance.
	stats["requeued_moderation"] = w.requeueStalePending(ctx)

	return stats
}

// purgeAssetsWhere permanently deletes the assets matching cond (a constant
// predicate over alias ua) in bounded batches, one transaction per batch,
// and revokes their public URLs. Blobs are left to the GC sweep.
func (w *BackgroundWorker) purgeAssetsWhere(ctx context.Context, cond string) int {
	const batch, maxBatches = 200, 25
	total := 0
	for i := 0; i < maxBatches; i++ {
		var ids []int64
		rows, err := w.pool.Query(ctx, `SELECT ua.id FROM user_assets ua WHERE `+cond+` ORDER BY ua.id LIMIT $1`, batch)
		if err != nil {
			log.Printf("[gc] select assets to purge: %v", err)
			return total
		}
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		if len(ids) == 0 {
			return total
		}
		purged, err := lifecycle.PurgeAssets(ctx, w.pool, `ua.id = ANY($1) AND `+cond, ids)
		if err != nil {
			log.Printf("[gc] purge assets: %v", err)
			return total
		}
		total += len(purged)
		refs := make([]AssetRef, 0, len(purged))
		for _, p := range purged {
			refs = append(refs, AssetRef{ShortCode: p.ShortCode, Engine: p.Engine, ObjectKey: p.ObjectKey})
		}
		w.RevokeAssets(refs...)
		if len(ids) < batch {
			return total
		}
	}
	return total
}

// requeueStalePending re-enqueues a bounded batch of moderation checks
// for objects stuck in 'pending' and returns how many were requeued.
func (w *BackgroundWorker) requeueStalePending(ctx context.Context) int {
	rows, err := w.pool.Query(ctx, `
		SELECT so.id, so.storage_engine, so.object_key, so.sha256, ua.short_code
		FROM storage_objects so
		JOIN user_assets ua ON ua.object_id = so.id AND ua.deleted_at IS NULL
		WHERE so.moderation_status = 'pending'
		  AND so.blob_deleted = FALSE
		  AND so.updated_at < NOW() - INTERVAL '10 minutes'
		ORDER BY so.updated_at ASC
		LIMIT 50
	`)
	if err != nil {
		log.Printf("[asynq] stale-pending sweep query failed: %v", err)
		return 0
	}
	defer rows.Close()
	requeued := 0
	for rows.Next() {
		var objectID int64
		var engine, key, sha, shortCode string
		if err := rows.Scan(&objectID, &engine, &key, &sha, &shortCode); err != nil {
			continue
		}
		imageURL := ""
		if drv, err := w.router.GetDriver(engine); err == nil {
			imageURL = drv.PublicURL(key)
		}
		if imageURL == "" && shortCode != "" && w.cfg != nil && w.cfg.CDNPublicURL != "" {
			imageURL = fmt.Sprintf("%s/raw/%s", strings.TrimRight(w.cfg.CDNPublicURL, "/"), shortCode)
		}
		if imageURL == "" {
			log.Printf("[asynq] stale-pending sweep: no fetchable URL for object %d, skipping", objectID)
			continue
		}
		if err := w.EnqueueModeration(ModerationPayload{
			ObjectID:  objectID,
			ImageURL:  imageURL,
			SHA256:    sha,
			Engine:    engine,
			ObjectKey: key,
		}); err != nil {
			log.Printf("[asynq] stale-pending sweep: requeue failed for object %d: %v", objectID, err)
			continue
		}
		// Throttle: do not pick this object up again for another 10 min.
		_, _ = w.pool.Exec(ctx, `UPDATE storage_objects SET updated_at = NOW() WHERE id = $1`, objectID)
		requeued++
	}
	if requeued > 0 {
		log.Printf("[asynq] stale-pending sweep requeued %d moderation checks", requeued)
	}
	return requeued
}

// cleanupExpiredIntents removes expired upload intents together with the
// staging blobs their presigned PUTs may have written. A completed intent's
// staging blob was already moved away by UploadComplete, so only incomplete
// intents need a storage delete. If the delete fails (storage temporarily
// unreachable) the row is kept and retried on the next pass, for up to
// 7 days; after that, or when the engine no longer exists, the row is
// dropped so it cannot accumulate forever. Returns how many staging blobs
// were removed.
func (w *BackgroundWorker) cleanupExpiredIntents(ctx context.Context) int {
	rows, err := w.pool.Query(ctx, `
		SELECT id::text, object_key, storage_engine, completed,
		       intent_expires_at < NOW() - INTERVAL '7 days'
		FROM upload_intents
		WHERE intent_expires_at < NOW() - INTERVAL '1 hour'
		ORDER BY intent_expires_at
		LIMIT 500
	`)
	if err != nil {
		return 0
	}
	type intent struct {
		id, key, engine   string
		completed, tooOld bool
	}
	var expired []intent
	for rows.Next() {
		var it intent
		if rows.Scan(&it.id, &it.key, &it.engine, &it.completed, &it.tooOld) == nil {
			expired = append(expired, it)
		}
	}
	rows.Close()

	removed := 0
	for _, it := range expired {
		if !it.completed && it.key != "" {
			driver, err := w.router.GetDriver(it.engine)
			if err == nil {
				if err := driver.Delete(ctx, it.key); err != nil {
					log.Printf("[gc] failed deleting staging blob %s:%s: %v", it.engine, it.key, err)
					if !it.tooOld {
						continue
					}
				} else {
					removed++
				}
			}
		}
		_, _ = w.pool.Exec(ctx, `DELETE FROM upload_intents WHERE id = $1::uuid AND completed = $2`, it.id, it.completed)
	}
	return removed
}

// collectGarbageObject rechecks references while holding the object row lock.
// Uploads acquire that same lock before linking; migrations share the advisory
// lock, so a stale GC candidate cannot delete a newly used or migrating blob.
func (w *BackgroundWorker) collectGarbageObject(ctx context.Context, id int64) bool {
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return false
	}
	defer tx.Rollback(ctx)
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, -id).Scan(&locked); err != nil || !locked {
		return false
	}
	var engine, key, moderation string
	if err := tx.QueryRow(ctx, `
		SELECT storage_engine,object_key,moderation_status FROM storage_objects so
		WHERE id=$1 AND ref_count<=0 AND blob_deleted=FALSE
		AND updated_at<NOW()-INTERVAL '1 minute'
		AND NOT EXISTS(SELECT 1 FROM user_assets WHERE object_id=so.id)
		FOR UPDATE OF so
	`, id).Scan(&engine, &key, &moderation); err != nil {
		return false
	}
	driver, err := w.router.GetDriver(engine)
	if err != nil {
		log.Printf("[gc] storage unavailable for %s:%s: %v", engine, key, err)
		return false
	}
	if err := driver.Delete(ctx, key); err != nil {
		log.Printf("[gc] failed deleting %s:%s: %v", engine, key, err)
		return false
	}
	if moderation == "blocked" {
		_, err = tx.Exec(ctx, `UPDATE storage_objects SET blob_deleted=TRUE,updated_at=NOW() WHERE id=$1`, id)
	} else {
		_, err = tx.Exec(ctx, `DELETE FROM storage_objects WHERE id=$1`, id)
	}
	if err != nil {
		return false
	}
	return tx.Commit(ctx) == nil
}

// FormatNotificationBody adapts Lumina event JSON into Telegram / Feishu / DingTalk / WeCom cards or keeps raw JSON.
func FormatNotificationBody(targetURL, provider, chatID string, rawPayload []byte) []byte {
	p := strings.ToLower(strings.TrimSpace(provider))
	u := strings.ToLower(targetURL)
	if p == "" || p == "auto" {
		switch {
		case strings.Contains(u, "api.telegram.org"):
			p = "telegram"
		case strings.Contains(u, "open.feishu.cn") || strings.Contains(u, "open.larksuite.com"):
			p = "feishu"
		case strings.Contains(u, "oapi.dingtalk.com"):
			p = "dingtalk"
		case strings.Contains(u, "qyapi.weixin.qq.com"):
			p = "wecom"
		default:
			p = "generic"
		}
	}
	if p == "generic" {
		return rawPayload
	}
	var wp WebhookPayload
	_ = json.Unmarshal(rawPayload, &wp)
	event := wp.Event
	if event == "" {
		event = "lumina.notify"
	}
	text := fmt.Sprintf("Lumina 通知 [%s]\n文件: %s\n大小: %d B\n直链: %s", event, wp.Filename, wp.SizeBytes, wp.DirectURL)
	switch p {
	case "telegram":
		out, _ := json.Marshal(map[string]any{
			"chat_id": chatID,
			"text":    text,
		})
		return out
	case "feishu":
		out, _ := json.Marshal(map[string]any{
			"msg_type": "text",
			"content":  map[string]string{"text": text},
		})
		return out
	case "dingtalk":
		out, _ := json.Marshal(map[string]any{
			"msgtype": "text",
			"text":    map[string]string{"content": text},
		})
		return out
	case "wecom":
		out, _ := json.Marshal(map[string]any{
			"msgtype": "text",
			"text":    map[string]string{"content": text},
		})
		return out
	default:
		return rawPayload
	}
}
