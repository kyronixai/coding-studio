package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type DBUser struct {
	GitHubID   int64  `json:"githubId"`
	Login      string `json:"login"`
	Name       string `json:"name"`
	Email      string `json:"email"`
	AvatarURL  string `json:"avatarUrl"`
	ProfileURL string `json:"profileUrl"`
}

type DBChat struct {
	SessionID     string    `json:"id"`
	UserID        int64     `json:"userId"`
	Title         string    `json:"title"`
	Workspace     string    `json:"workspace"`
	Agent         string    `json:"agent"`
	CustomAgentID string    `json:"customAgentId,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgresStore(ctx context.Context, databaseURL string) (*PostgresStore, error) {
	if databaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is empty")
	}

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("pgxpool.New: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres ping: %w", err)
	}

	s := &PostgresStore{pool: pool}
	if err := s.Migrate(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres migrate: %w", err)
	}
	return s, nil
}

func (s *PostgresStore) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

func (s *PostgresStore) Migrate(ctx context.Context) error {
	const ddl = `
CREATE TABLE IF NOT EXISTS users (
	github_id   BIGINT PRIMARY KEY,
	login       TEXT NOT NULL,
	name        TEXT NOT NULL DEFAULT '',
	email       TEXT NOT NULL DEFAULT '',
	avatar_url  TEXT NOT NULL DEFAULT '',
	profile_url TEXT NOT NULL DEFAULT '',
	created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS chats (
	session_id      TEXT PRIMARY KEY,
	user_id         BIGINT NOT NULL REFERENCES users(github_id) ON DELETE CASCADE,
	title           TEXT NOT NULL DEFAULT 'New Conversation',
	workspace       TEXT NOT NULL DEFAULT '',
	agent           TEXT NOT NULL DEFAULT 'coding',
	custom_agent_id TEXT NOT NULL DEFAULT '',
	created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_chats_user_updated ON chats (user_id, updated_at DESC);
`
	_, err := s.pool.Exec(ctx, ddl)
	return err
}

func (s *PostgresStore) UpsertUser(ctx context.Context, u DBUser) error {
	if s == nil || s.pool == nil || u.GitHubID == 0 {
		return nil
	}
	profileURL := u.ProfileURL
	if profileURL == "" && u.Login != "" {
		profileURL = "https://github.com/" + u.Login
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO users (github_id, login, name, email, avatar_url, profile_url, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, NOW())
ON CONFLICT (github_id) DO UPDATE SET
	login       = EXCLUDED.login,
	name        = EXCLUDED.name,
	email       = EXCLUDED.email,
	avatar_url  = EXCLUDED.avatar_url,
	profile_url = CASE WHEN EXCLUDED.profile_url <> '' THEN EXCLUDED.profile_url ELSE users.profile_url END,
	updated_at  = NOW()
`, u.GitHubID, u.Login, u.Name, u.Email, u.AvatarURL, profileURL)
	return err
}

func (s *PostgresStore) CreateChat(ctx context.Context, c DBChat) error {
	if s == nil || s.pool == nil || c.SessionID == "" || c.UserID == 0 {
		return nil
	}
	title := c.Title
	if title == "" {
		title = "New Conversation"
	}
	agent := c.Agent
	if agent == "" {
		agent = "coding"
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO chats (session_id, user_id, title, workspace, agent, custom_agent_id, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, NOW())
ON CONFLICT (session_id) DO NOTHING
`, c.SessionID, c.UserID, title, c.Workspace, agent, c.CustomAgentID)
	return err
}

func (s *PostgresStore) UpdateChatOnMessage(ctx context.Context, sessionID string, userID int64, firstPrompt string) error {
	if s == nil || s.pool == nil || sessionID == "" || userID == 0 {
		return nil
	}
	title := firstPrompt
	if len(title) > 42 {
		title = title[:42] + "..."
	}
	_, err := s.pool.Exec(ctx, `
UPDATE chats
SET title = CASE WHEN title = 'New Conversation' AND $3 <> '' THEN $3 ELSE title END,
    updated_at = NOW()
WHERE session_id = $1 AND user_id = $2
`, sessionID, userID, title)
	return err
}

func (s *PostgresStore) ListChatsByUser(ctx context.Context, userID int64) ([]DBChat, error) {
	if s == nil || s.pool == nil || userID == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT session_id, user_id, title, workspace, agent, custom_agent_id, created_at, updated_at
FROM chats
WHERE user_id = $1
ORDER BY updated_at DESC
`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var chats []DBChat
	for rows.Next() {
		var c DBChat
		if err := rows.Scan(&c.SessionID, &c.UserID, &c.Title, &c.Workspace, &c.Agent, &c.CustomAgentID, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		chats = append(chats, c)
	}
	return chats, rows.Err()
}

func (s *PostgresStore) RenameChat(ctx context.Context, sessionID string, userID int64, title string) error {
	if s == nil || s.pool == nil || sessionID == "" || userID == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return fmt.Errorf("title cannot be empty")
	}
	if len(trimmed) > 80 {
		trimmed = trimmed[:80]
	}
	_, err := s.pool.Exec(ctx, `
UPDATE chats
SET title = $3, updated_at = NOW()
WHERE session_id = $1 AND user_id = $2
`, sessionID, userID, trimmed)
	return err
}

func (s *PostgresStore) DeleteChat(ctx context.Context, sessionID string, userID int64) error {
	if s == nil || s.pool == nil || sessionID == "" || userID == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
DELETE FROM chats
WHERE session_id = $1 AND user_id = $2
`, sessionID, userID)
	return err
}
