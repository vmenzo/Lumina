package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"lumina-imagehost/internal/worker"
)

// The bind-code endpoints use the same secretsServer fixture as the other
// settings tests; the admin principal doubles as "the current user" here
// because the endpoints only need a real user id.
func TestTelegramBindingEndpoints(t *testing.T) {
	s, pool := secretsServer(t)
	ctx := context.Background()
	uid := secretsAdmin.UserID

	// Not bound yet.
	w := adminCall(t, s.GetMyTelegramBinding, "")
	if w.Code != http.StatusOK {
		t.Fatalf("get binding: %d %s", w.Code, w.Body)
	}
	var status struct {
		Bound bool `json:"bound"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || status.Bound {
		t.Fatalf("initial binding = %+v, %v", status, err)
	}

	// Generate a code: shown once, 8 characters.
	w = adminCall(t, s.CreateTelegramBindCode, "")
	if w.Code != http.StatusOK {
		t.Fatalf("create code: %d %s", w.Code, w.Body)
	}
	var created struct {
		Code      string `json:"code"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || len(created.Code) != 8 || created.ExpiresAt == "" {
		t.Fatalf("created code = %+v, %v", created, err)
	}

	// Immediate regeneration is cooling down.
	w = adminCall(t, s.CreateTelegramBindCode, "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("second create: %d, want 429", w.Code)
	}

	// Simulate the bot consuming the code for chat 42.
	if _, _, err := worker.ConsumeTelegramBindCode(ctx, pool, s.Cfg.LocalSignSecret, created.Code, 42, "alice"); err != nil {
		t.Fatal(err)
	}
	w = adminCall(t, s.GetMyTelegramBinding, "")
	var bound struct {
		Bound            bool   `json:"bound"`
		ChatID           int64  `json:"chat_id"`
		TelegramUsername string `json:"telegram_username"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &bound); err != nil || !bound.Bound || bound.ChatID != 42 || bound.TelegramUsername != "alice" {
		t.Fatalf("after bind = %+v, %v", bound, err)
	}

	// Admin list shows the binding; admin unbind removes it.
	w = adminCall(t, s.AdminListTelegramBindings, "")
	var list struct {
		Bindings []worker.TelegramBinding `json:"bindings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Bindings) != 1 || list.Bindings[0].UserID != uid {
		t.Fatalf("admin list = %+v, %v", list, err)
	}
	w = adminCall(t, s.AdminUnbindTelegram, "", "chatId", "42")
	if w.Code != http.StatusOK {
		t.Fatalf("admin unbind: %d %s", w.Code, w.Body)
	}
	w = adminCall(t, s.GetMyTelegramBinding, "")
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || status.Bound {
		t.Fatalf("after admin unbind = %+v, %v", status, err)
	}

	// Unbinding by the user also works (rebind first).
	if _, err := pool.Exec(ctx, `UPDATE telegram_bind_codes SET created_at = NOW() - INTERVAL '61 seconds' WHERE user_id = $1`, uid); err != nil {
		t.Fatal(err)
	}
	w = adminCall(t, s.CreateTelegramBindCode, "")
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || len(created.Code) != 8 {
		t.Fatalf("recreate code = %+v, %v", created, err)
	}
	if _, _, err := worker.ConsumeTelegramBindCode(ctx, pool, s.Cfg.LocalSignSecret, created.Code, 42, "alice"); err != nil {
		t.Fatal(err)
	}
	w = adminCall(t, s.UnbindMyTelegram, "")
	if w.Code != http.StatusOK {
		t.Fatalf("unbind: %d %s", w.Code, w.Body)
	}
	w = adminCall(t, s.GetMyTelegramBinding, "")
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || status.Bound {
		t.Fatalf("after unbind = %+v, %v", status, err)
	}
}
