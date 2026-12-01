package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConnectionSendsVisionRequest(t *testing.T) {
	for _, key := range []string{"test-key", ""} {
		t.Run("key="+key, func(t *testing.T) {
			called := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
					t.Error("probe must use the image analysis endpoint")
				}
				expectedAuth := ""
				if key != "" {
					expectedAuth = "Bearer " + key
				}
				if r.Header.Get("Authorization") != expectedAuth {
					t.Error("incorrect provider authentication")
				}
				var payload struct {
					Model    string `json:"model"`
					Messages []struct {
						Content []struct {
							Type     string `json:"type"`
							ImageURL struct {
								URL string `json:"url"`
							} `json:"image_url"`
						} `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
					return
				}
				if payload.Model != "vision-test" || len(payload.Messages) != 1 || len(payload.Messages[0].Content) != 2 {
					t.Error("missing model or multimodal message")
					return
				}
				uri := payload.Messages[0].Content[1].ImageURL.URL
				data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, "data:image/png;base64,"))
				if err != nil {
					t.Error(err)
				}
				if _, err := png.Decode(strings.NewReader(string(data))); err != nil {
					t.Error("test must send a valid PNG image")
				}
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"caption\":\"双色图片\",\"tags\":[\"红色\",\"蓝色\"]}"}}]}`))
			}))
			defer srv.Close()
			if err := TestConnection(context.Background(), Settings{APIBase: srv.URL + "/v1", APIKey: key, Model: "vision-test"}); err != nil || !called {
				t.Fatalf("image probe failed: %v", err)
			}
		})
	}
}

func TestProviderFailuresDoNotFallBackOrLeakSecrets(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 429, 500} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte("private-test-key " + r.Header.Get("Authorization")))
		}))
		settings := Settings{Enabled: true, APIBase: srv.URL, APIKey: "private-test-key", Model: "vision"}
		result, err := AnalyzeImage(context.Background(), settings, []byte("image"), "image/png", "photo.png", "#ffffff", 32, 32)
		if err == nil || result.Provider == "local-heuristic" || strings.Contains(err.Error(), settings.APIKey) {
			t.Errorf("status %d must produce a sanitized error, got %v", status, err)
		}
		srv.Close()
	}
}

func TestEmptyResponsesFailConnectionTest(t *testing.T) {
	for _, body := range []string{`{}`, `{"choices":[{"message":{"content":""}}]}`, `{"choices":[{"message":{"content":"{}"}}]}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		if err := TestConnection(context.Background(), Settings{APIBase: srv.URL, Model: "vision"}); err == nil {
			t.Errorf("invalid response must not pass connection test: %s", body)
		}
		srv.Close()
	}
}

func TestRedirectDoesNotSendKeyToAnotherEndpoint(t *testing.T) {
	forwarded := false
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { forwarded = true }))
	defer destination.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	if err := TestConnection(context.Background(), Settings{APIBase: source.URL, Model: "vision", APIKey: "secret"}); err == nil || forwarded {
		t.Fatal("connection test must reject redirects")
	}
}

func TestDisabledAIUsesLocalTagsAndEnabledAIHonorsDeadline(t *testing.T) {
	result, err := AnalyzeImage(context.Background(), Settings{}, nil, "image/png", "wallpaper.png", "#ffffff", 32, 32)
	if err != nil || result.Provider != "local-heuristic" {
		t.Fatal("disabled AI should still allow local tagging")
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	err = TestConnection(ctx, Settings{APIBase: "http://127.0.0.1:1", Model: "vision"})
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("expected timeout error, got %v", err)
	}
}
