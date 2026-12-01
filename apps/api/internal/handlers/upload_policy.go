package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/models"
)

const maxUploadExpireHours = 8760

func (s *Server) checkUploadRate(w http.ResponseWriter, r *http.Request, p *middleware.AuthPrincipal, policy *models.RolePolicy) bool {
	limit := policy.RateLimitPerMin
	if limit < 1 {
		limit = 1
	}
	identity := "ip:" + middleware.ClientIP(r)
	if p != nil {
		identity = fmt.Sprintf("u:%d", p.UserID)
	}
	result, err := middleware.CheckRateLimit(r.Context(), s.Redis, "rl:upload_role:"+identity, limit, time.Minute)
	if err != nil {
		w.Header().Set("Retry-After", "5")
		writeErr(w, 503, "上传限流服务暂时不可用，请稍后重试")
		return false
	}
	retrySeconds := result.RetrySeconds
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.FormatInt(result.Remaining, 10))
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Unix()+retrySeconds, 10))
	if !result.Allowed {
		w.Header().Set("Retry-After", strconv.FormatInt(retrySeconds, 10))
		message := fmt.Sprintf("已达到当前角色每分钟 %d 次上传上限，请在 %d 秒后重试", limit, retrySeconds)
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": message, "message": message, "status": false})
		return false
	}
	return true
}

// Guest uploads have no account row, so the guest role's monthly count and
// storage quota could never be enforced: resolveUploadRoleAndQuota always
// returned used=0 for guests and every quota check was skipped for p == nil.
// Track completed guest uploads per client IP per calendar month in Redis
// instead, so the configured budget (default 50 uploads / 500 MB per month)
// actually applies.
func guestBudgetKeys(ip string) (string, string) {
	month := time.Now().Format("2006-01")
	return "guest_budget_count:" + ip + ":" + month, "guest_budget_bytes:" + ip + ":" + month
}

func (s *Server) guestBudgetUsed(ctx context.Context, ip string) (count, bytes int64) {
	if s.Redis == nil {
		return 0, 0
	}
	countKey, bytesKey := guestBudgetKeys(ip)
	c, _ := s.Redis.Get(ctx, countKey).Int64()
	b, _ := s.Redis.Get(ctx, bytesKey).Int64()
	return c, b
}

// checkGuestBudget rejects a guest upload that would exceed the guest role's
// monthly upload count or storage quota for this IP.
func (s *Server) checkGuestBudget(w http.ResponseWriter, r *http.Request, policy *models.RolePolicy, sizeBytes int64) bool {
	count, usedBytes := s.guestBudgetUsed(r.Context(), middleware.ClientIP(r))
	if policy.MonthlyUploadLimit > 0 && count >= int64(policy.MonthlyUploadLimit) {
		writeErr(w, http.StatusForbidden, fmt.Sprintf("游客本月上传次数已达上限 (%d 次)，请登录后继续上传", policy.MonthlyUploadLimit))
		return false
	}
	if policy.StorageQuotaBytes > 0 && usedBytes+sizeBytes > policy.StorageQuotaBytes {
		writeErr(w, http.StatusInsufficientStorage, "游客本月上传流量已达上限，请登录后继续上传")
		return false
	}
	return true
}

// recordGuestUpload accounts one completed guest upload (count + bytes) to
// this IP's monthly budget. Keys expire after 35 days so a new month starts
// clean even if the month boundary passes mid-flight.
func (s *Server) recordGuestUpload(ctx context.Context, ip string, sizeBytes int64) {
	if s.Redis == nil {
		return
	}
	countKey, bytesKey := guestBudgetKeys(ip)
	pipe := s.Redis.TxPipeline()
	pipe.Incr(ctx, countKey)
	pipe.IncrBy(ctx, bytesKey, sizeBytes)
	pipe.Expire(ctx, countKey, 35*24*time.Hour)
	pipe.Expire(ctx, bytesKey, 35*24*time.Hour)
	_, _ = pipe.Exec(ctx)
}

func guestExpiryHours(general map[string]any) int {
	hours, ok := general["guest_expire_hours"].(float64)
	if !ok || hours < 1 || hours > maxUploadExpireHours || hours != float64(int(hours)) {
		return 24
	}
	return int(hours)
}

func calculateUploadExpiry(now time.Time, guest bool, requestedHours, guestHours int) (*time.Time, error) {
	if requestedHours < 0 || requestedHours > maxUploadExpireHours {
		return nil, errors.New("图片有效期应为 0–8760 小时，0 表示使用默认值")
	}
	hours := requestedHours
	if guest {
		if guestHours < 1 || guestHours > maxUploadExpireHours {
			guestHours = 24
		}
		if hours == 0 || hours > guestHours {
			hours = guestHours
		}
	}
	if hours == 0 {
		return nil, nil
	}
	expires := now.Add(time.Duration(hours) * time.Hour)
	return &expires, nil
}

func (s *Server) uploadExpiry(ctx context.Context, guest bool, requestedHours int) (*time.Time, error) {
	hours := 24
	if guest {
		hours = guestExpiryHours(s.getSiteSetting(ctx, "general"))
	}
	return calculateUploadExpiry(time.Now(), guest, requestedHours, hours)
}
