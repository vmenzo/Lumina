package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/mail"
	"lumina-imagehost/internal/middleware"
)

func (s *Server) loadMailSettings(ctx context.Context) (mail.Settings, error) {
	settings := mail.DefaultSettings(s.Cfg)
	raw, err := s.Queries.GetSiteSettingRaw(ctx, "smtp")
	if errors.Is(err, pgx.ErrNoRows) {
		return settings, nil
	}
	if err != nil {
		return mail.Settings{}, err
	}
	// A saved empty password overrides an environment password as well.
	settings.Password = ""
	if err := json.Unmarshal(raw, &settings); err != nil {
		return mail.Settings{}, err
	}
	// The stored password is encrypted. On failure the other fields are still
	// returned (with no password) so an admin can replace the password.
	if settings.Password, err = s.openSecret("site_settings.smtp.password", settings.Password); err != nil {
		return settings, err
	}
	return settings, nil
}

// encodeMailSettings is the stored form of settings, with the password encrypted.
func (s *Server) encodeMailSettings(settings mail.Settings) ([]byte, error) {
	var err error
	if settings.Password, err = s.sealSecret("site_settings.smtp.password", settings.Password); err != nil {
		return nil, err
	}
	return json.Marshal(settings)
}

func (s *Server) AdminGetMailSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	settings, err := s.loadMailSettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, loadErrMessage(err, "读取 SMTP 配置失败"))
		return
	}
	writeJSON(w, http.StatusOK, settings.Public())
}

type mailSettingsRequest struct {
	mail.SettingsUpdate
	To string `json:"to"`
}

func (s *Server) mailSettingsFromRequest(w http.ResponseWriter, r *http.Request) (mail.Settings, string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
	var update mailSettingsRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&update); err != nil {
		writeErr(w, http.StatusBadRequest, "无效的 SMTP 配置")
		return mail.Settings{}, "", false
	}
	current, err := s.loadMailSettings(r.Context())
	// An undecryptable stored password only blocks requests that would reuse it.
	replacesPassword := update.ClearPassword || (update.Password != nil && *update.Password != "")
	if err != nil && !(errors.Is(err, errStoredSecret) && replacesPassword) {
		writeErr(w, http.StatusInternalServerError, loadErrMessage(err, "读取 SMTP 配置失败"))
		return mail.Settings{}, "", false
	}
	settings, err := current.Apply(update.SettingsUpdate)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return mail.Settings{}, "", false
	}
	return settings, strings.TrimSpace(update.To), true
}

func (s *Server) AdminSaveMailSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	settings, _, ok := s.mailSettingsFromRequest(w, r)
	if !ok {
		return
	}
	raw, err := s.encodeMailSettings(settings)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "保存 SMTP 配置失败：无法加密密码")
		return
	}
	if err := s.Queries.UpsertSiteSetting(r.Context(), "smtp", raw); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存 SMTP 配置失败")
		return
	}
	p := middleware.PrincipalFromCtx(r.Context())
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "admin.settings.update", "site_settings", "smtp", settings.Public(), middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, settings.Public())
}

// Test the current draft without saving it, even when delivery is disabled.
func (s *Server) AdminTestMail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	settings, to, ok := s.mailSettingsFromRequest(w, r)
	if !ok {
		return
	}
	if to == "" {
		to = s.Cfg.AdminEmail
	}
	if err := mail.ValidateAddress(to); err != nil {
		writeErr(w, http.StatusBadRequest, "请填写有效的测试收件邮箱")
		return
	}
	settings.Enabled = true
	var err error
	settings, err = settings.Apply(mail.SettingsUpdate{})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	started := time.Now()
	if err := mail.SendHTML(r.Context(), settings, to, "Lumina 光匣 - SMTP 邮件服务测试", "<p>你的 Lumina 光匣 SMTP 邮件服务测试已成功提交。</p>"); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	p := middleware.PrincipalFromCtx(r.Context())
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "admin.mail.test", "smtp", to, map[string]any{"ok": true}, middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "to": to, "elapsed_ms": time.Since(started).Milliseconds()})
}
