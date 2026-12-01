package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"lumina-imagehost/internal/ai"
	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/middleware"
)

// Read settings for each request so changes take effect across API instances
// without mutating the shared environment configuration.
func (s *Server) loadAISettings(ctx context.Context) (ai.Settings, error) {
	settings := ai.DefaultSettings(s.Cfg)
	raw, err := s.Queries.GetSiteSettingRaw(ctx, "ai")
	if errors.Is(err, pgx.ErrNoRows) {
		return settings, nil
	}
	if err != nil {
		return ai.Settings{}, err
	}
	// Decode a full saved record: an explicitly cleared key must not fall back
	// to an environment key on the next request.
	settings.APIKey = ""
	if err := json.Unmarshal(raw, &settings); err != nil {
		return ai.Settings{}, err
	}
	// The stored key is encrypted. On failure the other fields are still
	// returned (with no key) so an admin can replace the key.
	if settings.APIKey, err = s.openSecret("site_settings.ai.api_key", settings.APIKey); err != nil {
		return settings, err
	}
	return settings, nil
}

// encodeAISettings is the stored form of settings, with the key encrypted.
func (s *Server) encodeAISettings(settings ai.Settings) ([]byte, error) {
	var err error
	if settings.APIKey, err = s.sealSecret("site_settings.ai.api_key", settings.APIKey); err != nil {
		return nil, err
	}
	return json.Marshal(settings)
}

func (s *Server) AdminGetAISettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	settings, err := s.loadAISettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, loadErrMessage(err, "读取 AI 配置失败"))
		return
	}
	writeJSON(w, http.StatusOK, settings.Public())
}

func (s *Server) aiSettingsFromRequest(w http.ResponseWriter, r *http.Request) (ai.Settings, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
	var update ai.SettingsUpdate
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&update); err != nil {
		writeErr(w, http.StatusBadRequest, "无效的 AI 配置")
		return ai.Settings{}, false
	}
	current, err := s.loadAISettings(r.Context())
	// An undecryptable stored key only blocks requests that would reuse it.
	replacesKey := update.ClearAPIKey || (update.APIKey != nil && strings.TrimSpace(*update.APIKey) != "")
	if err != nil && !(errors.Is(err, errStoredSecret) && replacesKey) {
		writeErr(w, http.StatusInternalServerError, loadErrMessage(err, "读取 AI 配置失败"))
		return ai.Settings{}, false
	}
	settings, err := current.Apply(update)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return ai.Settings{}, false
	}
	return settings, true
}

func (s *Server) AdminSaveAISettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	settings, ok := s.aiSettingsFromRequest(w, r)
	if !ok {
		return
	}
	raw, err := s.encodeAISettings(settings)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "保存 AI 配置失败：无法加密密钥")
		return
	}
	if err := s.Queries.UpsertSiteSetting(r.Context(), "ai", raw); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存 AI 配置失败")
		return
	}
	p := middleware.PrincipalFromCtx(r.Context())
	// Audit only the public representation, never the submitted secret.
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "admin.settings.update", "site_settings", "ai", settings.Public(), middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, settings.Public())
}

func (s *Server) AdminTestAI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	settings, ok := s.aiSettingsFromRequest(w, r)
	if !ok {
		return
	}
	started := time.Now()
	if err := ai.TestConnection(r.Context(), settings); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "elapsed_ms": time.Since(started).Milliseconds(), "model": settings.Model,
	})
}
