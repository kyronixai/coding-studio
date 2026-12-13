package app

import (
	"bufio"
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kyronixai/executor-go"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type AuthState struct {
	Authenticated  bool   `json:"authenticated"`
	User           any    `json:"user,omitempty"`
	HasKyronixKey  bool   `json:"hasKyronixKey"`
	KeyMask        string `json:"keyMask,omitempty"`
	CustomAgentID  string `json:"customAgentId,omitempty"`
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	BackendURL     string `json:"backendUrl"`
	LocalStreamURL string `json:"localStreamUrl,omitempty"`
}

type ConversationMeta struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Workspace   string `json:"workspace"`
	UpdatedAt   string `json:"updatedAt"`
	Agent       string `json:"agent"`
	CustomAgent string `json:"customAgentId,omitempty"`
}

type StudioService struct {
	app            *application.App
	backendURL     string
	localStreamURL string
	httpClient     *http.Client
	streamClient   *http.Client

	mu               sync.RWMutex
	sessionToken     string
	githubToken      string
	workspaceDir     string
	termCwd          string
	workspaces       []string
	conversations    []ConversationMeta
	alwaysAllowRules []string
	exec             *executor.KyronixExecutor
	wsCancel         context.CancelFunc
	wsConnected      bool
	toolEventCh      chan map[string]any
	statePath        string
}

type persistedState struct {
	SessionToken     string             `json:"sessionToken"`
	GitHubToken      string             `json:"githubToken,omitempty"`
	WorkspaceDir     string             `json:"workspaceDir"`
	Workspaces       []string           `json:"workspaces"`
	Conversations    []ConversationMeta `json:"conversations"`
	AlwaysAllowRules []string           `json:"alwaysAllowRules,omitempty"`
}

func NewStudioService(backendURL string) *StudioService {
	if backendURL == "" {
		backendURL = "http://localhost:8080"
	}
	home, _ := os.UserHomeDir()
	stateDir := filepath.Join(home, ".coding-studio")
	_ = os.MkdirAll(stateDir, 0o700)

	cwd, _ := os.Getwd()
	s := &StudioService{
		backendURL:   strings.TrimRight(backendURL, "/"),
		httpClient:   &http.Client{Timeout: 120 * time.Second},
		streamClient: &http.Client{Timeout: 0},
		workspaceDir: cwd,
		workspaces:   []string{cwd},
		exec:         executor.NewKyronixExecutor(cwd),
		statePath:    filepath.Join(stateDir, "state.json"),
	}
	s.registerCustomTools(s.exec, cwd)
	s.loadState()
	s.startLocalStreamServer()
	s.ensureExecutorWS()
	return s
}

func (s *StudioService) startLocalStreamServer() {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Printf("[desktop] failed to start local stream server: %v", err)
		return
	}
	s.localStreamURL = "http://" + ln.Addr().String()

	withCORS := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next(w, r)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/local-api/chat/send", withCORS(s.httpSendMessage))
	mux.HandleFunc("/local-api/permission/respond", withCORS(s.httpPermissionRespond))

	srv := &http.Server{Handler: mux}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("[desktop] local stream server stopped: %v", err)
		}
	}()
	log.Printf("[desktop] local SSE stream server listening on %s", s.localStreamURL)
}

func (s *StudioService) SetApp(app *application.App) {
	s.app = app
}

func (s *StudioService) ensureExecutorWS() {
	s.mu.Lock()
	if s.wsCancel != nil {
		s.wsCancel()
		s.wsCancel = nil
	}
	s.wsConnected = false
	token := s.sessionToken
	dir := s.workspaceDir
	if token == "" {
		exec := executor.NewKyronixExecutor(dir)
		s.registerCustomTools(exec, dir)
		exec.OnPermissionRequest(s.makePermissionHandler())
		exec.OnCommandOutput(s.makeCommandOutputHandler())
		rules := append([]string(nil), s.alwaysAllowRules...)
		exec.ImportAlwaysAllowRules(rules)
		s.exec = exec
		s.mu.Unlock()
		return
	}

	wsURL := strings.Replace(s.backendURL, "http://", "ws://", 1)
	wsURL = strings.Replace(wsURL, "https://", "wss://", 1) + "/api/ws"
	ctx, cancel := context.WithCancel(context.Background())
	s.wsCancel = cancel
	s.mu.Unlock()

	headers := http.Header{"Authorization": {"Bearer " + token}}
	exec, err := executor.NewKyronixExecutorWithOptions(ctx, executor.Options{
		BasePath:            dir,
		WSURL:               wsURL,
		Headers:             headers,
		OnPermissionRequest: s.makePermissionHandler(),
		OnCommandOutput:     s.makeCommandOutputHandler(),
		OnWSError: func(err error) {
			log.Printf("[desktop] WS error: %v", err)
			s.mu.Lock()
			s.wsConnected = false
			s.mu.Unlock()
		},
		OnKMLResults: func(results []executor.ExecutionResult, filesEdited []executor.FileEditStat) {
			log.Printf("[desktop] OnKMLResults: %d results, %d filesEdited", len(results), len(filesEdited))
			s.mu.RLock()
			ch := s.toolEventCh
			s.mu.RUnlock()
			if ch != nil {
				select {
				case ch <- map[string]any{
					"type":        "tools",
					"results":     results,
					"filesEdited": filesEdited,
				}:
				default:
					log.Printf("[desktop] OnKMLResults dropped: toolEventCh full")
				}
			} else {
				log.Printf("[desktop] OnKMLResults dropped: toolEventCh is nil")
			}
		},
	})
	if err != nil {
		cancel()
		return
	}

	s.registerCustomTools(exec, dir)

	s.mu.Lock()
	exec.ImportAlwaysAllowRules(s.alwaysAllowRules)
	s.exec = exec
	s.wsConnected = true
	s.mu.Unlock()
	log.Printf("[desktop] ensureExecutorWS connected to %s (dir=%s)", wsURL, dir)
}

func (s *StudioService) loadState() {
	raw, err := os.ReadFile(s.statePath)
	if err != nil || len(raw) == 0 {
		return
	}
	var st persistedState
	if err := json.Unmarshal(raw, &st); err != nil {
		return
	}
	s.sessionToken = st.SessionToken
	s.githubToken = st.GitHubToken
	if st.WorkspaceDir != "" {
		s.workspaceDir = st.WorkspaceDir
		s.termCwd = st.WorkspaceDir
		s.exec = executor.NewKyronixExecutor(st.WorkspaceDir)
		s.registerCustomTools(s.exec, st.WorkspaceDir)
	} else {
		s.termCwd = s.workspaceDir
	}
	if len(st.Workspaces) > 0 {
		s.workspaces = st.Workspaces
	}
	s.conversations = st.Conversations
	s.alwaysAllowRules = st.AlwaysAllowRules
}

func (s *StudioService) saveStateLocked() {
	st := persistedState{
		SessionToken:     s.sessionToken,
		GitHubToken:      s.githubToken,
		WorkspaceDir:     s.workspaceDir,
		Workspaces:       s.workspaces,
		Conversations:    s.conversations,
		AlwaysAllowRules: s.alwaysAllowRules,
	}
	data, _ := json.MarshalIndent(st, "", "  ")
	_ = os.WriteFile(s.statePath, data, 0o600)
}

func (s *StudioService) emit(name string, payload any) {
	if s.app != nil && s.app.Event != nil {
		s.app.Event.Emit(name, payload)
	}
}

// AssetHandler serves local-api endpoints alongside the embedded Wails frontend assets.
func (s *StudioService) AssetHandler(assets embed.FS) http.Handler {
	subFS, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		panic(err)
	}
	fileServer := application.AssetFileServerFS(subFS)

	mux := http.NewServeMux()
	mux.HandleFunc("/local-api/auth/state", s.httpAuthState)
	mux.HandleFunc("/local-api/auth/github", s.httpStartGitHubLogin)
	mux.HandleFunc("/local-api/auth/logout", s.httpLogout)
	mux.HandleFunc("/local-api/settings/kyronix-key", s.httpSaveKyronixKey)
	mux.HandleFunc("/local-api/settings/github-token", s.httpGitHubToken)
	mux.HandleFunc("/local-api/workspaces", s.httpWorkspaces)
	mux.HandleFunc("/local-api/workspaces/pick", s.httpPickWorkspace)
	mux.HandleFunc("/local-api/chat/init", s.httpInitChat)
	mux.HandleFunc("/local-api/chat/load", s.httpLoadChat)
	mux.HandleFunc("/local-api/chat/history", s.httpChatHistory)
	mux.HandleFunc("/local-api/chat/rename", s.httpRenameChat)
	mux.HandleFunc("/local-api/chat/delete", s.httpDeleteChat)
	mux.HandleFunc("/local-api/chat/send", s.httpSendMessage)
	mux.HandleFunc("/local-api/chat/close", s.httpCloseChat)
	mux.HandleFunc("/local-api/permission/respond", s.httpPermissionRespond)
	mux.HandleFunc("/local-api/terminal/run", s.httpRunTerminal)
	mux.HandleFunc("/local-api/files/tree", s.httpFilesTree)
	mux.HandleFunc("/local-api/files/read", s.httpFilesRead)
	mux.HandleFunc("/local-api/files/raw", s.httpFilesRaw)
	mux.Handle("/", fileServer)

	return mux
}

func (s *StudioService) httpAuthState(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	token := s.sessionToken
	s.mu.RUnlock()

	if token == "" {
		writeJSONResp(w, http.StatusOK, AuthState{
			Authenticated:  false,
			Provider:       "groq",
			Model:          "openai/gpt-oss-20b",
			BackendURL:     s.backendURL,
			LocalStreamURL: s.localStreamURL,
		})
		return
	}

	req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, s.backendURL+"/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := s.httpClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		writeJSONResp(w, http.StatusOK, AuthState{
			Authenticated:  false,
			Provider:       "groq",
			Model:          "openai/gpt-oss-20b",
			BackendURL:     s.backendURL,
			LocalStreamURL: s.localStreamURL,
		})
		return
	}
	defer resp.Body.Close()

	var me struct {
		User          any    `json:"user"`
		HasKyronixKey bool   `json:"hasKyronixKey"`
		KeyMask       string `json:"keyMask"`
		CustomAgentID string `json:"customAgentId"`
		Provider      string `json:"provider"`
		Model         string `json:"model"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&me)

	writeJSONResp(w, http.StatusOK, AuthState{
		Authenticated:  true,
		User:           me.User,
		HasKyronixKey:  me.HasKyronixKey,
		KeyMask:        me.KeyMask,
		CustomAgentID:  me.CustomAgentID,
		Provider:       me.Provider,
		Model:          me.Model,
		BackendURL:     s.backendURL,
		LocalStreamURL: s.localStreamURL,
	})
}

func (s *StudioService) httpStartGitHubLogin(w http.ResponseWriter, r *http.Request) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	callbackURL := fmt.Sprintf("http://%s/callback", ln.Addr().String())
	srv := &http.Server{}
	srv.Handler = http.HandlerFunc(func(cw http.ResponseWriter, cr *http.Request) {
		tok := cr.URL.Query().Get("token")
		if tok != "" {
			s.mu.Lock()
			s.sessionToken = tok
			s.saveStateLocked()
			s.mu.Unlock()
			s.ensureExecutorWS()
			s.emit("auth:updated", map[string]bool{"authenticated": true})
		}
		cw.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = cw.Write([]byte(`<!doctype html><html><body style="font-family:Inter,sans-serif;padding:48px;background:#fcfcfc;color:#111"><h2>Signed in to Coding Studio</h2><p>You can close this browser tab and return to the desktop app.</p><script>setTimeout(()=>window.close(),1200)</script></body></html>`))
		go func() {
			time.Sleep(500 * time.Millisecond)
			_ = srv.Shutdown(context.Background())
		}()
	})

	go func() {
		_ = srv.Serve(ln)
	}()

	loginURL := fmt.Sprintf("%s/auth/github/login?callback=%s", s.backendURL, callbackURL)
	if err := openBrowser(loginURL); err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": "failed to open browser: " + err.Error()})
		return
	}

	writeJSONResp(w, http.StatusOK, map[string]string{"loginUrl": loginURL})
}

func (s *StudioService) httpLogout(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.sessionToken = ""
	s.saveStateLocked()
	s.mu.Unlock()
	writeJSONResp(w, http.StatusOK, map[string]bool{"success": true})
}

func (s *StudioService) httpSaveKyronixKey(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.proxyJSON(w, r, http.MethodPost, "/api/settings/kyronix-key", body)
}

func (s *StudioService) getGitHubToken() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.githubToken
}

func (s *StudioService) httpGitHubToken(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		s.mu.RLock()
		has := strings.TrimSpace(s.githubToken) != ""
		s.mu.RUnlock()
		writeJSONResp(w, http.StatusOK, map[string]bool{"hasGithubToken": has})
		return
	}
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	s.mu.Lock()
	s.githubToken = strings.TrimSpace(req.Token)
	s.saveStateLocked()
	has := s.githubToken != ""
	s.mu.Unlock()
	writeJSONResp(w, http.StatusOK, map[string]bool{"ok": true, "hasGithubToken": has})
}

func (s *StudioService) httpWorkspaces(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "path is required"})
			return
		}
		s.setWorkspace(req.Path)
	}

	s.mu.RLock()
	token := s.sessionToken
	activeWS := s.workspaceDir
	workspaces := s.workspaces
	convs := s.conversations
	s.mu.RUnlock()

	if token != "" {
		if status, raw, err := s.callBackend(r.Context(), http.MethodGet, "/api/chats", nil); err == nil && status == http.StatusOK {
			var res struct {
				Chats []struct {
					ID            string    `json:"id"`
					Title         string    `json:"title"`
					Workspace     string    `json:"workspace"`
					Agent         string    `json:"agent"`
					CustomAgentID string    `json:"customAgentId"`
					UpdatedAt     time.Time `json:"updatedAt"`
				} `json:"chats"`
			}
			if json.Unmarshal(raw, &res) == nil {
				dbConvs := make([]ConversationMeta, 0, len(res.Chats))
				for _, c := range res.Chats {
					dbConvs = append(dbConvs, ConversationMeta{
						ID:          c.ID,
						Title:       c.Title,
						Workspace:   c.Workspace,
						UpdatedAt:   c.UpdatedAt.Local().Format("Jan 2 15:04"),
						Agent:       c.Agent,
						CustomAgent: c.CustomAgentID,
					})
				}
				convs = dbConvs
				s.mu.Lock()
				s.conversations = dbConvs
				s.saveStateLocked()
				s.mu.Unlock()
			}
		}
	}

	writeJSONResp(w, http.StatusOK, map[string]any{
		"activeWorkspace": activeWS,
		"workspaces":      workspaces,
		"conversations":   convs,
	})
}

func (s *StudioService) httpPickWorkspace(w http.ResponseWriter, r *http.Request) {
	if s.app == nil || s.app.Dialog == nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "dialog unavailable"})
		return
	}
	selected, err := s.app.Dialog.OpenFile().
		SetTitle("Select Workspace Folder").
		CanChooseDirectories(true).
		CanChooseFiles(false).
		PromptForSingleSelection()
	if err != nil || selected == "" {
		writeJSONResp(w, http.StatusOK, map[string]any{"cancelled": true})
		return
	}
	s.setWorkspace(selected)
	writeJSONResp(w, http.StatusOK, map[string]any{
		"activeWorkspace": selected,
		"workspaces":      s.workspaces,
	})
}

func (s *StudioService) setWorkspace(dir string) {
	s.mu.Lock()
	s.workspaceDir = dir
	s.termCwd = dir
	exists := false
	for _, w := range s.workspaces {
		if strings.EqualFold(w, dir) {
			exists = true
			break
		}
	}
	if !exists {
		s.workspaces = append([]string{dir}, s.workspaces...)
	}
	s.saveStateLocked()
	s.mu.Unlock()
	s.ensureExecutorWS()
}

func (s *StudioService) httpInitChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Agent         string `json:"agent"`
		CustomAgentID string `json:"customAgentId"`
		Title         string `json:"title"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.mu.RLock()
	wsDir := s.workspaceDir
	s.mu.RUnlock()

	payload, _ := json.Marshal(map[string]string{
		"agent":         req.Agent,
		"customAgentId": req.CustomAgentID,
		"workspace":     wsDir,
	})

	status, raw, err := s.callBackend(r.Context(), http.MethodPost, "/api/chat/init", payload)
	if err != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if status >= 200 && status < 300 {
		var res struct {
			SessionID string `json:"sessionId"`
			Agent     string `json:"agent"`
		}
		if json.Unmarshal(raw, &res) == nil && res.SessionID != "" {
			title := req.Title
			if title == "" {
				title = "New Conversation"
			}
			s.mu.Lock()
			s.conversations = append([]ConversationMeta{{
				ID:          res.SessionID,
				Title:       title,
				Workspace:   s.workspaceDir,
				UpdatedAt:   "now",
				Agent:       res.Agent,
				CustomAgent: req.CustomAgentID,
			}}, s.conversations...)
			s.saveStateLocked()
			s.mu.Unlock()
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func (s *StudioService) httpLoadChat(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.proxyJSON(w, r, http.MethodPost, "/api/chat/load", body)
}

func (s *StudioService) httpChatHistory(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("sessionId")
	if sessionID == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "sessionId is required"})
		return
	}
	s.proxyJSON(w, r, http.MethodGet, "/api/chat/"+url.PathEscape(sessionID)+"/history", nil)
}

func (s *StudioService) httpRenameChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"sessionId"`
		Title     string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SessionID == "" || strings.TrimSpace(req.Title) == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "sessionId and title are required"})
		return
	}
	s.mu.Lock()
	for i := range s.conversations {
		if s.conversations[i].ID == req.SessionID {
			s.conversations[i].Title = strings.TrimSpace(req.Title)
			s.saveStateLocked()
			break
		}
	}
	s.mu.Unlock()
	payload, _ := json.Marshal(map[string]string{"title": strings.TrimSpace(req.Title)})
	s.proxyJSON(w, r, http.MethodPatch, "/api/chats/"+url.PathEscape(req.SessionID), payload)
}

func (s *StudioService) httpDeleteChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SessionID == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "sessionId is required"})
		return
	}
	s.mu.Lock()
	filtered := make([]ConversationMeta, 0, len(s.conversations))
	for _, c := range s.conversations {
		if c.ID != req.SessionID {
			filtered = append(filtered, c)
		}
	}
	s.conversations = filtered
	s.saveStateLocked()
	s.mu.Unlock()
	s.proxyJSON(w, r, http.MethodDelete, "/api/chats/"+url.PathEscape(req.SessionID), nil)
}

func (s *StudioService) httpCloseChat(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(body, &req)
	if req.SessionID != "" {
		s.mu.RLock()
		exec := s.exec
		s.mu.RUnlock()
		if exec != nil {
			exec.Close(req.SessionID)
		}
	}
	s.proxyJSON(w, r, http.MethodPost, "/api/chat/close", body)
}

func (s *StudioService) httpSendMessage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID     string   `json:"sessionId"`
		Input         string   `json:"input"`
		Mentions      []string `json:"mentions,omitempty"`
		Agent         string   `json:"agent"`
		CustomAgentID string   `json:"customAgentId"`
		Provider      string   `json:"provider"`
		Model         string   `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Input == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "input is required"})
		return
	}
	if req.Provider == "" {
		req.Provider = "groq"
	}

	// Update conversation title if first turn (using raw user input before adding file context)
	s.mu.Lock()
	wsDir := s.workspaceDir
	for i := range s.conversations {
		if s.conversations[i].ID == req.SessionID && s.conversations[i].Title == "New Conversation" {
			title := req.Input
			if len(title) > 42 {
				title = title[:42] + "..."
			}
			s.conversations[i].Title = title
			s.conversations[i].UpdatedAt = "just now"
			s.saveStateLocked()
			break
		}
	}
	exec := s.exec
	s.mu.Unlock()

	promptInput := buildPromptWithMentions(wsDir, req.Input, req.Mentions)

	flusher, canFlush := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	if canFlush {
		_, _ = fmt.Fprint(w, ": connected\n\n")
		flusher.Flush()
	}

	s.mu.RLock()
	wsActive := s.wsConnected
	s.mu.RUnlock()

	if !wsActive {
		s.ensureExecutorWS()
		s.mu.RLock()
		wsActive = s.wsConnected
		s.mu.RUnlock()
	}
	log.Printf("[desktop] httpSendMessage session=%s wsActive=%t", req.SessionID, wsActive)

	if wsActive {
		// Re-ensure WS connection is active and listen for local OnKMLResults from executor-go
		toolCh := make(chan map[string]any, 64)
		s.mu.Lock()
		s.toolEventCh = toolCh
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			s.toolEventCh = nil
			s.mu.Unlock()
		}()

		turnPayload, _ := json.Marshal(map[string]string{
			"sessionId":     req.SessionID,
			"input":         promptInput,
			"agent":         req.Agent,
			"customAgentId": req.CustomAgentID,
			"provider":      req.Provider,
			"model":         req.Model,
		})

		var writeMu sync.Mutex
		writeSSE := func(data []byte) {
			writeMu.Lock()
			defer writeMu.Unlock()
			_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			if canFlush {
				flusher.Flush()
			}
		}

		doneCh := make(chan error, 1)
		go func() {
			_, err := s.streamTurn(r.Context(), turnPayload, func(token string) {
				ev, _ := json.Marshal(map[string]string{"type": "token", "token": token})
				writeSSE(ev)
			})
			doneCh <- err
		}()

	wsLoop:
		for {
			select {
			case toolMsg := <-toolCh:
				toolEv, _ := json.Marshal(toolMsg)
				writeSSE(toolEv)
			case err := <-doneCh:
				// Drain any remaining tool events
				for len(toolCh) > 0 {
					toolMsg := <-toolCh
					toolEv, _ := json.Marshal(toolMsg)
					writeSSE(toolEv)
				}
				if err != nil {
					log.Printf("[desktop] streamTurn error: %v", err)
					ev, _ := json.Marshal(map[string]string{"type": "error", "error": err.Error()})
					writeSSE(ev)
					return
				}
				break wsLoop
			}
		}

		doneEv, _ := json.Marshal(map[string]string{"type": "done"})
		writeSSE(doneEv)
		return
	}

	currentInput := promptInput
	const maxTurns = 5

	for turn := 0; turn < maxTurns; turn++ {
		turnPayload, _ := json.Marshal(map[string]string{
			"sessionId":     req.SessionID,
			"input":         currentInput,
			"agent":         req.Agent,
			"customAgentId": req.CustomAgentID,
			"provider":      req.Provider,
			"model":         req.Model,
		})

		fullReply, err := s.streamTurn(r.Context(), turnPayload, func(token string) {
			ev, _ := json.Marshal(map[string]string{"type": "token", "token": token})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", ev)
			if canFlush {
				flusher.Flush()
			}
		})
		if err != nil {
			ev, _ := json.Marshal(map[string]string{"type": "error", "error": err.Error()})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", ev)
			if canFlush {
				flusher.Flush()
			}
			return
		}

		// Snapshot target files before executing KML so we can report accurate +added/-removed diff stats
		calls, _ := executor.ParseKML(fullReply)
		beforeSnapshots := snapshotFilesForCalls(s.workspaceDir, calls)

		// Execute any KML <tool> blocks locally using github.com/kyronixai/executor-go
		results, kmlErr := exec.ExecuteKML(r.Context(), fullReply)
		if kmlErr != nil || len(results) == 0 {
			break
		}

		filesEdited := buildFileEditStats(s.workspaceDir, results, beforeSnapshots)
		toolEv, _ := json.Marshal(map[string]any{
			"type":        "tools",
			"results":     results,
			"filesEdited": filesEdited,
		})
		_, _ = fmt.Fprintf(w, "data: %s\n\n", toolEv)
		if canFlush {
			flusher.Flush()
		}

		// Feed local tool results back into Kyronix for the next agent turn
		var sb strings.Builder
		sb.WriteString("Local tool execution results:\n")
		for _, res := range results {
			sb.WriteString(fmt.Sprintf("<tool_result name=%q success=%t>\n%s\n%s</tool_result>\n", res.Tool, res.Success, res.Output, res.Error))
		}
		currentInput = sb.String()
	}

	doneEv, _ := json.Marshal(map[string]string{"type": "done"})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", doneEv)
	if canFlush {
		flusher.Flush()
	}
}

func buildPromptWithMentions(workspaceDir, input string, mentions []string) string {
	if len(mentions) == 0 || workspaceDir == "" {
		return input
	}
	cleanRoot := filepath.Clean(workspaceDir)
	var sb strings.Builder
	added := 0
	for _, m := range mentions {
		target := filepath.Clean(filepath.Join(cleanRoot, filepath.FromSlash(m)))
		rel, err := filepath.Rel(cleanRoot, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		raw, err := os.ReadFile(target)
		if err != nil {
			continue
		}
		content := string(raw)
		if len(content) > 24*1024 {
			content = content[:24*1024] + "\n...[truncated]"
		}
		if added == 0 {
			sb.WriteString("<referenced_files>\n")
		}
		sb.WriteString(fmt.Sprintf("<file path=%q>\n%s\n</file>\n", filepath.ToSlash(rel), content))
		added++
	}
	if added == 0 {
		return input
	}
	sb.WriteString("</referenced_files>\n\n")
	sb.WriteString(input)
	return sb.String()
}

func (s *StudioService) streamTurn(ctx context.Context, payload []byte, onToken func(string)) (string, error) {
	s.mu.RLock()
	token := s.sessionToken
	s.mu.RUnlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.backendURL+"/api/chat/stream", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")

	client := s.streamClient
	if client == nil {
		client = s.httpClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("backend error (%d): %s", resp.StatusCode, string(raw))
	}

	var full strings.Builder
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var evt struct {
			Type   string `json:"type"`
			Token  string `json:"token"`
			Error  string `json:"error"`
			Result *struct {
				Response string `json:"response"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(data), &evt) != nil {
			continue
		}
		if evt.Error != "" || evt.Type == "error" {
			errMsg := evt.Error
			if errMsg == "" {
				errMsg = "unknown stream error"
			}
			return full.String(), fmt.Errorf("%s", errMsg)
		}
		if evt.Token != "" {
			full.WriteString(evt.Token)
			onToken(evt.Token)
		}
		if evt.Type == "done" && evt.Result != nil && evt.Result.Response != "" && full.Len() == 0 {
			full.WriteString(evt.Result.Response)
		}
	}
	return full.String(), scanner.Err()
}

func (s *StudioService) httpRunTerminal(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Command string `json:"command"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Command) == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "command is required"})
		return
	}

	s.mu.RLock()
	dir := s.termCwd
	if dir == "" {
		dir = s.workspaceDir
	}
	s.mu.RUnlock()

	const pwdMarker = "__KYRONIX_PWD__:"
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		script := req.Command + "\n$kyrEc = $LASTEXITCODE\nWrite-Output (\"" + pwdMarker + "\" + (Get-Location).Path)\nif ($kyrEc) { exit $kyrEc }"
		cmd = exec.CommandContext(r.Context(), "powershell.exe", "-NoProfile", "-Command", script)
	} else {
		script := req.Command + "\n__ec=$?; printf '\\n" + pwdMarker + "%s\\n' \"$PWD\"; exit $__ec"
		cmd = exec.CommandContext(r.Context(), "sh", "-c", script)
	}
	cmd.Dir = dir

	out, err := cmd.CombinedOutput()
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
		}
	}

	rawOut := string(out)
	newDir := dir
	if idx := strings.LastIndex(rawOut, pwdMarker); idx >= 0 {
		after := rawOut[idx+len(pwdMarker):]
		lineEnd := strings.IndexAny(after, "\r\n")
		if lineEnd >= 0 {
			newDir = strings.TrimSpace(after[:lineEnd])
			rawOut = strings.TrimRight(rawOut[:idx], "\r\n") + after[lineEnd:]
		} else {
			newDir = strings.TrimSpace(after)
			rawOut = strings.TrimRight(rawOut[:idx], "\r\n")
		}
		if newDir != "" {
			if info, statErr := os.Stat(newDir); statErr == nil && info.IsDir() {
				s.mu.Lock()
				s.termCwd = newDir
				s.mu.Unlock()
			} else {
				newDir = dir
			}
		}
	}

	writeJSONResp(w, http.StatusOK, map[string]any{
		"output":   strings.TrimRight(rawOut, "\r\n"),
		"exitCode": exitCode,
		"cwd":      newDir,
	})
}

type fileTreeNode struct {
	Name  string         `json:"name"`
	Path  string         `json:"path"`
	IsDir bool           `json:"isDir"`
	Size  int64          `json:"size,omitempty"`
	Nodes []fileTreeNode `json:"nodes,omitempty"`
}

func (s *StudioService) httpFilesTree(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	root := s.workspaceDir
	s.mu.RUnlock()

	if root == "" {
		writeJSONResp(w, http.StatusOK, map[string]any{"root": "", "nodes": []fileTreeNode{}})
		return
	}

	count := 0
	var walk func(dir string, depth int) []fileTreeNode
	walk = func(dir string, depth int) []fileTreeNode {
		if depth > 4 || count >= 500 {
			return nil
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil
		}
		var out []fileTreeNode
		for _, e := range entries {
			if count >= 500 {
				break
			}
			name := e.Name()
			if e.IsDir() && (name == ".git" || name == "node_modules" || name == ".next" || name == "dist" || name == "target") {
				continue
			}
			full := filepath.Join(dir, name)
			rel, relErr := filepath.Rel(root, full)
			if relErr != nil {
				continue
			}
			rel = filepath.ToSlash(rel)
			count++
			node := fileTreeNode{
				Name:  name,
				Path:  rel,
				IsDir: e.IsDir(),
			}
			if e.IsDir() {
				node.Nodes = walk(full, depth+1)
			} else if info, infoErr := e.Info(); infoErr == nil {
				node.Size = info.Size()
			}
			out = append(out, node)
		}
		return out
	}

	writeJSONResp(w, http.StatusOK, map[string]any{
		"root":  filepath.ToSlash(root),
		"nodes": walk(root, 0),
	})
}

func (s *StudioService) httpFilesRead(w http.ResponseWriter, r *http.Request) {
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if relPath == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "path is required"})
		return
	}

	s.mu.RLock()
	root := s.workspaceDir
	s.mu.RUnlock()

	cleanRoot := filepath.Clean(root)
	target := filepath.Clean(filepath.Join(cleanRoot, filepath.FromSlash(relPath)))
	relCheck, err := filepath.Rel(cleanRoot, target)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		writeJSONResp(w, http.StatusForbidden, map[string]string{"error": "access denied outside workspace"})
		return
	}

	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "file not found"})
		return
	}
	if info.Size() > 512*1024 {
		writeJSONResp(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file too large to preview (>512KB)"})
		return
	}

	raw, err := os.ReadFile(target)
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"path":    filepath.ToSlash(relCheck),
		"size":    info.Size(),
		"content": string(raw),
	})
}

func (s *StudioService) httpFilesRaw(w http.ResponseWriter, r *http.Request) {
	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if rawPath == "" {
		http.Error(w, "path is required", http.StatusBadRequest)
		return
	}

	s.mu.RLock()
	root := s.workspaceDir
	s.mu.RUnlock()

	cleanRoot := filepath.Clean(root)
	var target string
	if filepath.IsAbs(filepath.FromSlash(rawPath)) {
		target = filepath.Clean(filepath.FromSlash(rawPath))
	} else {
		target = filepath.Clean(filepath.Join(cleanRoot, filepath.FromSlash(rawPath)))
	}
	relCheck, err := filepath.Rel(cleanRoot, target)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		http.Error(w, "access denied outside workspace", http.StatusForbidden)
		return
	}

	http.ServeFile(w, r, target)
}

func (s *StudioService) proxyJSON(w http.ResponseWriter, r *http.Request, method, path string, body []byte) {
	status, raw, err := s.callBackend(r.Context(), method, path, body)
	if err != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func (s *StudioService) callBackend(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	s.mu.RLock()
	token := s.sessionToken
	s.mu.RUnlock()

	req, err := http.NewRequestWithContext(ctx, method, s.backendURL+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, err
}

func openBrowser(rawURL string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL).Start()
	case "darwin":
		return exec.Command("open", rawURL).Start()
	default:
		return exec.Command("xdg-open", rawURL).Start()
	}
}

func (s *StudioService) makeCommandOutputHandler() executor.CommandOutputHandler {
	return func(command, chunk string, done bool) {
		s.mu.RLock()
		ch := s.toolEventCh
		s.mu.RUnlock()
		if ch == nil {
			return
		}
		select {
		case ch <- map[string]any{
			"type":    "cmd_output",
			"command": command,
			"chunk":   chunk,
			"done":    done,
		}:
		default:
		}
	}
}

func (s *StudioService) makePermissionHandler() executor.PermissionHandler {
	return func(ctx context.Context, req executor.PermissionRequest) (executor.PermissionDecision, error) {
		log.Printf("[desktop] makePermissionHandler tool=%s reqID=%s", req.Tool, req.RequestID)
		s.mu.RLock()
		ch := s.toolEventCh
		s.mu.RUnlock()
		if ch == nil {
			log.Printf("[desktop] makePermissionHandler toolEventCh is nil, denying")
			return executor.PermissionDeny, nil
		}
		select {
		case ch <- map[string]any{
			"type":    "permission",
			"request": req,
		}:
			log.Printf("[desktop] makePermissionHandler queued permission event reqID=%s", req.RequestID)
		case <-ctx.Done():
			log.Printf("[desktop] makePermissionHandler ctx done: %v", ctx.Err())
			return executor.PermissionDeny, ctx.Err()
		}
		// Return empty so executor-go waits for SubmitPermissionDecision via /local-api/permission/respond
		return "", nil
	}
}

func (s *StudioService) httpPermissionRespond(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RequestID string `json:"requestId"`
		Decision  string `json:"decision"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.RequestID == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "requestId and decision are required"})
		return
	}

	s.mu.RLock()
	exec := s.exec
	s.mu.RUnlock()

	if exec == nil {
		writeJSONResp(w, http.StatusPreconditionFailed, map[string]string{"error": "executor not initialized"})
		return
	}

	ok := exec.SubmitPermissionDecision(req.RequestID, executor.PermissionDecision(req.Decision))
	log.Printf("[desktop] httpPermissionRespond requestId=%s decision=%s submitted=%t", req.RequestID, req.Decision, ok)
	if ok && req.Decision == string(executor.PermissionAllowAlways) {
		go func() {
			time.Sleep(50 * time.Millisecond)
			rules := exec.ExportAlwaysAllowRules()
			s.mu.Lock()
			s.alwaysAllowRules = rules
			s.saveStateLocked()
			s.mu.Unlock()
		}()
	}
	writeJSONResp(w, http.StatusOK, map[string]bool{"submitted": ok})
}

func writeJSONResp(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type FileEditStat = executor.FileEditStat

func isFileEditTool(name string) bool {
	switch name {
	case "write_file", "modify_line_between", "write_in_between", "delete_line", "delete_file":
		return true
	default:
		return false
	}
}

func resolveToolPath(workspaceDir, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(workspaceDir, p))
}

func snapshotFilesForCalls(workspaceDir string, calls []executor.KMLToolCall) map[string][]string {
	snaps := make(map[string][]string)
	for _, c := range calls {
		if !isFileEditTool(c.Tool) {
			continue
		}
		rawPath := c.Args["path"]
		if rawPath == "" {
			continue
		}
		abs := resolveToolPath(workspaceDir, rawPath)
		if _, seen := snaps[abs]; seen {
			continue
		}
		if data, err := os.ReadFile(abs); err == nil {
			snaps[abs] = splitNonEmptyLines(string(data))
		} else {
			snaps[abs] = nil
		}
	}
	return snaps
}

func buildFileEditStats(workspaceDir string, results []executor.ExecutionResult, before map[string][]string) []FileEditStat {
	seen := make(map[string]bool)
	var stats []FileEditStat

	for _, res := range results {
		if !res.Success || !isFileEditTool(res.Tool) {
			continue
		}
		rawPath := res.Args["path"]
		if rawPath == "" {
			continue
		}
		abs := resolveToolPath(workspaceDir, rawPath)
		if seen[abs] {
			continue
		}
		seen[abs] = true

		oldLines := before[abs]
		var newLines []string
		if data, err := os.ReadFile(abs); err == nil {
			newLines = splitNonEmptyLines(string(data))
		}

		added, removed, diff := executor.ComputeLineDiff(oldLines, newLines)
		slashFull := filepath.ToSlash(abs)
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(abs)), ".")
		if ext == "" {
			ext = "file"
		}
		stats = append(stats, FileEditStat{
			FileName: filepath.Base(abs),
			DirPath:  filepath.ToSlash(filepath.Dir(abs)),
			FullPath: slashFull,
			Ext:      ext,
			Added:    added,
			Removed:  removed,
			Diff:     diff,
		})
	}
	return stats
}

func splitNonEmptyLines(content string) []string {
	if content == "" {
		return nil
	}
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
