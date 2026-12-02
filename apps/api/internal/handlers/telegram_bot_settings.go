package handlers

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/worker"
)

// telegramBotTokenMask stands in for a saved bot token in admin responses.
// Sending it back (or omitting bot_token) keeps the saved token; an empty
// string clears it; anything else replaces it.
const telegramBotTokenMask = "********"

// loadTelegramBotSettings returns the decrypted 'telegram_bot' record (the
// zero value when none is saved). Decryption failures wrap errStoredSecret
// and still return the plaintext fields.
func (s *Server) loadTelegramBotSettings(ctx context.Context) (worker.TelegramBotSettings, error) {
	raw, err := s.Queries.GetSiteSettingRaw(ctx, "telegram_bot")
	if errors.Is(err, pgx.ErrNoRows) {
		return worker.TelegramBotSettings{}, nil
	}
	if err != nil {
		return worker.TelegramBotSettings{}, err
	}
	n, err := worker.DecodeTelegramBotSettings(raw, s.secretKeyring())
	if errors.Is(err, worker.ErrTelegramBotCredentials) {
		return n, storedSecretError("site_settings.telegram_bot", err)
	}
	return n, err
}

// publicTelegramBotSettings is the admin view: the token is never
// returned, only masked; the whitelist is shown so it can be edited.
func (s *Server) publicTelegramBotSettings(ctx context.Context) map[string]any {
	n, err := s.loadTelegramBotSettings(ctx)
	out := map[string]any{
		"enabled":       n.Enabled,
		"bot_token":     "",
		"bot_token_set": n.BotToken != "",
		"chat_ids":      n.ChatIDs,
	}
	if n.BotToken != "" {
		out["bot_token"] = telegramBotTokenMask
	}
	if err != nil {
		out["error"] = loadErrMessage(err, "读取 TG 机器人配置失败")
	}
	return out
}

func validTelegramBotToken(token string) bool {
	if token == "" || len(token) > 4096 || strings.ContainsAny(token, " \r\n\x00") {
		return false
	}
	// Bot tokens look like "123456:AAE...": numeric id, colon, secret.
	parts := strings.SplitN(token, ":", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	if _, err := strconv.ParseInt(parts[0], 10, 64); err != nil {
		return false
	}
	return true
}

func validTelegramChatIDs(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return true
	}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, err := strconv.ParseInt(part, 10, 64); err != nil {
			return false
		}
	}
	return true
}

func (s *Server) saveTelegramBotSettings(w http.ResponseWriter, r *http.Request, body map[string]any) {
	var n worker.TelegramBotSettings
	var tokenPresent bool
	enabledPresent := false
	if v, ok := body["enabled"]; ok {
		enabled, isBool := v.(bool)
		if !isBool {
			writeErr(w, http.StatusBadRequest, "enabled 需为 true 或 false")
			return
		}
		n.Enabled = enabled
		enabledPresent = true
	}
	tokenStr := ""
	if v, ok := body["bot_token"]; ok && v != nil {
		str, isStr := v.(string)
		if !isStr || len(str) > 4096 || strings.ContainsAny(str, "\r\n\x00") {
			writeErr(w, http.StatusBadRequest, "Bot Token 需为单行文本（最多 4096 字符）")
			return
		}
		tokenStr = strings.TrimSpace(str)
		tokenPresent = true
	}
	if v, ok := body["chat_ids"]; ok && v != nil {
		str, isStr := v.(string)
		if !isStr || len(str) > 4096 || strings.ContainsAny(str, "\r\n\x00") {
			writeErr(w, http.StatusBadRequest, "Chat ID 需为单行文本（最多 4096 字符）")
			return
		}
		n.ChatIDs = strings.TrimSpace(str)
	}
	if !validTelegramChatIDs(n.ChatIDs) {
		writeErr(w, http.StatusBadRequest, "Chat ID 需为逗号分隔的数字，例如 123456789, -1001234567890")
		return
	}
	if tokenPresent && tokenStr != "" && tokenStr != telegramBotTokenMask && !validTelegramBotToken(tokenStr) {
		writeErr(w, http.StatusBadRequest, "Bot Token 格式不对，应为 BotFather 给的 token（数字 ID + 冒号 + 密钥）")
		return
	}
	// Omitted fields keep the saved values: a partial save must not
	// silently disable the bot or wipe the token/whitelist.
	current, err := s.loadTelegramBotSettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, loadErrMessage(err, "读取 TG 机器人配置失败"))
		return
	}
	if !enabledPresent {
		n.Enabled = current.Enabled
	}
	if _, ok := body["chat_ids"]; !ok {
		n.ChatIDs = current.ChatIDs
	}
	if !tokenPresent || tokenStr == telegramBotTokenMask {
		n.BotToken = current.BotToken
	} else {
		n.BotToken = tokenStr
	}
	if n.Enabled && n.BotToken == "" {
		writeErr(w, http.StatusBadRequest, "启用 TG 机器人上传需要先填写 Bot Token")
		return
	}
	raw, err := worker.EncodeTelegramBotSettings(n, s.secretKeyring())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "保存 TG 机器人配置失败：无法加密密钥")
		return
	}
	if err := s.Queries.UpsertSiteSetting(r.Context(), "telegram_bot", raw); err != nil {
		writeErr(w, http.StatusInternalServerError, "save setting failed")
		return
	}
	// Audit without the token.
	audit := map[string]any{
		"enabled":       n.Enabled,
		"chat_ids":      n.ChatIDs,
		"bot_token_set": n.BotToken != "",
	}
	p := middleware.PrincipalFromCtx(r.Context())
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "admin.settings.update", "site_settings", "telegram_bot", audit, middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// AdminTestTelegramBot validates a bot token by calling Telegram getMe and
// returns the bot username. The token comes from the form when provided,
// otherwise from the saved settings.
func (s *Server) AdminTestTelegramBot(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BotToken string `json:"bot_token"`
	}
	_ = decodeJSON(r, &req)
	token := strings.TrimSpace(req.BotToken)
	if token == "" || token == telegramBotTokenMask {
		n, err := s.loadTelegramBotSettings(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, loadErrMessage(err, "读取 TG 机器人配置失败"))
			return
		}
		token = n.BotToken
	}
	if token == "" {
		writeErr(w, http.StatusBadRequest, "请先填写 Bot Token")
		return
	}
	username, err := worker.TelegramGetMe(r.Context(), token)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "连接 Telegram 失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": username})
}
