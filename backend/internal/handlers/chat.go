package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/kyronixai/coding-studio-backend/internal/auth"
	"github.com/kyronixai/coding-studio-backend/internal/store"
	"github.com/kyronixai/runtime-go"
)

type initChatRequest struct {
	Agent         string `json:"agent,omitempty"`
	CustomAgentID string `json:"customAgentId,omitempty"`
	Workspace     string `json:"workspace,omitempty"`
}

func (h *Handler) HandleInitChat(w http.ResponseWriter, r *http.Request) {
	client, ok := h.clientForRequest(w, r)
	if !ok {
		return
	}

	var req initChatRequest
	_ = json.NewDecoder(r.Body).Decode(&req)

	agent := req.Agent
	if agent == "" && req.CustomAgentID == "" {
		agent = "coding"
	}

	customAgentID := req.CustomAgentID
	if customAgentID == "" {
		if user, ok := auth.UserFromContext(r.Context()); ok {
			if _, settings, err := h.keyStore.Get(user.ID); err == nil && settings.CustomAgentID != "" {
				customAgentID = settings.CustomAgentID
			} else if h.cfg.CustomAgentID != "" {
				customAgentID = h.cfg.CustomAgentID
			}
		}
	}

	session, err := client.InitChat(r.Context(), runtime.InitChatOptions{
		Agent:         agent,
		CustomAgentID: customAgentID,
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to initialize chat: " + err.Error()})
		return
	}

	if user, ok := auth.UserFromContext(r.Context()); ok && h.pg != nil {
		h.ensureUserInDB(r.Context(), user)
		if err := h.pg.CreateChat(r.Context(), store.DBChat{
			SessionID:     session.ID(),
			UserID:        user.ID,
			Title:         "New Conversation",
			Workspace:     req.Workspace,
			Agent:         agent,
			CustomAgentID: customAgentID,
		}); err != nil {
			log.Printf("[db] CreateChat failed session=%s: %v", session.ID(), err)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"sessionId":     session.ID(),
		"agent":         agent,
		"customAgentId": customAgentID,
		"status":        "initialized",
	})
}

type loadChatRequest struct {
	SessionID string `json:"sessionId"`
}

func (h *Handler) HandleLoadChat(w http.ResponseWriter, r *http.Request) {
	client, ok := h.clientForRequest(w, r)
	if !ok {
		return
	}

	var req loadChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SessionID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sessionId is required"})
		return
	}

	session, err := client.LoadChat(r.Context(), req.SessionID)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to load chat: " + err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"sessionId": session.ID(),
		"status":    "loaded",
	})
}

type chatRunRequest struct {
	SessionID     string `json:"sessionId"`
	Input         string `json:"input"`
	Agent         string `json:"agent,omitempty"`
	CustomAgentID string `json:"customAgentId,omitempty"`
	Provider      string `json:"provider,omitempty"`
	Model         string `json:"model,omitempty"`
}

func (h *Handler) HandleStreamChat(w http.ResponseWriter, r *http.Request) {
	client, ok := h.clientForRequest(w, r)
	if !ok {
		return
	}

	var req chatRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Input == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "input is required"})
		return
	}

	opts := h.resolveStreamOptions(r, req)

	if user, ok := auth.UserFromContext(r.Context()); ok && h.pg != nil && req.SessionID != "" {
		h.ensureUserInDB(r.Context(), user)
		if err := h.pg.UpdateChatOnMessage(r.Context(), req.SessionID, user.ID, req.Input); err != nil {
			log.Printf("[db] UpdateChatOnMessage failed session=%s: %v", req.SessionID, err)
		}
	}

	flusher, canFlush := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	hasWS := client.GetConfig().WS != nil
	const maxTurns = 5

	var finalResp *runtime.RunResponse
	for turn := 0; turn < maxTurns; turn++ {
		var turnText strings.Builder
		opts.OnChunk = func(token string) error {
			turnText.WriteString(token)
			payload, _ := json.Marshal(map[string]string{"token": token})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
			if canFlush {
				flusher.Flush()
			}
			return nil
		}

		var (
			resp *runtime.RunResponse
			err  error
		)
		for attempt := 0; attempt < 3; attempt++ {
			turnText.Reset()
			if req.SessionID != "" {
				session := client.GetSession(req.SessionID)
				resp, err = session.Stream(r.Context(), opts)
			} else {
				resp, err = client.Stream(r.Context(), opts)
			}
			if err == nil || turnText.Len() > 0 || !isRateLimitError(err) || attempt == 2 {
				break
			}
			wait := parseRetryDelay(err)
			log.Printf("[chat] turn=%d hit 429 rate limit, retrying in %v (attempt %d/3)", turn, wait, attempt+1)
			select {
			case <-time.After(wait):
			case <-r.Context().Done():
				err = r.Context().Err()
				break
			}
		}

		if err != nil {
			errPayload, _ := json.Marshal(map[string]any{"type": "error", "error": err.Error()})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", errPayload)
			if canFlush {
				flusher.Flush()
			}
			return
		}
		finalResp = resp

		fullReply := turnText.String()
		if fullReply == "" && resp != nil {
			fullReply = resp.Response
		}

		if !hasWS || !strings.Contains(fullReply, "<tool") {
			log.Printf("[chat] turn=%d ending loop (hasWS=%t, hasToolTag=%t)", turn, hasWS, strings.Contains(fullReply, "<tool"))
			break
		}

		// Execute KML tools remotely on the connected Executor SDK via WebSocket tunnel
		log.Printf("[chat] turn=%d dispatching KML over WS", turn)
		results, wsErr := client.ExecuteKmlOverWs(r.Context(), fullReply)
		if wsErr != nil {
			log.Printf("[chat] turn=%d ExecuteKmlOverWs error: %v", turn, wsErr)
			errPayload, _ := json.Marshal(map[string]any{"type": "error", "error": "WebSocket tool execution failed: " + wsErr.Error()})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", errPayload)
			if canFlush {
				flusher.Flush()
			}
			return
		}
		log.Printf("[chat] turn=%d ExecuteKmlOverWs returned %d results", turn, len(results))
		if len(results) == 0 {
			break
		}

		toolPayload, _ := json.Marshal(map[string]any{"type": "tools", "results": results})
		_, _ = fmt.Fprintf(w, "data: %s\n\n", toolPayload)
		if canFlush {
			flusher.Flush()
		}

		var sb strings.Builder
		sb.WriteString("Local tool execution results:\n")
		for _, res := range results {
			sb.WriteString(fmt.Sprintf("<tool_result name=%q success=%t>\n%s\n%s</tool_result>\n", res.Tool, res.Success, res.Output, res.Error))
		}
		opts.Input = sb.String()
	}

	donePayload, _ := json.Marshal(map[string]any{"type": "done", "result": finalResp})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", donePayload)
	if canFlush {
		flusher.Flush()
	}
}

func (h *Handler) HandleRunChat(w http.ResponseWriter, r *http.Request) {
	client, ok := h.clientForRequest(w, r)
	if !ok {
		return
	}

	var req chatRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Input == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "input is required"})
		return
	}

	sOpts := h.resolveStreamOptions(r, req)
	runOpts := runtime.RunOptions{
		Agent:         sOpts.Agent,
		CustomAgentID: sOpts.CustomAgentID,
		Input:         sOpts.Input,
		SessionID:     sOpts.SessionID,
		Provider:      sOpts.Provider,
		Model:         sOpts.Model,
	}

	var (
		resp *runtime.RunResponse
		err  error
	)
	if req.SessionID != "" {
		resp, err = client.GetSession(req.SessionID).Run(r.Context(), runOpts)
	} else {
		resp, err = client.Run(r.Context(), runOpts)
	}
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) HandleListChats(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if h.pg == nil {
		writeJSON(w, http.StatusOK, map[string]any{"chats": []any{}})
		return
	}
	chats, err := h.pg.ListChatsByUser(r.Context(), user.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list chats: " + err.Error()})
		return
	}
	if chats == nil {
		chats = []store.DBChat{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"chats": chats})
}

func (h *Handler) HandleRenameChat(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	sessionID := chi.URLParam(r, "sessionId")
	if sessionID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sessionId is required"})
		return
	}
	var req struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Title) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title is required"})
		return
	}
	if h.pg != nil {
		if err := h.pg.RenameChat(r.Context(), sessionID, user.ID, req.Title); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to rename chat: " + err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "sessionId": sessionID, "title": strings.TrimSpace(req.Title)})
}

func (h *Handler) HandleDeleteChat(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	sessionID := chi.URLParam(r, "sessionId")
	if sessionID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sessionId is required"})
		return
	}
	if h.pg != nil {
		if err := h.pg.DeleteChat(r.Context(), sessionID, user.ID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete chat: " + err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "sessionId": sessionID})
}

func (h *Handler) HandleGetHistory(w http.ResponseWriter, r *http.Request) {
	client, ok := h.clientForRequest(w, r)
	if !ok {
		return
	}

	sessionID := chi.URLParam(r, "sessionId")
	if sessionID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sessionId is required"})
		return
	}

	history, err := client.GetSession(sessionID).GetHistory(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to fetch session history: " + err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, history)
}

func (h *Handler) HandleCloseChat(w http.ResponseWriter, r *http.Request) {
	client, ok := h.clientForRequest(w, r)
	if !ok {
		return
	}

	var req loadChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SessionID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sessionId is required"})
		return
	}

	resp, err := client.CloseChat(r.Context(), req.SessionID)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to close chat: " + err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) resolveStreamOptions(r *http.Request, req chatRunRequest) runtime.StreamOptions {
	provider := req.Provider
	if provider == "" {
		provider = h.cfg.DefaultProvider
	}
	model := req.Model
	if model == "" {
		model = h.cfg.DefaultModel
	}
	agent := req.Agent
	customAgentID := req.CustomAgentID

	if customAgentID == "" {
		if user, ok := auth.UserFromContext(r.Context()); ok {
			if _, settings, err := h.keyStore.Get(user.ID); err == nil && settings.CustomAgentID != "" {
				customAgentID = settings.CustomAgentID
			} else if h.cfg.CustomAgentID != "" {
				customAgentID = h.cfg.CustomAgentID
			}
		}
	}
	if agent == "" && customAgentID == "" {
		agent = "coding"
	}

	return runtime.StreamOptions{
		Agent:         agent,
		CustomAgentID: customAgentID,
		Input:         req.Input,
		SessionID:     req.SessionID,
		Provider:      provider,
		Model:         model,
	}
}

var retryAfterRe = regexp.MustCompile(`(?i)try again in\s+([0-9]+(?:\.[0-9]+)?)\s*(ms|s)`)

func isRateLimitError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "status 429") || strings.Contains(msg, "rate_limit_exceeded") || strings.Contains(msg, "rate limit")
}

func parseRetryDelay(err error) time.Duration {
	if err == nil {
		return 1500 * time.Millisecond
	}
	m := retryAfterRe.FindStringSubmatch(err.Error())
	if len(m) == 3 {
		if val, pErr := strconv.ParseFloat(m[1], 64); pErr == nil && val > 0 {
			var d time.Duration
			if strings.EqualFold(m[2], "ms") {
				d = time.Duration(val)*time.Millisecond + 250*time.Millisecond
			} else {
				d = time.Duration(val*float64(time.Second)) + 250*time.Millisecond
			}
			if d > 5*time.Second {
				return 5 * time.Second
			}
			if d < 500*time.Millisecond {
				return 500 * time.Millisecond
			}
			return d
		}
	}
	return 1500 * time.Millisecond
}
