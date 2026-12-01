package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/models"
	"lumina-imagehost/internal/security"
)

// verifyTOTPOnce verifies a TOTP code and marks it used, so an intercepted
// code cannot be replayed inside its 90-second validity window (±1 step).
// A Redis failure fails open to avoid locking users out when Redis is down;
// the window is short and login is rate-limited.
func (s *Server) verifyTOTPOnce(ctx context.Context, userID int64, secret, code string) bool {
	if !security.VerifyTOTP(secret, code) {
		return false
	}
	if s.Redis == nil {
		return true
	}
	key := fmt.Sprintf("totp_used:%d:%s", userID, strings.TrimSpace(code))
	ok, err := s.Redis.SetNX(ctx, key, "1", 90*time.Second).Result()
	if err != nil {
		return true
	}
	return ok
}

// dummyPasswordHash is a bcrypt hash of a password nobody knows, used only
// to keep login timing identical for unknown identifiers.
const dummyPasswordHash = "$2a$10$rmeetKqbUJLp9OKx4UcxwOOteFpYUTJFaCnDuupNNVO/KN68I7pA6"

func (s *Server) Register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username   string `json:"username"`
		Email      string `json:"email"`
		Password   string `json:"password"`
		InviteCode string `json:"invite_code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json payload")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if len(req.Username) < 3 || len(req.Username) > 32 || !security.ValidPassword(req.Password) || len(req.Email) > 128 || !strings.Contains(req.Email, "@") {
		writeErr(w, http.StatusBadRequest, "用户名需为 3–32 字节，密码需为 8–72 字节且包含字母和数字，邮箱需合法")
		return
	}
	// Usernames appear in public URLs (/u/<username>) and storage paths,
	// so they must be URL/path-safe (no "/" or "..").
	for _, c := range req.Username {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			writeErr(w, http.StatusBadRequest, "用户名仅可使用字母、数字、下划线、连字符和点")
			return
		}
	}
	// The unique indexes are case-sensitive, so "Alice" and "alice" could
	// both register and then collide everywhere usernames are compared
	// case-insensitively (login, /u/ profile, storage paths). Reject a
	// case-insensitive duplicate up front.
	var clash int
	if err := s.Pool.QueryRow(r.Context(), `SELECT COUNT(*) FROM users WHERE LOWER(username) = LOWER($1) OR LOWER(email) = LOWER($2)`, req.Username, req.Email).Scan(&clash); err == nil && clash > 0 {
		writeErr(w, http.StatusConflict, "用户名或邮箱已被占用")
		return
	}

	general := s.getSiteSetting(r.Context(), "general")
	if allow, ok := general["allow_registration"].(bool); ok && !allow {
		writeErr(w, http.StatusForbidden, "管理员已关闭新用户注册")
		return
	}
	requireInvite, _ := general["require_invite_code"].(bool)
	assignedRole := "user"

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to hash password")
		return
	}

	// Use a transaction so invite code usage is rolled back if user creation fails
	tx, err := s.Pool.Begin(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to start transaction")
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	if requireInvite || strings.TrimSpace(req.InviteCode) != "" {
		code := strings.TrimSpace(req.InviteCode)
		if code == "" {
			writeErr(w, http.StatusBadRequest, "当前站点需要有效邀请码才能注册")
			return
		}
		var invRole string
		err := tx.QueryRow(r.Context(), `
			UPDATE invite_codes
			SET used_count = used_count + 1
			WHERE code = $1 AND used_count < max_uses AND (expires_at IS NULL OR expires_at > NOW())
			RETURNING role
		`, code).Scan(&invRole)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "邀请码无效、已过期或已达到使用上限")
			return
		}
		assignedRole = invRole
	}

	var uid int64
	err = tx.QueryRow(r.Context(), `
		INSERT INTO users (username, email, password_hash, role, email_verified)
		VALUES ($1, $2, $3, $4, FALSE)
		RETURNING id
	`, req.Username, req.Email, string(hash), assignedRole).Scan(&uid)
	if err != nil {
		writeErr(w, http.StatusConflict, "用户名或邮箱已被占用")
		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeErr(w, http.StatusInternalServerError, "注册提交失败")
		return
	}

	db.WriteAudit(r.Context(), s.Pool, &uid, req.Username, "user.register", "user", fmt.Sprint(uid), map[string]any{"role": assignedRole}, middleware.ClientIP(r))

	// New accounts start unverified and must confirm the emailed code
	// before they can log in, so no session is issued here. If the mail
	// cannot be sent (SMTP not configured, delivery failure), the account
	// is still created as unverified and the frontend can retry via the
	// resend endpoint instead of losing the registration.
	mailSent, resendAfter, mailErr := s.sendVerificationEmail(r, uid, req.Email, req.Username)
	w.Header().Set("Cache-Control", "no-store")
	if mailErr != nil {
		writeJSON(w, http.StatusCreated, map[string]any{
			"ok": true, "email_verification_required": true, "email": req.Email,
			"mail_sent": false, "resend_after_seconds": resendAfter,
			"message": "注册成功，但验证邮件发送失败，请稍后重新发送验证码",
		})
		return
	}
	if !mailSent && resendAfter > 0 {
		writeJSON(w, http.StatusCreated, map[string]any{
			"ok": true, "email_verification_required": true, "email": req.Email,
			"mail_sent": false, "resend_after_seconds": resendAfter,
			"message": "注册成功，请稍后再重新发送验证码",
		})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok": true, "email_verification_required": true, "email": req.Email,
		"mail_sent": mailSent, "resend_after_seconds": resendAfter,
		"message": "注册成功，验证码已发送至邮箱，请完成验证后登录",
	})
}

func (s *Server) Login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Identifier string `json:"identifier"` // email or username
		Password   string `json:"password"`
		TOTPCode   string `json:"totp_code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json payload")
		return
	}
	ident := strings.TrimSpace(req.Identifier)

	var uid int64
	var username, email, role, passHash, status, totpSecret string
	var totpEnabled, emailVerified bool
	err := s.Pool.QueryRow(r.Context(), `
		SELECT id, username, email, role, password_hash, status, totp_secret, totp_enabled, email_verified
		FROM users
		WHERE LOWER(email) = LOWER($1) OR LOWER(username) = LOWER($1)
	`, ident).Scan(&uid, &username, &email, &role, &passHash, &status, &totpSecret, &totpEnabled, &emailVerified)
	if err != nil {
		// Unknown user: still run a bcrypt comparison against a dummy
		// hash so a wrong-password attempt takes the same time as for a
		// real account (otherwise response timing reveals whether the
		// identifier exists).
		_ = bcrypt.CompareHashAndPassword([]byte(dummyPasswordHash), []byte(req.Password))
		writeErr(w, http.StatusUnauthorized, "账号或密码错误")
		return
	}
	// Password is verified before the account status is considered, and
	// every failure returns the same message: revealing "banned" before
	// the password check lets an attacker confirm an account exists and
	// that the ban is in force.
	if passHash == "" || bcrypt.CompareHashAndPassword([]byte(passHash), []byte(req.Password)) != nil {
		writeErr(w, http.StatusUnauthorized, "账号或密码错误")
		return
	}
	if status != "active" {
		writeErr(w, http.StatusUnauthorized, "账号或密码错误")
		return
	}
	if !emailVerified {
		// The password already checked out, so revealing the address
		// (which the user just typed or which belongs to this account)
		// and the machine-readable code is safe: the frontend needs
		// both to route the user into the verification flow.
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "该邮箱尚未验证，请先完成邮箱验证",
			"code":  "email_not_verified",
			"email": email,
		})
		return
	}
	if totpEnabled {
		if req.TOTPCode == "" {
			writeJSON(w, http.StatusAccepted, map[string]any{"require_2fa": true, "message": "请输入两步验证 (2FA) 6位动态码"})
			return
		}
		if !s.verifyTOTPOnce(r.Context(), uid, totpSecret, req.TOTPCode) {
			writeErr(w, http.StatusUnauthorized, "2FA 验证码错误")
			return
		}
	}

	_, _ = s.Pool.Exec(r.Context(), `UPDATE users SET last_login_at = NOW() WHERE id = $1`, uid)
	db.WriteAudit(r.Context(), s.Pool, &uid, username, "user.login", "user", fmt.Sprint(uid), map[string]any{}, middleware.ClientIP(r))
	s.issueSessionResponse(w, r, uid, username, role)
}

func (s *Server) issueSessionResponse(w http.ResponseWriter, r *http.Request, uid int64, username, role string) {
	sid := uuid.New()
	refreshPlain := "lum_rt_" + randomCode(40)
	rSum := sha256.Sum256([]byte(refreshPlain))
	rHash := hex.EncodeToString(rSum[:])
	exp := time.Now().Add(30 * 24 * time.Hour)
	_, err := s.Pool.Exec(r.Context(), `
		INSERT INTO user_sessions (id, user_id, user_agent, ip_address, refresh_token_hash, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, sid, uid, r.UserAgent(), middleware.ClientIP(r), rHash, exp)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	s.setRefreshCookie(w, refreshPlain, exp)
	token, err := s.Auth.IssueJWT(uid, username, role, sid.String())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to sign token")
		return
	}
	user, _ := s.loadUserByID(r, uid)
	writeJSON(w, http.StatusOK, map[string]any{
		"token": token,
		"user":  user,
	})
}

func (s *Server) loadUserByID(r *http.Request, uid int64) (*models.User, error) {
	var u models.User
	var quotaOverride *int64
	var policyQuota int64
	err := s.Pool.QueryRow(r.Context(), `
		SELECT u.id, u.username, u.email, u.role, u.avatar_url, u.bio, u.public_profile,
		       u.storage_quota_override, rp.storage_quota_bytes, u.storage_used_bytes,
		       u.default_engine, u.totp_enabled, u.status, u.email_verified, u.last_login_at, u.created_at
		FROM users u
		JOIN role_policies rp ON rp.role = u.role
		WHERE u.id = $1
	`, uid).Scan(
		&u.ID, &u.Username, &u.Email, &u.Role, &u.AvatarURL, &u.Bio, &u.PublicProfile,
		&quotaOverride, &policyQuota, &u.StorageUsedBytes,
		&u.DefaultEngine, &u.TOTPEnabled, &u.Status, &u.EmailVerified, &u.LastLoginAt, &u.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	if quotaOverride != nil {
		u.StorageQuotaBytes = *quotaOverride
	} else {
		u.StorageQuotaBytes = policyQuota
	}
	return &u, nil
}

func (s *Server) GetMe(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	u, err := s.loadUserByID(r, p.UserID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	policy, _ := s.getRolePolicy(r.Context(), u.Role)
	writeJSON(w, http.StatusOK, map[string]any{
		"user":   u,
		"policy": policy,
	})
}

func (s *Server) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	var req struct {
		Bio           string `json:"bio"`
		AvatarURL     string `json:"avatar_url"`
		PublicProfile bool   `json:"public_profile"`
		DefaultEngine string `json:"default_engine"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.DefaultEngine != "local" && req.DefaultEngine != "r2" && req.DefaultEngine != "smart" {
		req.DefaultEngine = "smart"
	}
	bio := strings.TrimSpace(req.Bio)
	if len([]rune(bio)) > 500 {
		writeErr(w, http.StatusBadRequest, "bio too long (max 500 chars)")
		return
	}
	avatarURL := strings.TrimSpace(req.AvatarURL)
	if avatarURL != "" {
		if len(avatarURL) > 512 {
			writeErr(w, http.StatusBadRequest, "avatar_url too long")
			return
		}
		lower := strings.ToLower(avatarURL)
		validScheme := strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") || (strings.HasPrefix(avatarURL, "/") && !strings.HasPrefix(avatarURL, "//"))
		if !validScheme {
			writeErr(w, http.StatusBadRequest, "avatar_url must use http(s) or relative path")
			return
		}
	}
	_, err := s.Pool.Exec(r.Context(), `
		UPDATE users SET bio = $1, avatar_url = $2, public_profile = $3, default_engine = $4, updated_at = NOW()
		WHERE id = $5
	`, bio, avatarURL, req.PublicProfile, req.DefaultEngine, p.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "update profile failed")
		return
	}
	u, _ := s.loadUserByID(r, p.UserID)
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (s *Server) ChangePassword(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := decodeJSON(r, &req); err != nil || !security.ValidPassword(req.NewPassword) {
		writeErr(w, http.StatusBadRequest, "新密码需为 8–72 字节，且包含字母和数字")
		return
	}
	tx, err := s.Pool.Begin(r.Context())
	if err != nil {
		writeErr(w, 500, "修改密码失败")
		return
	}
	defer tx.Rollback(r.Context())
	var currentHash string
	if err := tx.QueryRow(r.Context(), `SELECT password_hash FROM users WHERE id = $1 AND status='active' FOR UPDATE`, p.UserID).Scan(&currentHash); err != nil {
		writeErr(w, 500, "读取账户失败")
		return
	}
	if currentHash != "" {
		if err := bcrypt.CompareHashAndPassword([]byte(currentHash), []byte(req.CurrentPassword)); err != nil {
			writeErr(w, http.StatusUnauthorized, "当前密码不正确")
			return
		}
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "密码加密失败")
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE users SET password_hash = $1, updated_at = NOW() WHERE id = $2`, string(newHash), p.UserID); err != nil {
		writeErr(w, 500, "修改密码失败")
		return
	}
	if err := security.RevokePasswordCredentials(r.Context(), tx, p.UserID, p.SessionID); err != nil {
		writeErr(w, 500, "撤销旧凭证失败，密码未修改")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeErr(w, 500, "修改密码失败")
		return
	}
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "user.password.change", "user", fmt.Sprint(p.UserID), map[string]any{"other_sessions_revoked": true, "api_tokens_revoked": true}, middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func pendingTOTPKey(p *middleware.AuthPrincipal) string {
	return fmt.Sprintf("totp:pending:%d:%s", p.UserID, p.SessionID)
}

func (s *Server) Setup2FA(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	var enabled bool
	if err := s.Pool.QueryRow(r.Context(), `SELECT totp_enabled FROM users WHERE id = $1`, p.UserID).Scan(&enabled); err != nil {
		writeErr(w, http.StatusInternalServerError, "读取两步验证状态失败")
		return
	}
	if enabled {
		writeErr(w, http.StatusConflict, "请先使用现有动态码关闭两步验证，再绑定新验证器")
		return
	}
	secret, err := security.GenerateTOTPSecret()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "generate secret failed")
		return
	}
	// Pending enrollment expires and is bound to the initiating browser session.
	// Redis failure must never overwrite the active database secret.
	if s.Redis == nil || s.Redis.Set(r.Context(), pendingTOTPKey(p), secret, 10*time.Minute).Err() != nil {
		writeErr(w, http.StatusServiceUnavailable, "两步验证配置服务暂时不可用，请稍后重试")
		return
	}
	otpAuth := fmt.Sprintf("otpauth://totp/%s?secret=%s&issuer=Lumina", url.PathEscape("Lumina:"+p.Username), secret)
	writeJSON(w, http.StatusOK, map[string]any{"secret": secret, "otpauth_url": otpAuth})
}

func (s *Server) Verify2FA(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	var req struct {
		Code   string `json:"code"`
		Enable bool   `json:"enable"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	tx, err := s.Pool.Begin(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "更新两步验证失败")
		return
	}
	defer tx.Rollback(r.Context())
	var currentSecret string
	var enabled bool
	if err := tx.QueryRow(r.Context(), `SELECT totp_secret, totp_enabled FROM users WHERE id = $1 FOR UPDATE`, p.UserID).Scan(&currentSecret, &enabled); err != nil {
		writeErr(w, http.StatusInternalServerError, "读取两步验证状态失败")
		return
	}
	secret := ""
	if req.Enable {
		var passwordHash string
		if err := tx.QueryRow(r.Context(), `SELECT password_hash FROM users WHERE id = $1`, p.UserID).Scan(&passwordHash); err != nil {
			writeErr(w, http.StatusInternalServerError, "读取账户失败")
			return
		}
		if passwordHash == "" {
			writeErr(w, http.StatusConflict, "请先在个人中心设置登录密码，再开启两步验证；开启后需使用密码和动态码登录")
			return
		}
		if enabled {
			writeErr(w, http.StatusConflict, "两步验证已启用，请先验证并关闭现有验证器")
			return
		}
		if s.Redis == nil {
			writeErr(w, http.StatusServiceUnavailable, "两步验证配置服务暂时不可用")
			return
		}
		secret, err = s.Redis.Get(r.Context(), pendingTOTPKey(p)).Result()
		if err == redis.Nil || (err == nil && secret == "") {
			writeErr(w, http.StatusBadRequest, "配置已过期，请重新生成两步验证密钥")
			return
		}
		if err != nil {
			writeErr(w, http.StatusServiceUnavailable, "两步验证配置服务暂时不可用")
			return
		}
		if !security.VerifyTOTP(secret, req.Code) {
			writeErr(w, http.StatusBadRequest, "验证码不正确，请确认手机时间同步")
			return
		}
	} else if enabled && !security.VerifyTOTP(currentSecret, req.Code) {
		writeErr(w, http.StatusUnauthorized, "关闭两步验证需要当前验证器的有效动态码")
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE users SET totp_secret = $1, totp_enabled = $2, updated_at = NOW() WHERE id = $3`, secret, req.Enable, p.UserID); err != nil {
		writeErr(w, http.StatusInternalServerError, "更新两步验证失败")
		return
	}
	if req.Enable {
		// Enabling 2FA must lock out sessions created before it: a
		// stolen JWT (7-day life) or refresh token (30 days) would
		// otherwise keep working forever without any second factor.
		// Only the session performing this change survives.
		if _, err := tx.Exec(r.Context(), `UPDATE user_sessions SET revoked = TRUE WHERE user_id = $1 AND ($2 = '' OR id::text <> $2)`, p.UserID, p.SessionID); err != nil {
			writeErr(w, http.StatusInternalServerError, "更新两步验证失败")
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeErr(w, http.StatusInternalServerError, "更新两步验证失败")
		return
	}
	if s.Redis != nil {
		_ = s.Redis.Del(r.Context(), pendingTOTPKey(p)).Err()
	}
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "user.2fa.update", "user", fmt.Sprint(p.UserID), map[string]any{"enabled": req.Enable}, middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"totp_enabled": req.Enable})
}

func (s *Server) ListSessions(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	rows, err := s.Pool.Query(r.Context(), `
		SELECT id, user_agent, ip_address, created_at, expires_at
		FROM user_sessions
		WHERE user_id = $1 AND revoked = FALSE AND expires_at > NOW()
		ORDER BY created_at DESC
	`, p.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query sessions failed")
		return
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		var id, ua, ip string
		var createdAt, expAt time.Time
		if rows.Scan(&id, &ua, &ip, &createdAt, &expAt) == nil {
			list = append(list, map[string]any{
				"id":         id,
				"user_agent": ua,
				"ip_address": ip,
				"current":    id == p.SessionID,
				"created_at": createdAt,
				"expires_at": expAt,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list})
}

func (s *Server) RevokeSession(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	sid := chi.URLParam(r, "id")
	_, _ = s.Pool.Exec(r.Context(), `UPDATE user_sessions SET revoked = TRUE WHERE id = $1 AND user_id = $2`, sid, p.UserID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) Logout(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	// Access JWTs can expire before logout; the HttpOnly cookie still identifies
	// the session that must be revoked, rather than only clearing the browser.
	var err error
	if p != nil && p.SessionID != "" {
		_, err = s.Pool.Exec(r.Context(), `UPDATE user_sessions SET revoked = TRUE WHERE id = $1`, p.SessionID)
	} else if c, cookieErr := r.Cookie("lumina_refresh_token"); cookieErr == nil && c.Value != "" {
		sum := sha256.Sum256([]byte(c.Value))
		_, err = s.Pool.Exec(r.Context(), `UPDATE user_sessions SET revoked = TRUE WHERE refresh_token_hash = $1`, hex.EncodeToString(sum[:]))
	}
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "退出登录失败，请稍后重试")
		return
	}
	s.setRefreshCookie(w, "", time.Unix(0, 0))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
