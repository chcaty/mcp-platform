package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func (s *Service) Login(ctx context.Context, username, password string) (*Account, string, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	stored, err := s.repository.AccountByUsername(ctx, username)
	if err != nil {
		return nil, "", err
	}
	if stored == nil || !stored.Enabled || bcrypt.CompareHashAndPassword([]byte(stored.PasswordHash), []byte(password)) != nil {
		return nil, "", ErrCredentials
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now().UTC()
	var account Account
	err = s.repository.Transact(ctx, func(store Store) error {
		current, err := store.AccountByUsername(ctx, username)
		if err != nil {
			return err
		}
		// Recheck after the password comparison: an administrator may have
		// disabled the account or changed its password in the meantime.
		if current == nil || !current.Enabled || current.ID != stored.ID || current.PasswordHash != stored.PasswordHash {
			return ErrCredentials
		}
		if err := store.DeleteExpiredSessions(ctx, now); err != nil {
			return err
		}
		if err := store.InsertSession(ctx, storedSession{
			TokenHash: tokenHash(token), AccountID: current.ID,
			ExpiresAt: now.Add(8 * time.Hour), CreatedAt: now,
		}); err != nil {
			return err
		}
		account = current.Account
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return &account, token, nil
}

func (s *Service) Authenticate(ctx context.Context, token string) (*Account, error) {
	stored, err := s.repository.SessionAccount(ctx, tokenHash(token), s.now().UTC())
	if err != nil {
		return nil, err
	}
	if stored == nil || !stored.Enabled {
		return nil, nil
	}
	account := stored.Account
	return &account, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	return s.repository.Transact(ctx, func(store Store) error {
		return store.DeleteSession(ctx, tokenHash(token))
	})
}

func tokenHash(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:])
}
