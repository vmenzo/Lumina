package handlers

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"

	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/mail"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/security"
)

// sendVerificationEmail reserves a 6-digit code, mails it, and activates it.
// It mirrors the password-reset flow: the code is HMAC-stored, the pending
// row is only activated after the mail actually goes out, and a failed send
// deletes the pending row so no undelivered code can ever be used.
// The returned mailSent is false when SMTP is unavailable or the send fails;
// the account itself is untouched either way, so the user can retry later.
func (s *Server) sendVerificationEmail(r *http.Request, userID int64, email, username string) (mailSent bool, resendAfter int, err error) {
	code := randomDigits(6)
	hashHex := security.HashResetCode(s.Cfg.LocalSignSecret, code)
	pending, err := security.ReserveEmailVerification(r.Context(), s.Pool, userID, email, hashHex)
	if err != nil {
		return false, 0, err
	}
	if pending == nil {
		// Cooling down: the last code is still the valid one.
		return false, security.EmailVerificationCooldownSeconds, nil
	}
	settings, settingsErr := s.loadMailSettings(r.Context())
	if settingsErr != nil {
		_, _ = s.Pool.Exec(r.Context(), `DELETE FROM email_verification_codes WHERE id = $1 AND delivered=FALSE`, pending.ID)
		return false, 0, settingsErr
	}
	htmlBody := fmt.Sprintf(`
		<div style="font-family:sans-serif;max-width:480px;margin:0 auto;padding:24px;">
			<h2 style="margin:0 0 12px;">Lumina 光匣 · 注册邮箱验证码</h2>
			<p>你好 <strong>%s</strong>，欢迎注册，验证码为：</p>
			<div style="font-size:28px;font-weight:bold;letter-spacing:6px;padding:16px;background:#f4f4f5;border-radius:12px;text-align:center;margin:16px 0;">%s</div>
			<p style="color:#71717a;font-size:12px;">验证码 30 分钟内有效，最多尝试 5 次，完成验证后即可登录；如非本人操作请忽略此邮件。</p>
		</div>
	`, html.EscapeString(username), code)
	if err := mail.SendHTML(r.Context(), settings, email, "Lumina 光匣 - 注册邮箱验证码", htmlBody); err != nil {
		_, _ = s.Pool.Exec(r.Context(), `DELETE FROM email_verification_codes WHERE id = $1 AND delivered=FALSE`, pending.ID)
		return false, 0, err
	}
	if err := security.ActivateEmailVerification(r.Context(), s.Pool, pending); err != nil {
		if errors.Is(err, security.ErrEmailAlreadyVerified) {
			return true, 0, nil
		}
		return false, 0, err
	}
	return true, 0, nil
}

// SendEmailVerification (re)issues the registration verification code for
// an unverified account. Unknown emails and already-verified accounts get
// the same generic reply, so the endpoint does not reveal who is registered.
func (s *Server) SendEmailVerification(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := decodeJSON(r, &req); err != nil || mail.ValidateAddress(strings.ToLower(strings.TrimSpace(req.Email))) != nil {
		writeErr(w, http.StatusBadRequest, "请输入有效的注册邮箱")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))

	var uid int64
	var username string
	var verified bool
	err := s.Pool.QueryRow(r.Context(), `SELECT id, username, email_verified FROM users WHERE LOWER(email) = $1 AND status = 'active'`, email).Scan(&uid, &username, &verified)
	if err != nil {
		// Unknown email (or an inactive account): same reply as success.
		writeVerificationSent(w, 0)
		return
	}
	if verified {
		writeVerificationSent(w, 0)
		return
	}
	mailSent, resendAfter, err := s.sendVerificationEmail(r, uid, email, username)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "邮件发送失败，请稍后重试或联系管理员")
		return
	}
	if !mailSent && resendAfter > 0 {
		writeVerificationSent(w, resendAfter)
		return
	}
	if !mailSent {
		writeErr(w, http.StatusServiceUnavailable, "邮件发送失败，请稍后重试或联系管理员")
		return
	}
	writeVerificationSent(w, 0)
}

func writeVerificationSent(w http.ResponseWriter, resendAfter int) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "如果邮箱已注册且尚未验证，请查收验证码；60 秒后可重发", "resend_after_seconds": resendAfter})
}

// VerifyEmail validates the 6-digit code, marks the email verified, and
// signs the user in directly, so a fresh registration needs no second login.
func (s *Server) VerifyEmail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := decodeJSON(r, &req); err != nil || !security.ValidResetCode(strings.TrimSpace(req.Code)) || mail.ValidateAddress(strings.ToLower(strings.TrimSpace(req.Email))) != nil {
		writeErr(w, http.StatusBadRequest, "请填写有效邮箱和 6 位数字验证码")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	hashHex := security.HashResetCode(s.Cfg.LocalSignSecret, strings.TrimSpace(req.Code))

	uid, err := security.ConsumeEmailVerification(r.Context(), s.Pool, email, hashHex)
	if errors.Is(err, security.ErrEmailAlreadyVerified) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "email_verified": true, "message": "该邮箱已完成验证，请直接登录"})
		return
	}
	if errors.Is(err, security.ErrInvalidEmailVerification) {
		writeErr(w, http.StatusBadRequest, security.ErrInvalidEmailVerification.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "验证失败，请稍后重试")
		return
	}
	var username, role string
	if err := s.Pool.QueryRow(r.Context(), `SELECT username, role FROM users WHERE id = $1`, uid).Scan(&username, &role); err != nil {
		writeErr(w, http.StatusInternalServerError, "验证成功但读取账号失败，请直接登录")
		return
	}
	db.WriteAudit(r.Context(), s.Pool, &uid, username, "user.email.verify", "user", fmt.Sprint(uid), map[string]any{}, middleware.ClientIP(r))
	s.issueSessionResponse(w, r, uid, username, role)
}
