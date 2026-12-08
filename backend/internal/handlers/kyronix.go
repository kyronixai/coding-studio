package handlers

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/kyronixai/coding-studio-backend/internal/auth"
	"github.com/kyronixai/coding-studio-backend/internal/config"
	"github.com/kyronixai/coding-studio-backend/internal/store"
	"github.com/kyronixai/runtime-go"
)

type Handler struct {
	cfg      *config.Config
	keyStore *store.KeyStore
	pg       *store.PostgresStore

	wsMu    sync.RWMutex
	wsConns map[int64]runtime.WebSocketConn
}

func New(cfg *config.Config, keyStore *store.KeyStore, pg ...*store.PostgresStore) *Handler {
	var pgStore *store.PostgresStore
	if len(pg) > 0 {
		pgStore = pg[0]
	}
	return &Handler{
		cfg:      cfg,
		keyStore: keyStore,
		pg:       pgStore,
		wsConns:  make(map[int64]runtime.WebSocketConn),
	}
}

func (h *Handler) ensureUserInDB(ctx context.Context, user auth.User) {
	if h.pg == nil || user.ID == 0 {
		return
	}
	if err := h.pg.UpsertUser(ctx, store.DBUser{
		GitHubID:   user.ID,
		Login:      user.Login,
		Name:       user.Name,
		Email:      user.Email,
		AvatarURL:  user.AvatarURL,
		ProfileURL: user.ProfileURL,
	}); err != nil {
		log.Printf("[db] UpsertUser failed for user=%d: %v", user.ID, err)
	}
}

func (h *Handler) HandleMe(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	h.ensureUserInDB(r.Context(), user)

	_, settings, err := h.keyStore.Get(user.ID)
	hasKey := err == nil

	writeJSON(w, http.StatusOK, map[string]any{
		"user":          user,
		"hasKyronixKey": hasKey,
		"keyMask":       settings.KeyMask,
		"customAgentId": settings.CustomAgentID,
		"provider":      h.cfg.DefaultProvider,
		"model":         h.cfg.DefaultModel,
	})
}

type saveKeyRequest struct {
	APIKey        string `json:"apiKey"`
	CustomAgentID string `json:"customAgentId,omitempty"`
}

func (h *Handler) HandleSaveKyronixKey(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	var req saveKeyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	apiKey := strings.TrimSpace(req.APIKey)
	if !strings.HasPrefix(apiKey, "kyr_") || len(apiKey) < 12 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Kyronix API key format (must start with kyr_)"})
		return
	}

	// Verify key connectivity against KyronixCore using an API-key authenticated lifecycle call.
	client, err := runtime.NewClient(runtime.Config{
		APIKey:  apiKey,
		BaseURL: h.cfg.KyronixBaseURL,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	probeSess, err := client.InitChat(r.Context(), runtime.InitChatOptions{Agent: "coding"})
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "KyronixCore rejected the API key: " + err.Error()})
		return
	}
	_, _ = client.CloseChat(r.Context(), probeSess.ID())

	settings, err := h.keyStore.Save(user.ID, apiKey, strings.TrimSpace(req.CustomAgentID))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to persist key"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success":       true,
		"keyMask":       settings.KeyMask,
		"customAgentId": settings.CustomAgentID,
	})
}

func (h *Handler) HandleDeleteKyronixKey(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if err := h.keyStore.Delete(user.ID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete key"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"success": true})
}

func (h *Handler) HandleListAgents(w http.ResponseWriter, r *http.Request) {
	client, ok := h.clientForRequest(w, r)
	if !ok {
		return
	}

	customAgents, err := client.ListCustomAgents(r.Context())
	if err != nil {
		customAgents = nil
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"builtin": []map[string]string{
			{"slug": "coding", "name": "Coding Agent"},
			{"slug": "research", "name": "Research Agent"},
			{"slug": "database", "name": "Database Agent"},
			{"slug": "sales", "name": "Sales Agent"},
		},
		"custom": customAgents,
	})
}

func (h *Handler) clientForRequest(w http.ResponseWriter, r *http.Request) (*runtime.Client, bool) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return nil, false
	}

	apiKey, _, err := h.keyStore.Get(user.ID)
	if err != nil {
		writeJSON(w, http.StatusPreconditionFailed, map[string]string{
			"error": "Kyronix API key not configured. Please add your kyr_... key in settings.",
			"code":  "KYRONIX_KEY_REQUIRED",
		})
		return nil, false
	}

	client, err := runtime.NewClient(runtime.Config{
		APIKey:  apiKey,
		BaseURL: h.cfg.KyronixBaseURL,
		WS:      h.getWSConn(user.ID),
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return nil, false
	}
	return client, true
}

func (h *Handler) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	wsConn, err := runtime.AcceptWebSocket(w, r)
	if err != nil {
		return
	}

	h.wsMu.Lock()
	if prev, exists := h.wsConns[user.ID]; exists && prev != nil {
		_ = prev.Close()
	}
	h.wsConns[user.ID] = wsConn
	h.wsMu.Unlock()
	log.Printf("[ws] connected user=%d", user.ID)

	<-r.Context().Done()
	log.Printf("[ws] disconnected user=%d", user.ID)
}

func (h *Handler) getWSConn(userID int64) runtime.WebSocketConn {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	return h.wsConns[userID]
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
