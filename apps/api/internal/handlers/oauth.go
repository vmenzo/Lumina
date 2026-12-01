package handlers

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lumina-imagehost/internal/middleware"
)

func (s *Server) setRefreshCookie(w http.ResponseWriter, refreshPlain string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     "lumina_refresh_token",
		Value:    refreshPlain,
		Path:     "/api/v1/auth",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(s.Cfg.AppPublicURL, "https://"),
		Expires:  exp,
	})
}

// RefreshSession rotates an HttpOnly refresh token and issues a fresh short-lived JWT.
//
// Order matters: the JWT is issued BEFORE the token is rotated, so a
// JWT-signing failure cannot leave the client holding a dead refresh
// token with no new one (a silent logout).
//
// Reuse detection: each rotation remembers the previous token hash. A
// rotated-out token presented again within a 30-second grace window is a
// concurrent refresh from another tab (both tabs refreshed at once) and
// still yields a JWT; presented later it means the token was stolen and
// replayed, so the whole session family is revoked.
func (s *Server) RefreshSession(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie("lumina_refresh_token")
	if err != nil || strings.TrimSpace(c.Value) == "" {
		writeErr(w, http.StatusUnauthorized, "missing refresh token")
		return
	}
	sum := sha256.Sum256([]byte(c.Value))
	hashHex := hex.EncodeToString(sum[:])

	var sid uuid.UUID
	var uid int64
	var username, role string
	err = s.Pool.QueryRow(r.Context(), `
		SELECT us.id, u.id, u.username, u.role
		FROM user_sessions us JOIN users u ON u.id = us.user_id
		WHERE us.refresh_token_hash = $1 AND us.revoked = FALSE AND us.expires_at > NOW() AND u.status = 'active'
	`, hashHex).Scan(&sid, &uid, &username, &role)
	if err != nil {
		// Not the current token: is it a rotated-out one?
		var prevSID uuid.UUID
		var prevUser int64
		var prevAt *time.Time
		if perr := s.Pool.QueryRow(r.Context(), `
			SELECT id, user_id, previous_refresh_token_at FROM user_sessions WHERE previous_refresh_token_hash = $1
		`, hashHex).Scan(&prevSID, &prevUser, &prevAt); perr == nil {
			if prevAt != nil && time.Since(*prevAt) <= 30*time.Second {
				// Concurrent refresh race: the other tab just rotated.
				// Issue a JWT but do not rotate again (the new token
				// plaintext is unknown to this request); the client keeps
				// its old cookie until the grace window ends.
				var gUsername, gRole string
				var gUID int64
				if gerr := s.Pool.QueryRow(r.Context(), `SELECT id, username, role FROM users WHERE id = $1 AND status = 'active'`, prevUser).Scan(&gUID, &gUsername, &gRole); gerr == nil {
					if token, terr := s.Auth.IssueJWT(gUID, gUsername, gRole, prevSID.String()); terr == nil {
						w.Header().Set("Cache-Control", "no-store")
						user, _ := s.loadUserByID(r, gUID)
						writeJSON(w, http.StatusOK, map[string]any{"token": token, "user": user})
						return
					}
				}
			}
			// Reused outside the grace window: the token was stolen.
			// Revoke every session of this account.
			_, _ = s.Pool.Exec(r.Context(), `UPDATE user_sessions SET revoked = TRUE WHERE user_id = $1`, prevUser)
		}
		writeErr(w, http.StatusUnauthorized, "refresh token expired or revoked")
		return
	}

	token, err := s.Auth.IssueJWT(uid, username, role, sid.String())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to sign jwt")
		return
	}

	newPlain := "lum_rt_" + randomCode(40)
	newSum := sha256.Sum256([]byte(newPlain))
	newHash := hex.EncodeToString(newSum[:])
	newExp := time.Now().Add(30 * 24 * time.Hour)
	tag, err := s.Pool.Exec(r.Context(), `
		UPDATE user_sessions SET previous_refresh_token_hash = refresh_token_hash, previous_refresh_token_at = NOW(), refresh_token_hash = $2, expires_at = $3
		WHERE id = $1 AND refresh_token_hash = $4 AND revoked = FALSE
	`, sid, newHash, newExp, hashHex)
	if err != nil || tag.RowsAffected() != 1 {
		// Lost a concurrent rotation after the JWT was issued: the JWT
		// above is still valid, so return it without a new cookie rather
		// than failing the request. The client re-authenticates on the
		// next refresh instead of being silently logged out.
		w.Header().Set("Cache-Control", "no-store")
		user, _ := s.loadUserByID(r, uid)
		writeJSON(w, http.StatusOK, map[string]any{"token": token, "user": user})
		return
	}
	s.setRefreshCookie(w, newPlain, newExp)
	w.Header().Set("Cache-Control", "no-store")
	user, _ := s.loadUserByID(r, uid)
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "user": user})
}

func (s *Server) OAuthRedirect(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	callback := fmt.Sprintf("%s/api/v1/auth/oauth/%s/callback", s.Cfg.AppPublicURL, provider)

	state := randomCode(32)
	http.SetCookie(w, &http.Cookie{
		Name:     "lumina_oauth_state",
		Value:    state,
		Path:     "/api/v1/auth/oauth",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(s.Cfg.AppPublicURL, "https://"),
		Expires:  time.Now().Add(10 * time.Minute),
	})

	switch provider {
	case "github":
		if s.Cfg.GitHubClientID == "" {
			writeErr(w, http.StatusNotImplemented, "管理员尚未配置 GITHUB_CLIENT_ID")
			return
		}
		target := fmt.Sprintf("https://github.com/login/oauth/authorize?client_id=%s&redirect_uri=%s&scope=user:email&state=%s",
			url.QueryEscape(s.Cfg.GitHubClientID), url.QueryEscape(callback), url.QueryEscape(state))
		http.Redirect(w, r, target, http.StatusFound)
	case "google":
		if s.Cfg.GoogleClientID == "" {
			writeErr(w, http.StatusNotImplemented, "管理员尚未配置 GOOGLE_CLIENT_ID")
			return
		}
		target := fmt.Sprintf("https://accounts.google.com/o/oauth2/v2/auth?client_id=%s&redirect_uri=%s&response_type=code&scope=openid%%20email%%20profile&state=%s",
			url.QueryEscape(s.Cfg.GoogleClientID), url.QueryEscape(callback), url.QueryEscape(state))
		http.Redirect(w, r, target, http.StatusFound)
	default:
		writeErr(w, http.StatusBadRequest, "unsupported oauth provider")
	}
}

func (s *Server) OAuthCallback(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")

	// Clear state cookie immediately
	http.SetCookie(w, &http.Cookie{
		Name:     "lumina_oauth_state",
		Value:    "",
		Path:     "/api/v1/auth/oauth",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(s.Cfg.AppPublicURL, "https://"),
		Expires:  time.Unix(0, 0),
	})

	stateCookie, err := r.Cookie("lumina_oauth_state")
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(stateCookie.Value), []byte(state)) != 1 {
		http.Redirect(w, r, "/login?error=oauth_invalid_state", http.StatusFound)
		return
	}
	if code == "" {
		http.Redirect(w, r, "/login?error=oauth_cancelled", http.StatusFound)
		return
	}
	callback := fmt.Sprintf("%s/api/v1/auth/oauth/%s/callback", s.Cfg.AppPublicURL, provider)

	var subject, email, username string
	switch provider {
	case "github":
		form := url.Values{
			"client_id":     {s.Cfg.GitHubClientID},
			"client_secret": {s.Cfg.GitHubClientSecret},
			"code":          {code},
			"redirect_uri":  {callback},
		}
		req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, "https://github.com/login/oauth/access_token", strings.NewReader(form.Encode()))
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if err != nil || resp.StatusCode >= 400 {
			if resp != nil {
				resp.Body.Close()
			}
			http.Redirect(w, r, "/login?error=github_token_failed", http.StatusFound)
			return
		}
		var tok struct {
			AccessToken string `json:"access_token"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&tok)
		resp.Body.Close()
		if tok.AccessToken == "" {
			http.Redirect(w, r, "/login?error=github_empty_token", http.StatusFound)
			return
		}

		uReq, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, "https://api.github.com/user", nil)
		uReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		uReq.Header.Set("User-Agent", "Lumina/1.0")
		uResp, err := (&http.Client{Timeout: 10 * time.Second}).Do(uReq)
		if err != nil || uResp.StatusCode >= 400 {
			if uResp != nil {
				uResp.Body.Close()
			}
			http.Redirect(w, r, "/login?error=github_user_failed", http.StatusFound)
			return
		}
		var gu struct {
			ID    int64  `json:"id"`
			Login string `json:"login"`
			Email string `json:"email"`
		}
		_ = json.NewDecoder(uResp.Body).Decode(&gu)
		uResp.Body.Close()
		if gu.ID <= 0 || strings.TrimSpace(gu.Login) == "" {
			http.Redirect(w, r, "/login?error=github_invalid_profile", http.StatusFound)
			return
		}
		subject = fmt.Sprint(gu.ID)
		username = gu.Login
		// Never trust /user's public email: GitHub does not require it to
		// be verified, so anyone can set it to someone else's address and
		// claim that mailbox. Always take the primary verified address
		// from /user/emails (the same check Google gets via verified_email).
		email = ""
		eReq, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, "https://api.github.com/user/emails", nil)
		eReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		eReq.Header.Set("User-Agent", "Lumina/1.0")
		if eResp, eErr := (&http.Client{Timeout: 10 * time.Second}).Do(eReq); eErr == nil {
			var emails []struct {
				Email    string `json:"email"`
				Primary  bool   `json:"primary"`
				Verified bool   `json:"verified"`
			}
			_ = json.NewDecoder(eResp.Body).Decode(&emails)
			eResp.Body.Close()
			for _, em := range emails {
				if em.Primary && em.Verified && em.Email != "" {
					email = em.Email
					break
				}
			}
			if email == "" {
				for _, em := range emails {
					if em.Verified && em.Email != "" {
						email = em.Email
						break
					}
				}
			}
		}
		if email == "" {
			email = fmt.Sprintf("%d+%s@users.noreply.github.com", gu.ID, gu.Login)
		}

	case "google":
		form := url.Values{
			"client_id":     {s.Cfg.GoogleClientID},
			"client_secret": {s.Cfg.GoogleClientSecret},
			"code":          {code},
			"grant_type":    {"authorization_code"},
			"redirect_uri":  {callback},
		}
		resp, err := (&http.Client{Timeout: 10 * time.Second}).PostForm("https://oauth2.googleapis.com/token", form)
		if err != nil || resp.StatusCode >= 400 {
			if resp != nil {
				resp.Body.Close()
			}
			http.Redirect(w, r, "/login?error=google_token_failed", http.StatusFound)
			return
		}
		var tok struct {
			AccessToken string `json:"access_token"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&tok)
		resp.Body.Close()
		if tok.AccessToken == "" {
			http.Redirect(w, r, "/login?error=google_empty_token", http.StatusFound)
			return
		}

		uReq, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, "https://www.googleapis.com/oauth2/v2/userinfo", nil)
		uReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		uResp, err := (&http.Client{Timeout: 10 * time.Second}).Do(uReq)
		if err != nil || uResp.StatusCode >= 400 {
			if uResp != nil {
				uResp.Body.Close()
			}
			http.Redirect(w, r, "/login?error=google_user_failed", http.StatusFound)
			return
		}
		raw, _ := io.ReadAll(uResp.Body)
		uResp.Body.Close()
		var gu struct {
			ID            string `json:"id"`
			Email         string `json:"email"`
			VerifiedEmail bool   `json:"verified_email"`
			Name          string `json:"name"`
		}
		_ = json.Unmarshal(raw, &gu)
		if strings.TrimSpace(gu.ID) == "" || strings.TrimSpace(gu.Email) == "" || !gu.VerifiedEmail {
			http.Redirect(w, r, "/login?error=google_invalid_profile", http.StatusFound)
			return
		}
		subject = gu.ID
		email = gu.Email
		username = strings.Split(gu.Email, "@")[0]
	default:
		http.Redirect(w, r, "/login?error=unsupported", http.StatusFound)
		return
	}

	if subject == "" || subject == "0" {
		http.Redirect(w, r, "/login?error=oauth_empty_profile", http.StatusFound)
		return
	}

	var uid int64
	var uname, role, status string
	var totpEnabled bool
	err = s.Pool.QueryRow(r.Context(), `
		SELECT id, username, role, status, totp_enabled FROM users WHERE oauth_provider = $1 AND oauth_subject = $2
	`, provider, subject).Scan(&uid, &uname, &role, &status, &totpEnabled)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		http.Redirect(w, r, "/login?error=oauth_unavailable", http.StatusFound)
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		// Respect site registration & invite code policies before creating a new user
		general := s.getSiteSetting(r.Context(), "general")
		if allow, ok := general["allow_registration"].(bool); ok && !allow {
			http.Redirect(w, r, "/login?error=registration_disabled", http.StatusFound)
			return
		}
		if reqInv, ok := general["require_invite_code"].(bool); ok && reqInv {
			http.Redirect(w, r, "/login?error=invite_code_required", http.StatusFound)
			return
		}

		// Do NOT overwrite an existing email-registered account (prevents account takeover)
		var existingID int64
		if s.Pool.QueryRow(r.Context(), `SELECT id FROM users WHERE LOWER(email) = LOWER($1)`, email).Scan(&existingID) == nil {
			http.Redirect(w, r, "/login?error=email_already_registered", http.StatusFound)
			return
		}

		cleanUser := strings.TrimSpace(username)
		if len(cleanUser) > 24 {
			cleanUser = cleanUser[:24]
		}
		if cleanUser == "" {
			cleanUser = provider
		}
		err = s.Pool.QueryRow(r.Context(), `
			INSERT INTO users (username, email, password_hash, role, oauth_provider, oauth_subject, email_verified)
			VALUES ($1, $2, '', 'user', $3, $4, TRUE)
			RETURNING id, username, role, status
		`, cleanUser+"_"+randomCode(4), strings.ToLower(email), provider, subject).Scan(&uid, &uname, &role, &status)
		if err != nil {
			http.Redirect(w, r, "/login?error=oauth_user_create_failed", http.StatusFound)
			return
		}
	}

	if status != "active" {
		http.Redirect(w, r, "/login?error=account_banned", http.StatusFound)
		return
	}
	// Provider authentication must not bypass Lumina's second factor.
	// Enabling TOTP requires a local password so these accounts can use Login.
	if totpEnabled {
		http.Redirect(w, r, "/login?error=two_factor_password_required", http.StatusFound)
		return
	}

	sid := uuid.New()
	refreshPlain := "lum_rt_" + randomCode(40)
	rSum := sha256.Sum256([]byte(refreshPlain))
	rHash := hex.EncodeToString(rSum[:])
	exp := time.Now().Add(30 * 24 * time.Hour)

	_, err = s.Pool.Exec(r.Context(), `
		INSERT INTO user_sessions (id, user_id, user_agent, ip_address, refresh_token_hash, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, sid, uid, r.UserAgent(), middleware.ClientIP(r), rHash, exp)
	if err != nil {
		http.Redirect(w, r, "/login?error=oauth_session_failed", http.StatusFound)
		return
	}

	// Only set HttpOnly refresh cookie; never leak JWT in URL query string
	s.setRefreshCookie(w, refreshPlain, exp)
	http.Redirect(w, r, "/login?oauth_ok=1", http.StatusFound)
}
