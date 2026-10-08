// Package auth issues session tokens and checks operator permissions.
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

// ErrNotFound is returned when the directory has no such username.
var ErrNotFound = errors.New("user not found")

// Principal is the operator bound to a session.
type Principal struct {
	Username string
	Roles    []string
	Perms    []string
	super    bool
}

// Has reports whether the principal holds id.
func (p Principal) Has(id string) bool {
	if p.super {
		return true
	}
	for _, have := range p.Perms {
		if have == id {
			return true
		}
	}
	return false
}

// Allows reports whether the principal holds any of ids.
func (p Principal) Allows(ids ...string) bool {
	for _, id := range ids {
		if p.Has(id) {
			return true
		}
	}
	return false
}

// Directory looks up operators stored outside the process.
type Directory interface {
	Authenticate(username, password string) (Principal, error)
	Lookup(username string) (Principal, error)
}

type session struct {
	username string
	super    bool
}

// Manager checks operator accounts and remembers issued tokens in memory.
type Manager struct {
	user   string
	pass   string
	dir    Directory
	mu     sync.Mutex
	tokens map[string]session
}

// New rejects an empty username or password so a blank login cannot succeed.
func New(user, pass string) (*Manager, error) {
	if strings.TrimSpace(user) == "" || pass == "" {
		return nil, errors.New("empty credentials")
	}
	return &Manager{user: user, pass: pass, tokens: map[string]session{}}, nil
}

// Operator returns the account this process was started with.
func (m *Manager) Operator() (string, string) {
	return m.user, m.pass
}

// UseDirectory checks stored users before the startup account.
func (m *Manager) UseDirectory(d Directory) {
	m.mu.Lock()
	m.dir = d
	m.mu.Unlock()
}

// Login returns a new bearer token, or ErrInvalid.
func (m *Manager) Login(user, pass string) (string, error) {
	m.mu.Lock()
	dir := m.dir
	m.mu.Unlock()
	if dir != nil {
		p, err := dir.Authenticate(user, pass)
		if err != nil {
			if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
				return "", ErrInvalid
			}
			return "", err
		}
		return m.issue(p.Username, false)
	}
	userOK := subtle.ConstantTimeCompare([]byte(user), []byte(m.user)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(pass), []byte(m.pass)) == 1
	if !userOK || !passOK {
		return "", ErrInvalid
	}
	return m.issue(m.user, true)
}

func (m *Manager) issue(username string, super bool) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	m.mu.Lock()
	m.tokens[token] = session{username: username, super: super}
	m.mu.Unlock()
	return token, nil
}

const passwordAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

// RandomPassword returns a password of n characters from an unambiguous alphabet.
func RandomPassword(n int) (string, error) {
	if n < 8 {
		return "", errors.New("password too short")
	}
	out := make([]byte, n)
	buf := make([]byte, n)
	filled := 0
	limit := 256 - (256 % len(passwordAlphabet))
	for filled < n {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		for _, b := range buf {
			if int(b) >= limit {
				continue
			}
			out[filled] = passwordAlphabet[int(b)%len(passwordAlphabet)]
			filled++
			if filled == n {
				break
			}
		}
	}
	return string(out), nil
}

// Valid reports whether token was issued by this process.
func (m *Manager) Valid(token string) bool {
	_, ok := m.Principal(token)
	return ok
}

// Principal returns the operator for a live token.
// A stored user who was removed no longer resolves.
func (m *Manager) Principal(token string) (Principal, bool) {
	if token == "" {
		return Principal{}, false
	}
	m.mu.Lock()
	sess, ok := m.tokens[token]
	dir := m.dir
	m.mu.Unlock()
	if !ok {
		return Principal{}, false
	}
	if sess.super || dir == nil {
		return Principal{Username: sess.username, Perms: AllPermissions(), super: true}, true
	}
	p, err := dir.Lookup(sess.username)
	if err != nil {
		return Principal{}, false
	}
	if p.Roles == nil {
		p.Roles = []string{}
	}
	if p.Perms == nil {
		p.Perms = []string{}
	}
	return p, true
}
