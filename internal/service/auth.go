package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const AdminSessionCookieName = "xgzx_admin_session"

var ErrInvalidSession = errors.New("未登录或会话已过期")

func HashPassword(plain string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func CheckPassword(hash, plain string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
}

type sessionPayload struct {
	UserID int64 `json:"uid,omitempty"`
	Ver    int   `json:"ver"`
	Exp    int64 `json:"exp"`
}

type SessionManager struct {
	secret []byte
	ttl    time.Duration
}

func NewSessionManager(secret string, ttl time.Duration) *SessionManager {
	if ttl == 0 {
		ttl = 24 * time.Hour
	}
	return &SessionManager{
		secret: []byte(secret),
		ttl:    ttl,
	}
}

func (m *SessionManager) TTL() time.Duration {
	return m.ttl
}

func (m *SessionManager) Issue(passwordVersion int) (string, error) {
	return m.IssueUser(0, passwordVersion)
}

func (m *SessionManager) IssueUser(userID int64, passwordVersion int) (string, error) {
	payload := sessionPayload{
		UserID: userID,
		Ver:    passwordVersion,
		Exp:    time.Now().Add(m.ttl).Unix(),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	sig := m.sign(encoded)
	return encoded + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func (m *SessionManager) ParseAndVerify(token string) (int64, int, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 2 {
		return 0, 0, ErrInvalidSession
	}
	encoded, sigStr := parts[0], parts[1]
	gotSig, err := base64.RawURLEncoding.DecodeString(sigStr)
	if err != nil {
		return 0, 0, ErrInvalidSession
	}
	expectedSig := m.sign(encoded)
	if !hmac.Equal(gotSig, expectedSig) {
		return 0, 0, ErrInvalidSession
	}

	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return 0, 0, ErrInvalidSession
	}
	var payload sessionPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return 0, 0, ErrInvalidSession
	}
	if time.Now().Unix() > payload.Exp {
		return 0, 0, ErrInvalidSession
	}
	return payload.UserID, payload.Ver, nil
}

func (m *SessionManager) Verify(token string, expectedVersion int) error {
	_, ver, err := m.ParseAndVerify(token)
	if err != nil {
		return err
	}
	if ver != expectedVersion {
		return ErrInvalidSession
	}
	return nil
}

func (m *SessionManager) sign(encoded string) []byte {
	mac := hmac.New(sha256.New, m.secret)
	_, _ = mac.Write([]byte(encoded))
	return mac.Sum(nil)
}

// RateLimiter implements a thread-safe sliding-window per-key rate limiter.
type RateLimiter struct {
	mu       sync.Mutex
	maxCalls int
	window   time.Duration
	entries  map[string][]time.Time
	lastPrune time.Time
}

func NewRateLimiter(maxCalls int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		maxCalls:  maxCalls,
		window:    window,
		entries:   make(map[string][]time.Time),
		lastPrune: time.Now(),
	}
}

func (rl *RateLimiter) Allow(key string) bool {
	now := time.Now()
	cutoff := now.Add(-rl.window)

	rl.mu.Lock()
	defer rl.mu.Unlock()

	// Periodically prune stale keys so memory stays bounded.
	if now.Sub(rl.lastPrune) > rl.window*2 {
		for k, times := range rl.entries {
			kept := times[:0]
			for _, t := range times {
				if t.After(cutoff) {
					kept = append(kept, t)
				}
			}
			if len(kept) == 0 {
				delete(rl.entries, k)
			} else {
				rl.entries[k] = kept
			}
		}
		rl.lastPrune = now
	}

	times := rl.entries[key]
	kept := times[:0]
	for _, t := range times {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= rl.maxCalls {
		rl.entries[key] = kept
		return false
	}
	kept = append(kept, now)
	rl.entries[key] = kept
	return true
}
