package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/kyronixai/coding-studio-backend/internal/auth"
	"github.com/kyronixai/coding-studio-backend/internal/config"
	"github.com/kyronixai/coding-studio-backend/internal/store"
)

func TestKeyStoreAndChatLifecycle(t *testing.T) {
	// Mock KyronixCore server
	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer kyr_live_test_123456" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/customagents":
			_, _ = w.Write([]byte(`[]`))
		case "/api/init-chat":
			_, _ = w.Write([]byte(`{"sessionId":"sess_abc","agent":"coding","status":"initialized"}`))
		case "/api/agents/coding":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["provider"] != "groq" || body["model"] != "openai/gpt-oss-20b" {
				t.Fatalf("unexpected provider/model: %v / %v", body["provider"], body["model"])
			}
			_, _ = w.Write([]byte(`{"response":"Hello from Groq GPT-OSS","sessionId":"sess_abc","executionId":"exec_1","creditsRemaining":0}`))
		case "/api/close-chat":
			_, _ = w.Write([]byte(`{"success":true,"status":"closing"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockCore.Close()

	cfg := &config.Config{
		Port:            "8080",
		SessionSecret:   "test-secret-key-32-bytes-minimum!",
		KyronixBaseURL:  mockCore.URL,
		DefaultProvider: "groq",
		DefaultModel:    "openai/gpt-oss-20b",
		DataDir:         t.TempDir(),
	}

	ks, err := store.NewKeyStore(cfg.DataDir, cfg.SessionSecret)
	if err != nil {
		t.Fatalf("NewKeyStore failed: %v", err)
	}

	authMgr := auth.NewManager("cid", "csec", "http://localhost:8080/auth/github/callback", cfg.SessionSecret)
	h := New(cfg, ks)

	r := chi.NewRouter()
	r.Use(authMgr.RequireAuth)
	r.Get("/auth/me", h.HandleMe)
	r.Post("/api/settings/kyronix-key", h.HandleSaveKyronixKey)
	r.Post("/api/chat/init", h.HandleInitChat)
	r.Post("/api/chat/run", h.HandleRunChat)
	r.Post("/api/chat/close", h.HandleCloseChat)

	token, err := authMgr.SignToken(auth.User{
		ID:    42,
		Login: "harshitnakrani",
		Name:  "Harshit Nakrani",
	}, time.Hour)
	if err != nil {
		t.Fatalf("SignToken failed: %v", err)
	}

	// 1. Save Kyronix API key
	saveBody, _ := json.Marshal(map[string]string{"apiKey": "kyr_live_test_123456"})
	req := httptest.NewRequest(http.MethodPost, "/api/settings/kyronix-key", bytes.NewReader(saveBody))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save key expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Init chat
	req = httptest.NewRequest(http.MethodPost, "/api/chat/init", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("init chat expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Run chat with Groq + openai/gpt-oss-20b
	req = httptest.NewRequest(http.MethodPost, "/api/chat/run", bytes.NewReader([]byte(`{"sessionId":"sess_abc","input":"ping"}`)))
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("run chat expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Close chat
	req = httptest.NewRequest(http.MethodPost, "/api/chat/close", bytes.NewReader([]byte(`{"sessionId":"sess_abc"}`)))
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("close chat expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}
