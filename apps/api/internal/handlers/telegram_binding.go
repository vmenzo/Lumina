package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/worker"
)

// Telegram binding endpoints: a user generates a one-time bind code in
// their profile page and sends "/bind <code>" to the bot, linking that
// Telegram chat to their account. Pictures sent afterwards are stored
// under their own account (private).

// GetMyTelegramBinding returns the current user's Telegram binding, if any.
func (s *Server) GetMyTelegramBinding(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	b, err := worker.GetTelegramBindingByUser(r.Context(), s.Pool, p.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取 Telegram 绑定失败")
		return
	}
	if b == nil {
		writeJSON(w, http.StatusOK, map[string]any{"bound": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bound":             true,
		"chat_id":           b.ChatID,
		"telegram_username": b.TelegramUsername,
		"created_at":        b.CreatedAt,
	})
}

// CreateTelegramBindCode issues a fresh one-time bind code for the user.
// The code is shown exactly once in the response; the server only stores
// its HMAC. During the cooldown the response reports how long to wait.
func (s *Server) CreateTelegramBindCode(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	code, expiresAt, resendAfter, err := worker.GenerateTelegramBindCode(r.Context(), s.Pool, s.Cfg.LocalSignSecret, p.UserID)
	if errors.Is(err, worker.ErrTelegramBindCooldown) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":                "绑定码刚生成过，请稍后再试",
			"resend_after_seconds": resendAfter,
		})
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "生成绑定码失败，请稍后重试")
		return
	}
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "user.telegram.bind_code", "user", strconv.FormatInt(p.UserID, 10), map[string]any{}, middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"code":       code,
		"expires_at": expiresAt,
	})
}

// UnbindMyTelegram removes the current user's Telegram binding (and
// invalidates their outstanding bind codes).
func (s *Server) UnbindMyTelegram(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	bound, err := worker.UnbindTelegramByUser(r.Context(), s.Pool, p.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "解绑失败，请稍后重试")
		return
	}
	if bound {
		db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "user.telegram.unbind", "user", strconv.FormatInt(p.UserID, 10), map[string]any{}, middleware.ClientIP(r))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bound": false, "was_bound": bound})
}

// AdminListTelegramBindings lists every Telegram binding with the linked
// account's username, newest first.
func (s *Server) AdminListTelegramBindings(w http.ResponseWriter, r *http.Request) {
	list, err := worker.ListTelegramBindings(r.Context(), s.Pool)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取 Telegram 绑定列表失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bindings": list})
}

// AdminUnbindTelegram removes one chat's binding. The chat id comes from
// the URL path.
func (s *Server) AdminUnbindTelegram(w http.ResponseWriter, r *http.Request) {
	chatID, err := strconv.ParseInt(chi.URLParam(r, "chatId"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Chat ID 不对")
		return
	}
	bound, err := worker.UnbindTelegramByChat(r.Context(), s.Pool, chatID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "解绑失败，请稍后重试")
		return
	}
	p := middleware.PrincipalFromCtx(r.Context())
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "admin.telegram.unbind", "telegram_binding", strconv.FormatInt(chatID, 10), map[string]any{"was_bound": bound}, middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "was_bound": bound})
}
