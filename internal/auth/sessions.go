package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const tokenBytes = 32

var ErrNoSession = errors.New("no session")

type Session struct {
	Subject  string    `json:"sub"`
	Username string    `json:"username"`
	CSRF     string    `json:"csrf"`
	Created  time.Time `json:"created"`
}

type Sessions struct {
	redis  *redis.Client
	prefix string
	ttl    time.Duration
}

func NewSessions(client *redis.Client, prefix string, ttl time.Duration) *Sessions {
	return &Sessions{redis: client, prefix: prefix, ttl: ttl}
}

func (s *Sessions) Create(ctx context.Context, id Identity) (string, Session, error) {
	sessionID := randomToken()
	session := Session{Subject: id.Subject, Username: id.Username, CSRF: randomToken(), Created: time.Now().UTC()}
	body, err := json.Marshal(session)
	if err != nil {
		return "", Session{}, fmt.Errorf("encode session: %w", err)
	}
	if err := s.redis.Set(ctx, s.key(sessionID), body, s.ttl).Err(); err != nil {
		return "", Session{}, fmt.Errorf("store session: %w", err)
	}
	return sessionID, session, nil
}

func (s *Sessions) Get(ctx context.Context, sessionID string) (Session, error) {
	if sessionID == "" {
		return Session{}, ErrNoSession
	}
	body, err := s.redis.Get(ctx, s.key(sessionID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, fmt.Errorf("read session: %w", err)
	}
	var session Session
	if err := json.Unmarshal(body, &session); err != nil {
		return Session{}, fmt.Errorf("decode session: %w", err)
	}
	return session, nil
}

func (s *Sessions) Delete(ctx context.Context, sessionID string) error {
	if err := s.redis.Del(ctx, s.key(sessionID)).Err(); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func (s *Sessions) key(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return s.prefix + "session:" + hex.EncodeToString(sum[:])
}

func randomToken() string {
	b := make([]byte, tokenBytes)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
