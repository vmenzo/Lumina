package worker

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/imaging"
	"lumina-imagehost/internal/models"
	"lumina-imagehost/internal/secretbox"
	"lumina-imagehost/internal/storage"
)

// Telegram bot upload (polling) replaces the old outbound push
// notifications: a user binds their Telegram account with a bind code
// from their profile page, then sends a picture to the bot and it is
// uploaded to the image host under their own account (unlisted,
// link-only). Polling
// is used instead of a webhook because the install may sit behind an IP
// address with no public HTTPS domain (Telegram webhooks require one).

// telegramMaxDownloadBytes is the Telegram Bot API getFile cap: a bot
// cannot download a file larger than 20 MiB.
const telegramMaxDownloadBytes = 20 * 1024 * 1024

// telegramPollTimeoutSeconds is the getUpdates long-poll timeout.
const telegramPollTimeoutSeconds = 30

// telegramBotSettingsKey is the site_settings key for the bot record.
const telegramBotSettingsKey = "telegram_bot"

// telegramBotOffsetKey is the site_settings key holding the last
// processed getUpdates offset (a bare JSON number).
const telegramBotOffsetKey = "telegram_bot_offset"

// ErrTelegramBotCredentials wraps failures to decrypt the stored bot
// token (wrong or missing DATA_ENCRYPTION_KEY / DATA_ENCRYPTION_KEYS_OLD).
var ErrTelegramBotCredentials = errors.New("telegram bot credentials cannot be decrypted")

// TelegramBotSettings is the site_settings 'telegram_bot' record. The bot
// token is a third-party credential, so it is stored encrypted with
// secretbox; the enabled flag is stored as plaintext. Who may upload is
// decided by the Telegram bindings (see telegram_bind.go), not by this
// record: an old stored record may still carry a chat_ids field, which is
// ignored on read.
type TelegramBotSettings struct {
	Enabled  bool   `json:"enabled"`
	BotToken string `json:"bot_token"`
}

// DecodeTelegramBotSettings parses a stored record and decrypts its bot
// token. On a decryption error the plaintext fields are still returned
// (with an empty token) alongside the error.
func DecodeTelegramBotSettings(raw []byte, keyring *secretbox.Keyring) (TelegramBotSettings, error) {
	var stored TelegramBotSettings
	if err := json.Unmarshal(raw, &stored); err != nil {
		return TelegramBotSettings{}, fmt.Errorf("decode telegram bot settings: %w", err)
	}
	out := TelegramBotSettings{
		Enabled: stored.Enabled,
	}
	token, err := keyring.Decrypt(stored.BotToken)
	if err != nil {
		return out, fmt.Errorf("%w: bot_token: %v", ErrTelegramBotCredentials, err)
	}
	out.BotToken = strings.TrimSpace(token)
	return out, nil
}

// EncodeTelegramBotSettings returns the stored form of s with its bot
// token encrypted under the keyring's current key.
func EncodeTelegramBotSettings(s TelegramBotSettings, keyring *secretbox.Keyring) ([]byte, error) {
	var err error
	if s.BotToken, err = keyring.Encrypt(s.BotToken); err != nil {
		return nil, fmt.Errorf("encrypt telegram_bot.bot_token: %w", err)
	}
	return json.Marshal(s)
}

// --- Telegram Bot API client (standard library only) ---

type telegramClient struct {
	token string
	http  *http.Client
}

func (c *telegramClient) apiURL(method string) string {
	return "https://api.telegram.org/bot" + c.token + "/" + method
}

func (c *telegramClient) fileURL(filePath string) string {
	parts := strings.Split(filePath, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return "https://api.telegram.org/file/bot" + c.token + "/" + strings.Join(parts, "/")
}

type tgAPIError struct {
	Code        int    `json:"error_code"`
	Description string `json:"description"`
}

func (e *tgAPIError) Error() string {
	return fmt.Sprintf("telegram api error %d: %s", e.Code, e.Description)
}

type tgChat struct {
	ID int64 `json:"id"`
}

type tgPhotoSize struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	FileSize     int64  `json:"file_size"`
}

type tgDocument struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
	FileName     string `json:"file_name"`
	MimeType     string `json:"mime_type"`
	FileSize     int64  `json:"file_size"`
}

type tgUser struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
}

type tgMessage struct {
	MessageID int64         `json:"message_id"`
	Chat      tgChat        `json:"chat"`
	From      *tgUser       `json:"from"`
	Text      string        `json:"text"`
	Photo     []tgPhotoSize `json:"photo"`
	Document  *tgDocument   `json:"document"`
}

type tgUpdate struct {
	UpdateID int64      `json:"update_id"`
	Message  *tgMessage `json:"message"`
}

type tgFile struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
	FileSize     int64  `json:"file_size"`
	FilePath     string `json:"file_path"`
}

// getUpdates fetches pending updates with long polling.
func (c *telegramClient) getUpdates(ctx context.Context, offset int64) ([]tgUpdate, error) {
	u := c.apiURL("getUpdates") + "?offset=" + strconv.FormatInt(offset, 10) +
		"&timeout=" + strconv.Itoa(telegramPollTimeoutSeconds) +
		"&allowed_updates=" + url.QueryEscape(`["message"]`)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var envelope struct {
		OK     bool       `json:"ok"`
		Result []tgUpdate `json:"result"`
		tgAPIError
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, err
	}
	if !envelope.OK {
		return nil, &envelope.tgAPIError
	}
	return envelope.Result, nil
}

// sendMessage sends a plain-text message to a chat.
func (c *telegramClient) sendMessage(ctx context.Context, chatID int64, text string) error {
	payload, _ := json.Marshal(map[string]any{"chat_id": chatID, "text": text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL("sendMessage"), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var envelope struct {
		OK bool `json:"ok"`
		tgAPIError
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return err
	}
	if !envelope.OK {
		return &envelope.tgAPIError
	}
	return nil
}

// getFile resolves a file_id to its downloadable path.
func (c *telegramClient) getFile(ctx context.Context, fileID string) (tgFile, error) {
	u := c.apiURL("getFile") + "?file_id=" + url.QueryEscape(fileID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return tgFile{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return tgFile{}, err
	}
	defer resp.Body.Close()
	var envelope struct {
		OK     bool   `json:"ok"`
		Result tgFile `json:"result"`
		tgAPIError
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return tgFile{}, err
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return tgFile{}, err
	}
	if !envelope.OK {
		return tgFile{}, &envelope.tgAPIError
	}
	return envelope.Result, nil
}

// downloadFile downloads a file from the Telegram file host, capped at
// limit bytes (limit+1 is read so an over-limit file is detected).
func (c *telegramClient) downloadFile(ctx context.Context, filePath string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.fileURL(filePath), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("telegram file download returned HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit+1))
}

// TelegramGetMe validates a bot token by calling getMe and returns the bot
// username (without the leading @). Used by the admin test button.
func TelegramGetMe(ctx context.Context, token string) (string, error) {
	c := &telegramClient{token: token, http: &http.Client{Timeout: 10 * time.Second}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiURL("getMe"), nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			Username string `json:"username"`
		} `json:"result"`
		tgAPIError
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return "", err
	}
	if !envelope.OK {
		return "", &envelope.tgAPIError
	}
	return envelope.Result.Username, nil
}

// --- Poller ---

// loadTelegramBotSettings reads the bot record (zero value when none is
// saved). Decryption failures are returned so the poller can log them.
func (w *BackgroundWorker) loadTelegramBotSettings(ctx context.Context) (TelegramBotSettings, error) {
	var raw []byte
	if err := w.pool.QueryRow(ctx, `SELECT value FROM site_settings WHERE key = $1`, telegramBotSettingsKey).Scan(&raw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return TelegramBotSettings{}, nil
		}
		return TelegramBotSettings{}, err
	}
	var keyring *secretbox.Keyring
	if w.cfg != nil {
		keyring = w.cfg.Secrets
	}
	return DecodeTelegramBotSettings(raw, keyring)
}

func (w *BackgroundWorker) loadTelegramBotOffset(ctx context.Context) int64 {
	var raw []byte
	if err := w.pool.QueryRow(ctx, `SELECT value FROM site_settings WHERE key = $1`, telegramBotOffsetKey).Scan(&raw); err != nil {
		return 0
	}
	var offset int64
	if err := json.Unmarshal(raw, &offset); err != nil || offset < 0 {
		return 0
	}
	return offset
}

func (w *BackgroundWorker) saveTelegramBotOffset(ctx context.Context, offset int64) {
	raw, _ := json.Marshal(offset)
	_, err := w.pool.Exec(ctx, `
		INSERT INTO site_settings (key, value, updated_at) VALUES ($1, $2, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, telegramBotOffsetKey, raw)
	if err != nil {
		log.Printf("[telegram-bot] failed to persist offset %d: %v", offset, err)
	}
}

// runTelegramBot is the polling loop. It runs until ctx is cancelled.
// Settings are re-read every iteration so enabling/disabling the bot or
// changing the token in the admin panel takes effect without a
// worker restart.
func (w *BackgroundWorker) runTelegramBot(ctx context.Context) {
	if w.pool == nil || w.cfg == nil {
		return
	}
	offset := w.loadTelegramBotOffset(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		settings, err := w.loadTelegramBotSettings(ctx)
		if err != nil {
			log.Printf("[telegram-bot] cannot load settings: %v", err)
			if !sleepOrDone(ctx, 30*time.Second) {
				return
			}
			continue
		}
		if !settings.Enabled || settings.BotToken == "" {
			// Idle wait: re-check regularly so an admin save enables the
			// bot without restarting the worker.
			if !sleepOrDone(ctx, 15*time.Second) {
				return
			}
			continue
		}
		client := &telegramClient{token: settings.BotToken, http: &http.Client{Timeout: 40 * time.Second}}
		updates, err := client.getUpdates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			var apiErr *tgAPIError
			if errors.As(err, &apiErr) && apiErr.Code == 401 {
				log.Printf("[telegram-bot] token invalid (401): check the Bot Token in the admin panel")
				if !sleepOrDone(ctx, 60*time.Second) {
					return
				}
				continue
			}
			if errors.As(err, &apiErr) && apiErr.Code == 409 {
				log.Printf("[telegram-bot] getUpdates conflict (409): another bot instance is polling")
				if !sleepOrDone(ctx, 30*time.Second) {
					return
				}
				continue
			}
			log.Printf("[telegram-bot] getUpdates failed: %v", err)
			if !sleepOrDone(ctx, 5*time.Second) {
				return
			}
			continue
		}
		for _, u := range updates {
			offset = u.UpdateID + 1
			w.handleTelegramUpdate(ctx, client, u)
			w.saveTelegramBotOffset(ctx, offset)
		}
	}
}

func sleepOrDone(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

const telegramUsageText = "发图片即可上传到图床，图片归你自己所有（仅链接可见，不会出现在公开列表）。\n\n第一次用要先绑定：在图床个人设置里生成绑定码，然后发 /bind 绑定码。\n照片会被 Telegram 压缩，要原图请以文件形式发送。"

// handleTelegramUpdate processes one incoming message. Errors are logged
// and answered to the user where useful; the poller never stops on a
// single bad update.
func (w *BackgroundWorker) handleTelegramUpdate(ctx context.Context, client *telegramClient, u tgUpdate) {
	if u.Message == nil {
		return
	}
	msg := u.Message
	chatID := msg.Chat.ID
	username := ""
	if msg.From != nil {
		username = strings.TrimSpace(msg.From.Username)
	}
	text := strings.TrimSpace(msg.Text)
	switch {
	case strings.HasPrefix(text, "/start"):
		_ = client.sendMessage(ctx, chatID, telegramUsageText)
		return
	case strings.HasPrefix(text, "/bind"):
		w.handleTelegramBind(ctx, client, chatID, username, text)
		return
	case strings.HasPrefix(text, "/unbind"):
		bound, err := UnbindTelegramByChat(ctx, w.pool, chatID)
		if err != nil {
			log.Printf("[telegram-bot] unbind failed for chat %d: %v", chatID, err)
			_ = client.sendMessage(ctx, chatID, "解绑失败，请重试")
			return
		}
		if bound {
			_ = client.sendMessage(ctx, chatID, "已解绑，以后发的图不会再传到图床。")
		} else {
			_ = client.sendMessage(ctx, chatID, "你还没有绑定。")
		}
		return
	}

	// Only bound chats may upload: the binding decides the owner.
	ownerID, ok, err := LookupTelegramBindingByChat(ctx, w.pool, chatID)
	if err != nil {
		log.Printf("[telegram-bot] binding lookup failed for chat %d: %v", chatID, err)
		_ = client.sendMessage(ctx, chatID, "服务异常，请重试")
		return
	}
	if !ok {
		_ = client.sendMessage(ctx, chatID, "请先绑定：在图床个人设置里生成绑定码，再发 /bind 绑定码")
		return
	}

	// Pick the file: the largest photo size, or an image document.
	var fileID, filename, mime string
	var fileSize int64
	compressed := false
	switch {
	case len(msg.Photo) > 0:
		biggest := msg.Photo[len(msg.Photo)-1]
		fileID, fileSize = biggest.FileID, biggest.FileSize
		filename = "tg_" + biggest.FileUniqueID + ".jpg"
		mime = "image/jpeg"
		compressed = true
	case msg.Document != nil:
		doc := msg.Document
		if !strings.HasPrefix(strings.ToLower(doc.MimeType), "image/") {
			_ = client.sendMessage(ctx, chatID, "只支持图片")
			return
		}
		fileID, fileSize = doc.FileID, doc.FileSize
		filename = strings.TrimSpace(doc.FileName)
		if filename == "" {
			filename = "tg_" + doc.FileUniqueID
		}
		mime = doc.MimeType
	default:
		// Text, stickers and everything else: ignore silently.
		return
	}

	if fileSize > telegramMaxDownloadBytes {
		_ = client.sendMessage(ctx, chatID, "文件超过 20MB，Telegram 机器人无法下载，请用网页上传")
		return
	}
	file, err := client.getFile(ctx, fileID)
	if err != nil {
		log.Printf("[telegram-bot] getFile failed for chat %d: %v", chatID, err)
		_ = client.sendMessage(ctx, chatID, "下载失败，请重试")
		return
	}
	if file.FileSize > telegramMaxDownloadBytes {
		_ = client.sendMessage(ctx, chatID, "文件超过 20MB，Telegram 机器人无法下载，请用网页上传")
		return
	}
	data, err := client.downloadFile(ctx, file.FilePath, telegramMaxDownloadBytes)
	if err != nil {
		log.Printf("[telegram-bot] download failed for chat %d: %v", chatID, err)
		_ = client.sendMessage(ctx, chatID, "下载失败，请重试")
		return
	}
	if int64(len(data)) > telegramMaxDownloadBytes {
		_ = client.sendMessage(ctx, chatID, "文件超过 20MB，Telegram 机器人无法下载，请用网页上传")
		return
	}

	// Sniff the real content type: a document's declared MIME is not
	// trusted, and a photo is always JPEG.
	realMime := detectTelegramImageMime(data, filename)
	if realMime == "" {
		_ = client.sendMessage(ctx, chatID, "只支持图片")
		return
	}
	mime = realMime

	_, directURL, pending, err := w.storeTelegramImage(ctx, data, filename, mime, ownerID)
	if err != nil {
		log.Printf("[telegram-bot] upload failed for chat %d: %v", chatID, err)
		_ = client.sendMessage(ctx, chatID, telegramUploadErrorText(err))
		return
	}
	text = "上传成功：" + directURL
	if compressed {
		text += "\n照片已压缩，要原图请以文件形式发送。"
	}
	if pending {
		text += "\n审核中，通过后可见。"
	}
	_ = client.sendMessage(ctx, chatID, text)
}

// handleTelegramBind consumes a bind code sent as "/bind <code>".
func (w *BackgroundWorker) handleTelegramBind(ctx context.Context, client *telegramClient, chatID int64, username, text string) {
	code := strings.TrimSpace(strings.TrimPrefix(text, "/bind"))
	if code == "" {
		_ = client.sendMessage(ctx, chatID, "用法：/bind 绑定码\n绑定码在图床个人设置里的 Telegram 绑定区生成。")
		return
	}
	secret := ""
	if w.cfg != nil {
		secret = w.cfg.LocalSignSecret
	}
	ownerID, outcome, err := ConsumeTelegramBindCode(ctx, w.pool, secret, code, chatID, username)
	if errors.Is(err, ErrTelegramBindInvalidCode) {
		_ = client.sendMessage(ctx, chatID, "绑定码无效或已过期，请在个人设置里重新生成")
		return
	}
	if errors.Is(err, ErrTelegramBindChatTaken) {
		_ = client.sendMessage(ctx, chatID, "这个 Telegram 账号已经绑定了其他账号，请先解绑")
		return
	}
	if err != nil {
		log.Printf("[telegram-bot] bind failed for chat %d: %v", chatID, err)
		_ = client.sendMessage(ctx, chatID, "绑定失败，请重试")
		return
	}
	_ = ownerID
	if outcome == TelegramBindAlreadyBound {
		_ = client.sendMessage(ctx, chatID, "这个 Telegram 账号已经绑定到你的账号了，直接发图就行。")
		return
	}
	_ = client.sendMessage(ctx, chatID, "绑定成功，以后你发的图会存到你的账号下（仅链接可见，不会出现在公开列表）。")
}

// telegramUploadErrorText maps internal upload failures to user-facing
// messages. Unknown errors stay generic so internals never leak to chat.
func telegramUploadErrorText(err error) string {
	switch {
	case errors.Is(err, imaging.ErrDecodeBusy):
		return "系统繁忙，请稍后再试"
	case strings.Contains(err.Error(), "违规黑名单"):
		return "该图片命中违规黑名单"
	case strings.Contains(err.Error(), "存储配额不足"):
		return "存储配额不足"
	case strings.Contains(err.Error(), "本月上传次数上限"):
		return "已达到本月上传次数上限"
	case strings.Contains(err.Error(), "不支持的图片格式"):
		return "不支持的图片格式"
	case strings.Contains(err.Error(), "文件体积超出"):
		return "文件体积超出限制"
	case strings.Contains(err.Error(), "找不到绑定的账号"):
		return "找不到绑定的账号，请重新绑定"
	default:
		return "上传失败，请重试"
	}
}

// detectTelegramImageMime sniffs the real image MIME from content (same
// rules as the web upload path). It returns "" when the bytes are not a
// supported image.
func detectTelegramImageMime(data []byte, filename string) string {
	lower := strings.ToLower(strings.TrimSpace(filename))
	if strings.HasSuffix(lower, ".svg") {
		trimmed := bytes.TrimSpace(data)
		n := len(trimmed)
		if n > 512 {
			n = 512
		}
		if bytes.Contains(bytes.ToLower(trimmed[:n]), []byte("<svg")) {
			return "image/svg+xml"
		}
	}
	if len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")) {
		brand := string(data[8:12])
		if brand == "avif" || brand == "avis" {
			return "image/avif"
		}
	}
	mt := http.DetectContentType(data)
	if mt == "application/octet-stream" && strings.HasSuffix(lower, ".webp") && len(data) >= 12 && bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return "image/webp"
	}
	// http.DetectContentType returns e.g. "image/jpeg; charset=binary" for
	// some inputs; keep only the media type.
	if i := strings.Index(mt, ";"); i >= 0 {
		mt = strings.TrimSpace(mt[:i])
	}
	if !strings.HasPrefix(mt, "image/") {
		return ""
	}
	return mt
}

// --- Upload pipeline (mirrors the web upload path) ---

// storeTelegramImage stores downloaded bytes through the same pipeline as
// a web upload: metadata inspect, GPS strip, SHA-256 dedup, storage,
// moderation, asset record under the bound owner's account. The asset is
// unlisted (link-only): it never appears in public lists, but anyone with
// the link can view it once passed. It returns the short code, the
// direct URL and whether the image is pending review.
func (w *BackgroundWorker) storeTelegramImage(ctx context.Context, data []byte, filename, mimeType string, ownerID int64) (string, string, bool, error) {
	var ownerName, ownerRole string
	if err := w.pool.QueryRow(ctx, `
		SELECT username, role FROM users WHERE id = $1 AND status = 'active'
	`, ownerID).Scan(&ownerName, &ownerRole); err != nil {
		return "", "", false, errors.New("找不到绑定的账号，请重新绑定")
	}
	var pol models.RolePolicy
	if err := w.pool.QueryRow(ctx, `
		SELECT role, display_name, storage_quota_bytes, max_file_size_bytes, allowed_mimes,
		       rate_limit_per_min, monthly_upload_limit, allowed_engines, default_engine, require_moderation,
		       allow_api_token, allow_custom_watermark, updated_at
		FROM role_policies WHERE role = $1
	`, ownerRole).Scan(
		&pol.Role, &pol.DisplayName, &pol.StorageQuotaBytes, &pol.MaxFileSizeBytes, &pol.AllowedMimes,
		&pol.RateLimitPerMin, &pol.MonthlyUploadLimit, &pol.AllowedEngines, &pol.DefaultEngine, &pol.RequireModeration,
		&pol.AllowAPIToken, &pol.AllowCustomWatermark, &pol.UpdatedAt,
	); err != nil {
		return "", "", false, fmt.Errorf("读取角色策略失败: %w", err)
	}
	if int64(len(data)) > pol.MaxFileSizeBytes {
		return "", "", false, fmt.Errorf("文件体积超出限制 (%d MB)", pol.MaxFileSizeBytes/1024/1024)
	}
	allowed := false
	for _, m := range pol.AllowedMimes {
		if m == mimeType {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", "", false, errors.New("不支持的图片格式: " + mimeType)
	}

	meta, err := imaging.Inspect(ctx, data)
	if err != nil {
		return "", "", false, err
	}
	data = imaging.StripMetadata(data, mimeType)

	sum := sha256.Sum256(data)
	shaHex := hex.EncodeToString(sum[:])

	var objID int64
	var modStatus string
	haveExisting := w.pool.QueryRow(ctx, `SELECT id, moderation_status FROM storage_objects WHERE sha256 = $1`, shaHex).Scan(&objID, &modStatus) == nil
	if haveExisting && modStatus == "blocked" {
		return "", "", false, errors.New("该图片命中违规黑名单")
	}

	var engine, objectKey string
	if !haveExisting {
		drv, err := w.router.ResolveEngine(pol.DefaultEngine, pol.AllowedEngines, int64(len(data)))
		if err != nil {
			return "", "", false, err
		}
		engine = drv.Name()
		objectKey = storage.BuildObjectKeyForUser(ownerName, shaHex, filename, mimeType)
		if err := drv.Put(ctx, objectKey, bytes.NewReader(data), int64(len(data)), mimeType, storage.WithCacheControl("public, max-age=31536000, immutable")); err != nil {
			return "", "", false, err
		}
		st := "passed"
		if pol.RequireModeration {
			st = "pending"
		}
		paletteJSON, _ := json.Marshal(meta.ColorPalette)
		exifJSON, _ := json.Marshal(meta.ExifData)
		if err := w.pool.QueryRow(ctx, `
			INSERT INTO storage_objects (sha256, storage_engine, object_key, mime_type, size_bytes, width, height, dominant_color, color_palette, exif_data, moderation_status)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
			ON CONFLICT (sha256) DO UPDATE SET moderation_status = CASE WHEN EXCLUDED.moderation_status = 'pending' THEN 'pending' ELSE storage_objects.moderation_status END, updated_at = NOW()
			RETURNING id
		`, shaHex, engine, objectKey, mimeType, int64(len(data)), meta.Width, meta.Height, meta.DominantColor, paletteJSON, exifJSON, st).Scan(&objID); err != nil {
			return "", "", false, err
		}
		modStatus = st
	} else {
		// Existing object: reuse it (instant dedup). Re-read engine/key
		// for the moderation enqueue and the direct URL below.
		_ = w.pool.QueryRow(ctx, `SELECT storage_engine, object_key FROM storage_objects WHERE id = $1`, objID).Scan(&engine, &objectKey)
	}

	shortCode, err := w.createTelegramAssetLink(ctx, ownerID, objID, filename)
	if err != nil {
		return "", "", false, err
	}

	// Moderation check, same as a web upload (the NoopModerator passes
	// it through when no webhook is configured; the stale-pending sweep
	// is the backstop if the enqueue is dropped). Moderation gets the
	// signed URL so the external service can fetch a still-pending
	// image; the user gets the permanent link-only URL.
	if err := w.EnqueueModeration(ModerationPayload{
		ObjectID:  objID,
		ImageURL:  w.telegramDirectURL(shortCode),
		SHA256:    shaHex,
		Engine:    engine,
		ObjectKey: objectKey,
	}); err != nil {
		log.Printf("[telegram-bot] moderation enqueue failed for asset %s (object %d): %v; image stays pending until the requeue sweep picks it up", shortCode, objID, err)
	}
	return shortCode, w.telegramPublicURL(shortCode), modStatus == "pending", nil
}

// createTelegramAssetLink mirrors handlers.createAssetLinkWithSession for
// the bound owner: quota/monthly-limit checks under a row lock, ref_count
// increment, asset row, storage accounting. The asset is unlisted
// (link-only). Short codes are retried on a (vanishingly
// unlikely) collision.
func (w *BackgroundWorker) createTelegramAssetLink(ctx context.Context, ownerID, objID int64, origName string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		shortCode, err := w.createTelegramAssetLinkOnce(ctx, ownerID, objID, origName)
		if err == nil {
			return shortCode, nil
		}
		lastErr = err
		if !strings.Contains(err.Error(), "duplicate key") {
			return "", err
		}
	}
	return "", lastErr
}

func (w *BackgroundWorker) createTelegramAssetLinkOnce(ctx context.Context, ownerID, objID int64, origName string) (string, error) {
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var actualSize int64
	if err := tx.QueryRow(ctx, `SELECT size_bytes FROM storage_objects WHERE id=$1 AND blob_deleted=FALSE AND moderation_status<>'blocked'`, objID).Scan(&actualSize); err != nil {
		return "", errors.New("图片对象不存在或不可用")
	}
	var used, quota int64
	var monthlyLimit int
	if err := tx.QueryRow(ctx, `
		SELECT u.storage_used_bytes,COALESCE(u.storage_quota_override,rp.storage_quota_bytes),rp.monthly_upload_limit
		FROM users u JOIN role_policies rp ON rp.role=u.role
		WHERE u.id=$1 AND u.status='active' FOR UPDATE OF u
	`, ownerID).Scan(&used, &quota, &monthlyLimit); err != nil {
		return "", err
	}
	if actualSize < 0 || used > quota || actualSize > quota-used {
		return "", errors.New("存储配额不足")
	}
	if monthlyLimit > 0 {
		var count int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM user_assets WHERE user_id=$1 AND created_at>=date_trunc('month',NOW())`, ownerID).Scan(&count); err != nil {
			return "", err
		}
		if count >= monthlyLimit {
			return "", errors.New("已达到本月上传次数上限")
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE storage_objects SET ref_count=ref_count+1,updated_at=NOW() WHERE id=$1 AND blob_deleted=FALSE AND moderation_status<>'blocked'`, objID)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() != 1 {
		return "", errors.New("图片对象不可用，请重新上传")
	}
	shortCode := tgRandomCode(8)
	var assetID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO user_assets (short_code, user_id, object_id, album_id, original_name, visibility, access_password_hash, expires_at)
		VALUES ($1,$2,$3,NULL,$4,'unlisted','',NULL)
		RETURNING id
	`, shortCode, ownerID, objID, origName).Scan(&assetID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET storage_used_bytes=storage_used_bytes+$1 WHERE id=$2`, actualSize, ownerID); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	db.RecordDailyStat(ctx, w.pool, &ownerID, 1, 0, actualSize)
	return shortCode, nil
}

// telegramDirectURL builds the signed link used for the moderation
// payload: like the web path's restricted branch, it emits a 2-hour
// signed /raw URL so the moderation service can fetch a still-pending
// image, which the unsigned link would 451.
func (w *BackgroundWorker) telegramDirectURL(shortCode string) string {
	base := ""
	if w.cfg != nil {
		base = strings.TrimRight(w.cfg.CDNPublicURL, "/")
	}
	if w.cfg == nil {
		return base + "/raw/" + shortCode
	}
	exp := time.Now().Add(2 * time.Hour).Unix()
	sig := tgSignRawURL(w.cfg.JWTSecret, shortCode, exp)
	return fmt.Sprintf("%s/raw/%s?exp=%d&sig=%s", base, shortCode, exp, sig)
}

// telegramPublicURL builds the permanent link-only URL replied to the
// user. Unlisted images are served from the unsigned /raw URL once
// passed, so the link never expires; while pending it 451s, which the
// "审核中" note covers.
func (w *BackgroundWorker) telegramPublicURL(shortCode string) string {
	base := ""
	if w.cfg != nil {
		base = strings.TrimRight(w.cfg.CDNPublicURL, "/")
	}
	return base + "/raw/" + shortCode
}

// tgSignRawURL mirrors handlers.signRawURL: HMAC-SHA256 of
// "raw:<code>:<exp>" under the JWT secret, first 32 hex chars.
func tgSignRawURL(secret, shortCode string, expUnix int64) string {
	if secret == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(fmt.Sprintf("raw:%s:%d", shortCode, expUnix)))
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

const tgShortAlphabet = "23456789abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ"

func tgRandomCode(n int) string {
	b := make([]byte, n)
	max := big.NewInt(int64(len(tgShortAlphabet)))
	for i := range b {
		v, _ := rand.Int(rand.Reader, max)
		b[i] = tgShortAlphabet[v.Int64()]
	}
	return string(b)
}
