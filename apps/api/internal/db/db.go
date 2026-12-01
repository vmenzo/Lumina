package db

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"lumina-imagehost/internal/config"
)

func Connect(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 25
	cfg.MinConns = 2
	cfg.MaxConnLifetime = 30 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// RecordDailyStat increments daily upload/view/bytes counters for analytics charts.
func RecordDailyStat(ctx context.Context, pool *pgxpool.Pool, userID *int64, uploads, views, bytesUploaded int64) {
	var uid int64
	if userID != nil {
		uid = *userID
	}
	_, _ = pool.Exec(ctx, `
		INSERT INTO daily_stats (stat_date, user_id, uploads, views, bytes_uploaded)
		VALUES (CURRENT_DATE, $1, $2, $3, $4)
		ON CONFLICT (stat_date, user_id)
		DO UPDATE SET
			uploads = daily_stats.uploads + EXCLUDED.uploads,
			views = daily_stats.views + EXCLUDED.views,
			bytes_uploaded = daily_stats.bytes_uploaded + EXCLUDED.bytes_uploaded
	`, uid, uploads, views, bytesUploaded)
}

// BootstrapAdmin ensures the initial administrator user exists on first
// boot. The schema must already be migrated (see Migrate).
func BootstrapAdmin(ctx context.Context, pool *pgxpool.Pool, cfg *config.Config) error {
	var count int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	if len(cfg.AdminPassword) < 12 || len(cfg.AdminPassword) > 72 || cfg.AdminPassword == "ChangeMe_StrongPass123!" {
		return fmt.Errorf("ADMIN_PASSWORD must be a custom password of 12–72 bytes for initial setup; run make init")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(cfg.AdminPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	// ON CONFLICT without a target covers both unique constraints (email
	// and username): either one colliding must not crash startup with a
	// unique-violation error. The RowsAffected check below distinguishes
	// "another process just created the admin" from "the configured
	// identity is taken by an ordinary user".
	tag, err := pool.Exec(ctx, `
		INSERT INTO users (username, email, password_hash, role, default_engine, email_verified)
		VALUES ($1, $2, $3, 'admin', 'smart', TRUE)
		ON CONFLICT DO NOTHING
	`, cfg.AdminUsername, cfg.AdminEmail, string(hash))
	if err != nil {
		return fmt.Errorf("bootstrap admin: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// The insert hit a conflict: either another process just
		// created the admin, or ADMIN_EMAIL / ADMIN_USERNAME is already
		// registered by an ordinary user. Never report success in the
		// latter case.
		var recount int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&recount); err != nil {
			return err
		}
		if recount == 0 {
			return fmt.Errorf("cannot create initial admin: ADMIN_EMAIL %s or ADMIN_USERNAME %s is already registered by an existing non-admin user", cfg.AdminEmail, cfg.AdminUsername)
		}
		return nil
	}
	log.Printf("[bootstrap] created initial admin account: %s (%s)", cfg.AdminUsername, cfg.AdminEmail)

	// Sync initial R2/Local settings from env into site_settings
	storageCfg, _ := json.Marshal(map[string]any{
		"default_engine":           "smart",
		"smart_route_threshold_mb": cfg.SmartRouteThresholdMB,
		"local_enabled":            cfg.LocalEnabled,
		"r2_enabled":               cfg.R2Enabled,
		"r2_public_url":            cfg.R2PublicURL,
	})
	_, _ = pool.Exec(ctx, `
		INSERT INTO site_settings(key, value) VALUES ('storage', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, storageCfg)

	return nil
}

func WriteAudit(ctx context.Context, pool *pgxpool.Pool, userID *int64, username, action, targetType, targetID string, detail any, ip string) {
	b, _ := json.Marshal(detail)
	_, _ = pool.Exec(ctx, `
		INSERT INTO audit_logs (user_id, username, action, target_type, target_id, detail, ip_address)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, userID, username, action, targetType, targetID, b, ip)
}
