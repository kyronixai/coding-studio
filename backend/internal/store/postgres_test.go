package store

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestPostgresStoreLive(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pg, err := NewPostgresStore(ctx, dbURL)
	if err != nil {
		t.Fatalf("NewPostgresStore failed: %v", err)
	}
	defer pg.Close()

	err = pg.UpsertUser(ctx, DBUser{
		GitHubID:   999000111,
		Login:      "test_kyronix_user",
		Name:       "Test User",
		ProfileURL: "https://github.com/test_kyronix_user",
	})
	if err != nil {
		t.Fatalf("UpsertUser failed: %v", err)
	}

	sessID := "test_sess_pg_verify"
	if err := pg.CreateChat(ctx, DBChat{
		SessionID: sessID,
		UserID:    999000111,
		Title:     "New Conversation",
		Workspace: "D:/testtttt",
		Agent:     "coding",
	}); err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}

	if err := pg.UpdateChatOnMessage(ctx, sessID, 999000111, "hello neon postgres"); err != nil {
		t.Fatalf("UpdateChatOnMessage failed: %v", err)
	}

	chats, err := pg.ListChatsByUser(ctx, 999000111)
	if err != nil || len(chats) == 0 {
		t.Fatalf("ListChatsByUser failed: chats=%+v err=%v", chats, err)
	}
	if chats[0].Title != "hello neon postgres" {
		t.Fatalf("expected updated title, got %q", chats[0].Title)
	}

	// Clean up test rows
	_, _ = pg.pool.Exec(ctx, "DELETE FROM chats WHERE session_id = $1", sessID)
	_, _ = pg.pool.Exec(ctx, "DELETE FROM users WHERE github_id = $1", 999000111)
}
