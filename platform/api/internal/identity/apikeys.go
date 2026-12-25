package identity

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

// APIKeyPrefix starts every API key. It is what tells a key from the other
// credentials a bearer header can carry, and what lets a secret scanner
// recognise one that was committed by accident.
const APIKeyPrefix = "odv_key_"

// APIKey is the key a request was made with. It is nil on a User that signed in.
type APIKey struct {
	ID       uuid.UUID
	Name     string
	CanWrite bool
}

// NewAPIKey is what a new key is created from.
type NewAPIKey struct {
	Name      string
	CanWrite  bool
	CreatedBy int64
	ExpiresAt *time.Time
}

// CreateAPIKey stores a key and returns its value, which cannot be read again.
func (s *AuthService) CreateAPIKey(ctx context.Context, key NewAPIKey) (id uuid.UUID, token string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return uuid.Nil, "", fmt.Errorf("failed to generate an API key: %w", err)
	}
	token = APIKeyPrefix + base64.RawURLEncoding.EncodeToString(raw)

	err = s.db.QueryRow(ctx, `
		INSERT INTO api_keys (name, token_hash, prefix, can_write, created_by, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id`,
		key.Name, hashSessionToken(token), token[:len(APIKeyPrefix)+4], key.CanWrite, key.CreatedBy, key.ExpiresAt).Scan(&id)
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("failed to store the API key: %w", err)
	}
	return id, token, nil
}

// GetAPIKeyUser returns the person a live key acts for, marked with the key.
func (s *AuthService) GetAPIKeyUser(ctx context.Context, token, ip string) (*User, error) {
	var key APIKey
	var createdBy int64
	err := s.db.QueryRow(ctx, `
		SELECT id, name, can_write, created_by FROM api_keys
		WHERE token_hash = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`,
		hashSessionToken(token)).Scan(&key.ID, &key.Name, &key.CanWrite, &createdBy)
	if err != nil {
		return nil, err
	}

	user, err := s.GetUserByID(ctx, createdBy)
	if err != nil {
		return nil, err
	}
	user.APIKey = &key

	// Once a minute is enough to tell a key in use from a forgotten one, and
	// keeps a busy script from writing on every read.
	if _, err := s.db.Exec(ctx, `
		UPDATE api_keys SET last_used_at = now(), last_used_ip = $2
		WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute'
		                   OR last_used_ip IS DISTINCT FROM $2)`, key.ID, ip); err != nil {
		log.Error().Err(err).Msg("failed to stamp the last use of an API key")
	}
	return user, nil
}
