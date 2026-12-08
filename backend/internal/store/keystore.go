package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var ErrKeyNotFound = errors.New("kyronix API key not configured for user")

type UserSettings struct {
	UserID        int64     `json:"userId"`
	EncryptedKey  string    `json:"encryptedKey"`
	KeyMask       string    `json:"keyMask"`
	CustomAgentID string    `json:"customAgentId,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// KeyStore persists per-user encrypted Kyronix API keys on disk using AES-256-GCM.
type KeyStore struct {
	mu       sync.RWMutex
	filePath string
	aesKey   []byte
	items    map[int64]UserSettings
}

func NewKeyStore(dataDir, secret string) (*KeyStore, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}

	hash := sha256.Sum256([]byte(secret))
	ks := &KeyStore{
		filePath: filepath.Join(dataDir, "keystore.json"),
		aesKey:   hash[:],
		items:    make(map[int64]UserSettings),
	}

	if raw, err := os.ReadFile(ks.filePath); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &ks.items)
	}

	return ks, nil
}

func (ks *KeyStore) Save(userID int64, apiKey, customAgentID string) (UserSettings, error) {
	encrypted, err := ks.encrypt(apiKey)
	if err != nil {
		return UserSettings{}, err
	}

	mask := maskAPIKey(apiKey)
	entry := UserSettings{
		UserID:        userID,
		EncryptedKey:  encrypted,
		KeyMask:       mask,
		CustomAgentID: customAgentID,
		UpdatedAt:     time.Now().UTC(),
	}

	ks.mu.Lock()
	ks.items[userID] = entry
	err = ks.persistLocked()
	ks.mu.Unlock()

	return entry, err
}

func (ks *KeyStore) Get(userID int64) (apiKey string, settings UserSettings, err error) {
	ks.mu.RLock()
	entry, ok := ks.items[userID]
	ks.mu.RUnlock()

	if !ok || entry.EncryptedKey == "" {
		return "", UserSettings{}, ErrKeyNotFound
	}

	plain, err := ks.decrypt(entry.EncryptedKey)
	if err != nil {
		return "", UserSettings{}, err
	}
	return plain, entry, nil
}

func (ks *KeyStore) Delete(userID int64) error {
	ks.mu.Lock()
	delete(ks.items, userID)
	err := ks.persistLocked()
	ks.mu.Unlock()
	return err
}

func (ks *KeyStore) persistLocked() error {
	data, err := json.MarshalIndent(ks.items, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(ks.filePath, data, 0o600)
}

func (ks *KeyStore) encrypt(plaintext string) (string, error) {
	block, err := aes.NewCipher(ks.aesKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

func (ks *KeyStore) decrypt(encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(ks.aesKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("corrupted ciphertext")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func maskAPIKey(key string) string {
	if len(key) <= 10 {
		return "kyr_***"
	}
	return key[:8] + "..." + key[len(key)-4:]
}
