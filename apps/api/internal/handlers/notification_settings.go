package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"

	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/worker"
)

// notificationSecretMask stands in for a saved webhook secret in admin
// responses. Sending it back (or omitting webhook_secret) keeps the saved
// secret; an empty string clears it; anything else replaces it.
const notificationSecretMask = "********"

// loadNotificationSettings returns the decrypted 'notifications' record (the
// zero value when none is saved). Decryption failures wrap errStoredSecret
// and still return the plaintext fields.
func (s *Server) loadNotificationSettings(ctx context.Context) (worker.NotificationSettings, error) {
	raw, err := s.Queries.GetSiteSettingRaw(ctx, "notifications")
	if errors.Is(err, pgx.ErrNoRows) {
		return worker.NotificationSettings{}, nil
	}
	if err != nil {
		return worker.NotificationSettings{}, err
	}
	n, err := worker.DecodeNotificationSettings(raw, s.secretKeyring())
	if errors.Is(err, worker.ErrNotificationCredentials) {
		return n, storedSecretError("site_settings.notifications", err)
	}
	return n, err
}

// publicNotificationSettings is the admin view: the webhook URL is shown so
// it can be edited, the secret is masked.
func (s *Server) publicNotificationSettings(ctx context.Context) map[string]any {
	n, err := s.loadNotificationSettings(ctx)
	out := map[string]any{
		"provider":           n.Provider,
		"webhook_url":        n.WebhookURL,
		"webhook_secret":     "",
		"webhook_secret_set": n.WebhookSecret != "",
		"telegram_chat_id":   n.TelegramChatID,
	}
	if n.WebhookSecret != "" {
		out["webhook_secret"] = notificationSecretMask
	}
	if err != nil {
		out["error"] = loadErrMessage(err, "读取推送配置失败")
	}
	return out
}

func (s *Server) saveNotificationSettings(w http.ResponseWriter, r *http.Request, body map[string]any) {
	field := func(name string) (string, bool, bool) {
		v, present := body[name]
		if !present || v == nil {
			return "", false, true
		}
		str, ok := v.(string)
		return strings.TrimSpace(str), true, ok && len(str) <= 4096 && !strings.ContainsAny(str, "\r\n\x00")
	}
	var n worker.NotificationSettings
	var secretPresent bool
	var ok [4]bool
	n.Provider, _, ok[0] = field("provider")
	n.WebhookURL, _, ok[1] = field("webhook_url")
	n.WebhookSecret, secretPresent, ok[2] = field("webhook_secret")
	n.TelegramChatID, _, ok[3] = field("telegram_chat_id")
	if !ok[0] || !ok[1] || !ok[2] || !ok[3] {
		writeErr(w, http.StatusBadRequest, "推送配置字段需为单行文本（最多 4096 字符）")
		return
	}
	if n.WebhookURL != "" {
		u, err := url.Parse(n.WebhookURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			writeErr(w, http.StatusBadRequest, "推送地址必须为有效的 http(s) URL")
			return
		}
	}
	if !secretPresent || n.WebhookSecret == notificationSecretMask {
		current, err := s.loadNotificationSettings(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, loadErrMessage(err, "读取推送配置失败"))
			return
		}
		n.WebhookSecret = current.WebhookSecret
	}
	raw, err := worker.EncodeNotificationSettings(n, s.secretKeyring())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "保存推送配置失败：无法加密密钥")
		return
	}
	if err := s.Queries.UpsertSiteSetting(r.Context(), "notifications", raw); err != nil {
		writeErr(w, http.StatusInternalServerError, "save setting failed")
		return
	}
	// Audit without credentials: the URL itself may embed a bot token.
	audit := map[string]any{
		"provider":           n.Provider,
		"telegram_chat_id":   n.TelegramChatID,
		"webhook_url_set":    n.WebhookURL != "",
		"webhook_secret_set": n.WebhookSecret != "",
	}
	if u, err := url.Parse(n.WebhookURL); err == nil && u.Host != "" {
		audit["webhook_host"] = u.Hostname()
	}
	p := middleware.PrincipalFromCtx(r.Context())
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "admin.settings.update", "site_settings", "notifications", audit, middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
