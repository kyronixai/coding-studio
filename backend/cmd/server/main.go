package main

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/kyronixai/coding-studio-backend/internal/auth"
	"github.com/kyronixai/coding-studio-backend/internal/config"
	"github.com/kyronixai/coding-studio-backend/internal/handlers"
	"github.com/kyronixai/coding-studio-backend/internal/store"
)

func main() {
	cfg := config.Load()

	keyStore, err := store.NewKeyStore(cfg.DataDir, cfg.SessionSecret)
	if err != nil {
		log.Fatalf("failed to initialize key store: %v", err)
	}

	var pgStore *store.PostgresStore
	if cfg.DatabaseURL != "" {
		dbCtx, dbCancel := context.WithTimeout(context.Background(), 15*time.Second)
		pgStore, err = store.NewPostgresStore(dbCtx, cfg.DatabaseURL)
		dbCancel()
		if err != nil {
			log.Fatalf("failed to connect to PostgreSQL: %v", err)
		}
		defer pgStore.Close()
		log.Printf("Connected to Neon PostgreSQL and migrated users + chats tables")
	}

	authMgr := auth.NewManager(
		cfg.GitHubClientID,
		cfg.GitHubClientSecret,
		cfg.GitHubRedirectURL,
		cfg.SessionSecret,
	)
	if pgStore != nil {
		authMgr.OnUserLogin = func(ctx context.Context, u auth.User) {
			if err := pgStore.UpsertUser(ctx, store.DBUser{
				GitHubID:   u.ID,
				Login:      u.Login,
				Name:       u.Name,
				Email:      u.Email,
				AvatarURL:  u.AvatarURL,
				ProfileURL: u.ProfileURL,
			}); err != nil {
				log.Printf("[db] OnUserLogin UpsertUser failed: %v", err)
			}
		}
	}
	h := handlers.New(cfg, keyStore, pgStore)

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"http://localhost:*", "http://127.0.0.1:*", "wails://*"},
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	// Health check
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"coding-studio-backend"}`))
	})

	// GitHub OAuth Routes
	r.Route("/auth", func(r chi.Router) {
		r.Get("/github/login", authMgr.HandleGitHubLogin)
		r.Get("/github/callback", authMgr.HandleGitHubCallback)
		r.Post("/logout", authMgr.HandleLogout)
		r.With(authMgr.RequireAuth).Get("/me", h.HandleMe)
	})

	// Protected API Routes (Requires GitHub OAuth Session)
	r.Route("/api", func(r chi.Router) {
		r.Use(authMgr.RequireAuth)

		// User Kyronix API Key Management
		r.Post("/settings/kyronix-key", h.HandleSaveKyronixKey)
		r.Delete("/settings/kyronix-key", h.HandleDeleteKyronixKey)

		// Agents Discovery
		r.Get("/agents", h.HandleListAgents)

		// WebSocket Tunnel for Executor SDK
		r.Get("/ws", h.HandleWebSocket)

		// Kyronix Chat Lifecycle & Streaming (Groq + GPT-OSS)
		r.Get("/chats", h.HandleListChats)
		r.Patch("/chats/{sessionId}", h.HandleRenameChat)
		r.Delete("/chats/{sessionId}", h.HandleDeleteChat)
		r.Post("/chat/init", h.HandleInitChat)
		r.Post("/chat/load", h.HandleLoadChat)
		r.Post("/chat/stream", h.HandleStreamChat)
		r.Post("/chat/run", h.HandleRunChat)
		r.Get("/chat/{sessionId}/history", h.HandleGetHistory)
		r.Post("/chat/close", h.HandleCloseChat)
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}

	log.Printf("Coding Studio Chi Backend listening on :%s (Kyronix: %s, Provider: %s, Model: %s)",
		cfg.Port, cfg.KyronixBaseURL, cfg.DefaultProvider, cfg.DefaultModel)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("server error: %v", err)
	}
}
