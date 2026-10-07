// Package auth issues session tokens for the single operator account.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
)

// ErrInvalid is returned when the username or password does not match.
var ErrInvalid = errors.New("invalid credentials")

// Manager checks one configured account and remembers issued tokens in memory.
type Manager struct {
	user   string
	pass   string
	mu     sync.Mutex
	tokens map[string]struct{}
}

// New rejects an empty username or password so a blank login cannot succeed.
func New(user, pass string) (*Manager, error) {
	if strings.TrimSpace(user) == "" || pass == "" {
		return nil, errors.New("empty credentials")
	}
	return &Manager{user: user, pass: pass, tokens: map[string]struct{}{}}, nil
}

// Login returns a new bearer token, or ErrInvalid.
func (m *Manager) Login(user, pass string) (string, error) {
	userOK := subtle.ConstantTimeCompare([]byte(user), []byte(m.user)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(pass), []byte(m.pass)) == 1
	if !userOK || !passOK {
		return "", ErrInvalid
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	m.mu.Lock()
	m.tokens[token] = struct{}{}
	m.mu.Unlock()
	return token, nil
}

// Valid reports whether token was issued by this process.
func (m *Manager) Valid(token string) bool {
	if token == "" {
		return false
	}
	m.mu.Lock()
	_, ok := m.tokens[token]
	m.mu.Unlock()
	return ok
}
