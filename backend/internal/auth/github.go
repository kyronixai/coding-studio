package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type contextKey string

const UserContextKey contextKey = "github_user"

type User struct {
	ID         int64  `json:"id"`
	Login      string `json:"login"`
	Name       string `json:"name"`
	Email      string `json:"email"`
	AvatarURL  string `json:"avatarUrl"`
	ProfileURL string `json:"profileUrl"`
}

type tokenPayload struct {
	User User  `json:"user"`
	Exp  int64 `json:"exp"`
}

type oauthStateEntry struct {
	DesktopCallback string
	ExpiresAt       time.Time
}

type Manager struct {
	clientID     string
	clientSecret string
	redirectURL  string
	secret       []byte
	OnUserLogin  func(ctx context.Context, user User)

	mu     sync.Mutex
	states map[string]oauthStateEntry
}

func NewManager(clientID, clientSecret, redirectURL, sessionSecret string) *Manager {
	return &Manager{
		clientID:     clientID,
		clientSecret: clientSecret,
		redirectURL:  redirectURL,
		secret:       []byte(sessionSecret),
		states:       make(map[string]oauthStateEntry),
	}
}

func (m *Manager) HandleGitHubLogin(w http.ResponseWriter, r *http.Request) {
	if m.clientID == "" || m.clientSecret == "" {
		writeJSONError(w, http.StatusInternalServerError, "GITHUB_CLIENT_ID and GITHUB_CLIENT_SECRET must be configured")
		return
	}

	state := randomHex(16)
	desktopCallback := r.URL.Query().Get("callback")

	m.mu.Lock()
	m.states[state] = oauthStateEntry{
		DesktopCallback: desktopCallback,
		ExpiresAt:       time.Now().Add(10 * time.Minute),
	}
	m.mu.Unlock()

	authURL := fmt.Sprintf(
		"https://github.com/login/oauth/authorize?client_id=%s&redirect_uri=%s&scope=%s&state=%s",
		url.QueryEscape(m.clientID),
		url.QueryEscape(m.redirectURL),
		url.QueryEscape("read:user user:email"),
		url.QueryEscape(state),
	)
	http.Redirect(w, r, authURL, http.StatusTemporaryRedirect)
}

func (m *Manager) HandleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	if code == "" || state == "" {
		writeJSONError(w, http.StatusBadRequest, "missing code or state parameter")
		return
	}

	m.mu.Lock()
	entry, ok := m.states[state]
	if ok {
		delete(m.states, state)
	}
	m.mu.Unlock()

	if !ok || time.Now().After(entry.ExpiresAt) {
		writeJSONError(w, http.StatusBadRequest, "invalid or expired OAuth state")
		return
	}

	ghToken, err := m.exchangeCode(r.Context(), code)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "failed to exchange GitHub OAuth code: "+err.Error())
		return
	}

	user, err := m.fetchGitHubUser(r.Context(), ghToken)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "failed to fetch GitHub profile: "+err.Error())
		return
	}

	if m.OnUserLogin != nil {
		m.OnUserLogin(r.Context(), user)
	}

	sessionToken, err := m.SignToken(user, 7*24*time.Hour)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to sign session token")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "coding_studio_session",
		Value:    sessionToken,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((7 * 24 * time.Hour).Seconds()),
	})

	if entry.DesktopCallback != "" {
		sep := "?"
		if strings.Contains(entry.DesktopCallback, "?") {
			sep = "&"
		}
		target := entry.DesktopCallback + sep + "token=" + url.QueryEscape(sessionToken)
		http.Redirect(w, r, target, http.StatusTemporaryRedirect)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<!doctype html><html><body style="font-family:sans-serif;padding:40px;"><h2>Signed in as @%s</h2><p>You can close this window and return to Coding Studio.</p></body></html>`, user.Login)
}

func (m *Manager) HandleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     "coding_studio_session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"success":true}`))
}

func (m *Manager) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := extractToken(r)
		if token == "" {
			writeJSONError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		user, err := m.VerifyToken(token)
		if err != nil {
			writeJSONError(w, http.StatusUnauthorized, "invalid or expired session token")
			return
		}
		ctx := context.WithValue(r.Context(), UserContextKey, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func UserFromContext(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(UserContextKey).(User)
	return u, ok
}

func (m *Manager) SignToken(user User, ttl time.Duration) (string, error) {
	payload := tokenPayload{
		User: user,
		Exp:  time.Now().Add(ttl).Unix(),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	sig := m.computeHMAC(encoded)
	return encoded + "." + sig, nil
}

func (m *Manager) VerifyToken(token string) (User, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return User{}, errors.New("malformed token")
	}
	expected := m.computeHMAC(parts[0])
	if !hmac.Equal([]byte(parts[1]), []byte(expected)) {
		return User{}, errors.New("invalid signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return User{}, err
	}
	var payload tokenPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return User{}, err
	}
	if time.Now().Unix() > payload.Exp {
		return User{}, errors.New("token expired")
	}
	return payload.User, nil
}

func (m *Manager) computeHMAC(data string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(data))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (m *Manager) exchangeCode(ctx context.Context, code string) (string, error) {
	form := url.Values{}
	form.Set("client_id", m.clientID)
	form.Set("client_secret", m.clientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", m.redirectURL)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://github.com/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var res struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		ErrorDesc   string `json:"error_description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return "", err
	}
	if res.Error != "" || res.AccessToken == "" {
		return "", fmt.Errorf("github oauth error: %s %s", res.Error, res.ErrorDesc)
	}
	return res.AccessToken, nil
}

func (m *Manager) fetchGitHubUser(ctx context.Context, accessToken string) (User, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user", nil)
	if err != nil {
		return User{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return User{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return User{}, fmt.Errorf("github user API %d: %s", resp.StatusCode, string(body))
	}

	var gh struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		Email     string `json:"email"`
		AvatarURL string `json:"avatar_url"`
		HTMLURL   string `json:"html_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&gh); err != nil {
		return User{}, err
	}
	name := gh.Name
	if name == "" {
		name = gh.Login
	}
	profileURL := gh.HTMLURL
	if profileURL == "" && gh.Login != "" {
		profileURL = "https://github.com/" + gh.Login
	}
	return User{
		ID:         gh.ID,
		Login:      gh.Login,
		Name:       name,
		Email:      gh.Email,
		AvatarURL:  gh.AvatarURL,
		ProfileURL: profileURL,
	}, nil
}

func extractToken(r *http.Request) string {
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
	}
	if c, err := r.Cookie("coding_studio_session"); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
